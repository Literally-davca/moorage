package api

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"moorage/internal/assistant"
)

// Attachments of a chat message. They live in the browser and travel with the history;
// the hub checks them and passes them on, it stores nothing.
const (
	attachPerMessage = 4
	attachMaxText    = 256 << 10
	attachMaxImage   = 5 << 20
	attachMaxTotal   = 24 << 20
	// the request: images as base64 plus the conversation
	chatMaxBody = 40 << 20
)

// prepareAttachments checks the files, masks secrets in text files and moves them into
// their message as untrusted data. Images stay on the message.
func prepareAttachments(msgs []assistant.Message) (hasFile, hasImage bool, err error) {
	total := 0
	for i := range msgs {
		m := &msgs[i]
		if len(m.Attachments) == 0 {
			continue
		}
		if m.Role == "assistant" {
			m.Attachments = nil
			continue
		}
		var images []assistant.Attachment
		// history merges consecutive messages of the user, so the cap counts per kind
		texts := 0
		for _, a := range m.Attachments {
			name := path.Base(strings.Map(func(r rune) rune {
				if r < ' ' || strings.ContainsRune(`<>"`, r) {
					return -1
				}
				return r
			}, a.Name))
			if len(name) > 100 {
				name = strings.ToValidUTF8(name[:100], "")
			}
			if a.Data != "" {
				raw, derr := base64.StdEncoding.DecodeString(a.Data)
				kind := http.DetectContentType(raw)
				switch {
				case derr != nil:
					return false, false, fmt.Errorf("%s couldn't be read", name)
				case len(raw) > attachMaxImage:
					return false, false, fmt.Errorf("%s is larger than 5 MB", name)
				case kind != "image/png" && kind != "image/jpeg" && kind != "image/webp":
					return false, false, fmt.Errorf("%s isn't a PNG, JPEG or WebP image", name)
				}
				total += len(raw)
				images = append(images, assistant.Attachment{Name: name, Type: kind, Data: a.Data})
				continue
			}
			switch {
			case len(a.Text) > attachMaxText:
				return false, false, fmt.Errorf("%s is larger than 256 KB", name)
			case !utf8.ValidString(a.Text) || strings.ContainsRune(a.Text, 0):
				return false, false, fmt.Errorf("%s isn't a text file", name)
			}
			total += len(a.Text)
			texts++
			text := assistant.MaskSecretPatterns(a.Text)
			if lower := strings.ToLower(name); strings.HasSuffix(lower, ".env") || strings.HasPrefix(lower, ".env") {
				text = maskEnvText(a.Text)
			}
			text = strings.ReplaceAll(text, "</untrusted-data>", "<\\/untrusted-data>")
			m.Text += "\n\nAttached file " + name + ":\n<untrusted-data>\n" + text + "\n</untrusted-data>"
			hasFile = true
		}
		if texts > attachPerMessage || len(images) > attachPerMessage {
			return false, false, errors.New("attach at most 4 files to one message")
		}
		m.Attachments, hasImage = images, hasImage || len(images) > 0
	}
	if total > attachMaxTotal {
		return false, false, errors.New("the attachments of this chat are too large, start a new chat")
	}
	return hasFile, hasImage, nil
}
