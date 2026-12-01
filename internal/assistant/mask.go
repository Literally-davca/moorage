package assistant

import "regexp"

var secretLikeRe = regexp.MustCompile(`(?i)((?:password|passwd|pwd|secret|token|api[_-]?key|authorization)["']?\s*[:=]\s*["']?(?:bearer\s+)?)([^\s"',;]+)|(bearer\s+)([A-Za-z0-9._\-]+)|([a-z][a-z0-9+.\-]*://[^\s:/@]+:)([^\s@/]+)(@)`)

// MaskSecretPatterns hides common secret patterns (password=…, Bearer …, user:pass@ in
// URLs) in text that is about to go to a model: logs on the hub, piped input in the CLI.
func MaskSecretPatterns(text string) string {
	return secretLikeRe.ReplaceAllStringFunc(text, func(m string) string {
		sm := secretLikeRe.FindStringSubmatch(m)
		switch {
		case sm[1] != "":
			return sm[1] + "********"
		case sm[3] != "":
			return sm[3] + "********"
		case sm[5] != "":
			return sm[5] + "********" + sm[7]
		}
		return m
	})
}
