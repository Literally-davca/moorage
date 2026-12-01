package stackzip

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"strings"
	"testing"
)

type zf struct {
	name string
	data string
	mode fs.FileMode
}

func mkzip(t *testing.T, files ...zf) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		if f.mode != 0 {
			h.SetMode(f.mode)
		}
		fw, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write([]byte(f.data))
	}
	w.Close()
	return buf.Bytes()
}

func TestReadGitHubLayout(t *testing.T) {
	a, err := Read(mkzip(t,
		zf{name: "app-main/docker-compose.yml", data: "services: {}\n"},
		zf{name: "app-main/.env", data: "A=1\n"},
		zf{name: "app-main/conf/nginx.conf", data: "x"},
		zf{name: "app-main/bin/run.sh", data: "#!/bin/sh", mode: 0o755},
		zf{name: "__MACOSX/app-main/._x", data: "junk"},
		zf{name: "app-main/.DS_Store", data: "junk"},
	))
	if err != nil {
		t.Fatal(err)
	}
	if a.Top != "app-main/" || a.Compose != "services: {}\n" || a.Env != "A=1\n" || len(a.Files) != 2 {
		t.Fatalf("got %+v", a)
	}
	if a.Files[0].Path != "conf/nginx.conf" || !a.Files[1].Exec {
		t.Fatalf("files %+v", a.Files)
	}
}

func TestReadRefuses(t *testing.T) {
	compose := zf{name: "compose.yaml", data: "services: {}\n"}
	cases := map[string][]byte{
		"dotdot":     mkzip(t, compose, zf{name: "../evil", data: "x"}),
		"nested..":   mkzip(t, compose, zf{name: "a/../../evil", data: "x"}),
		"absolute":   mkzip(t, compose, zf{name: "/etc/passwd", data: "x"}),
		"drive":      mkzip(t, compose, zf{name: "C:/x", data: "x"}),
		"backslsh":   mkzip(t, compose, zf{name: "..\\evil", data: "x"}),
		"symlink":    mkzip(t, compose, zf{name: "link", data: "/etc/passwd", mode: fs.ModeSymlink | 0o777}),
		"nocompose":  mkzip(t, zf{name: "README.md", data: "x"}),
		"twocompose": mkzip(t, compose, zf{name: "docker-compose.yml", data: "services: {}\n"}),
		"bomb":       mkzip(t, compose, zf{name: "big.bin", data: strings.Repeat("0", 4<<20)}),
		"notzip":     []byte("hello"),
	}
	for name, b := range cases {
		if _, err := Read(b); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
