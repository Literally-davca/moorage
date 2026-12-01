// Package stackzip reads an uploaded ZIP of a compose project into the files of a new
// stack. It is the single place that decides what an archive may contain; the hub uses
// it for the preview and every host (local or agent) runs it again before writing.
package stackzip

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode/utf8"
)

// Limits of one archive.
const (
	MaxArchive  = 20 << 20  // uploaded ZIP
	MaxTotal    = 100 << 20 // all files unpacked
	MaxFile     = 50 << 20  // one file unpacked
	MaxEntries  = 500
	MaxText     = 512 << 10 // compose.yaml and .env (same as the stack editor)
	maxRatio    = 200       // unpacked/packed above this (for files over 1 MiB) = zip bomb
	ratioFloor  = 1 << 20
	maxDepth    = 12
	maxPathSize = 255
)

// File is one file to write into the stack folder (never compose.yaml or .env).
type File struct {
	Path string // slash separated, relative to the stack folder
	Data []byte
	Exec bool
}

// Archive is a checked upload.
type Archive struct {
	Compose string
	Env     string
	Files   []File
	Total   int64  // unpacked bytes of all files incl. compose and .env
	Top     string // folder stripped from every path ("" = none)
}

type entry struct {
	name string
	f    *zip.File
}

var composeNames = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

// Read checks b and returns its files. Errors are written for the person uploading.
func Read(b []byte) (*Archive, error) {
	if len(b) > MaxArchive {
		return nil, fmt.Errorf("the archive is larger than %d MB", MaxArchive>>20)
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, errors.New("this isn't a readable ZIP archive")
	}
	var entries []entry
	for _, f := range zr.File {
		name, skip, err := cleanName(f)
		if err != nil {
			return nil, err
		}
		if !skip {
			entries = append(entries, entry{name, f})
		}
	}
	if len(entries) > MaxEntries {
		return nil, fmt.Errorf("the archive has %d files; at most %d are allowed", len(entries), MaxEntries)
	}
	top := commonTop(entries)
	a := &Archive{Top: top}
	seen := map[string]bool{}
	var composeAt string
	for _, e := range entries {
		name := strings.TrimPrefix(e.name, top)
		if seen[strings.ToLower(name)] {
			return nil, fmt.Errorf("%s is in the archive twice", name)
		}
		seen[strings.ToLower(name)] = true
		data, err := readEntry(e.f, MaxTotal-a.Total)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		a.Total += int64(len(data))
		switch {
		case isCompose(name):
			if composeAt != "" {
				return nil, fmt.Errorf("the archive has two compose files (%s and %s); keep one", composeAt, name)
			}
			if len(data) > MaxText || !utf8.Valid(data) {
				return nil, fmt.Errorf("%s must be a text file up to %d KB", name, MaxText>>10)
			}
			composeAt, a.Compose = name, string(data)
		case name == ".env":
			if len(data) > MaxText || !utf8.Valid(data) {
				return nil, fmt.Errorf(".env must be a text file up to %d KB", MaxText>>10)
			}
			a.Env = string(data)
		default:
			a.Files = append(a.Files, File{Path: name, Data: data, Exec: e.f.Mode()&0o111 != 0})
		}
	}
	if composeAt == "" {
		return nil, errors.New("no compose.yaml (or docker-compose.yml) at the top of the archive")
	}
	return a, nil
}

func isCompose(name string) bool {
	for _, c := range composeNames {
		if name == c {
			return true
		}
	}
	return false
}

// cleanName normalises an entry name and refuses anything that could leave the folder.
// skip: folders and OS clutter (__MACOSX, .DS_Store, .git) that are left out silently.
func cleanName(f *zip.File) (string, bool, error) {
	raw := f.Name
	name := strings.ReplaceAll(raw, "\\", "/")
	if f.FileInfo().IsDir() || strings.HasSuffix(name, "/") {
		return "", true, nil
	}
	if !f.Mode().IsRegular() {
		return "", false, fmt.Errorf("%s is a link or a special file; only regular files are allowed", raw)
	}
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(strings.SplitN(name, "/", 2)[0], ":") || len(name) > maxPathSize || strings.ContainsRune(name, 0) {
		return "", false, fmt.Errorf("%s isn't a path inside the folder", raw)
	}
	parts := strings.Split(name, "/")
	if len(parts) > maxDepth {
		return "", false, fmt.Errorf("%s is nested too deep", raw)
	}
	for _, p := range parts {
		if p == ".." || p == "." || p == "" {
			return "", false, fmt.Errorf("%s isn't a path inside the folder", raw)
		}
		if p == "__MACOSX" || p == ".git" {
			return "", true, nil
		}
	}
	if parts[len(parts)-1] == ".DS_Store" {
		return "", true, nil
	}
	return path.Clean(name), false, nil
}

// commonTop is "dir/" when every entry sits in one folder dir (the layout of GitHub's
// "Download ZIP"); a compose file at the root means there is nothing to strip.
func commonTop(entries []entry) string {
	if len(entries) == 0 {
		return ""
	}
	first := strings.SplitN(entries[0].name, "/", 2)
	if len(first) < 2 {
		return ""
	}
	top := first[0] + "/"
	for _, e := range entries {
		if !strings.HasPrefix(e.name, top) {
			return ""
		}
	}
	return top
}

// readEntry unpacks one file, trusting neither its declared size nor its ratio.
func readEntry(f *zip.File, budget int64) ([]byte, error) {
	if f.UncompressedSize64 > MaxFile {
		return nil, fmt.Errorf("larger than %d MB", MaxFile>>20)
	}
	if int64(f.UncompressedSize64) > budget {
		return nil, fmt.Errorf("the files unpack to more than %d MB", MaxTotal>>20)
	}
	if f.UncompressedSize64 > ratioFloor && f.CompressedSize64 > 0 && f.UncompressedSize64/f.CompressedSize64 > maxRatio {
		return nil, errors.New("compressed suspiciously well (zip bomb?)")
	}
	rc, err := f.Open()
	if err != nil {
		return nil, errors.New("can't be unpacked")
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, int64(f.UncompressedSize64)+1))
	if err != nil {
		return nil, errors.New("is damaged")
	}
	if uint64(len(data)) != f.UncompressedSize64 {
		return nil, errors.New("is larger than the archive says")
	}
	return data, nil
}
