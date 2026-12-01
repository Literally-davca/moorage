package gitsync

import (
	"fmt"
	"testing"

	"github.com/go-git/go-billy/v5/memfs"
)

func TestFindCandidates(t *testing.T) {
	fs := memfs.New()
	for _, p := range []string{
		"Dockerfile", "compose.yaml", "deploy/docker-compose.prod.yml", "app/api.Dockerfile",
		"node_modules/x/compose.yaml", "a/b/c/d/e/f/compose.yaml", "README.md", "docs/compose.txt",
	} {
		f, err := fs.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	got, total := findCandidates(fs)
	want := []Candidate{
		{"compose.yaml", "compose"},
		{"deploy/docker-compose.prod.yml", "compose"},
		{"Dockerfile", "dockerfile"},
		{"app/api.Dockerfile", "dockerfile"},
	}
	if total != len(want) || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v (total %d), want %v", got, total, want)
	}
}

func TestFindCandidatesCap(t *testing.T) {
	fs := memfs.New()
	for i := 0; i < maxCandidates+20; i++ {
		f, _ := fs.Create(fmt.Sprintf("s%03d/compose.yaml", i))
		f.Close()
	}
	got, total := findCandidates(fs)
	if len(got) != maxCandidates || total != maxCandidates+20 {
		t.Fatalf("len %d total %d", len(got), total)
	}
}
