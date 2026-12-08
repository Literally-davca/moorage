package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestCheckArchs(t *testing.T) {
	compose := `services:
  a:
    image: both:1
  b:
    image: amd-only:1
  c:
    image: private:1
  d:
    build: .
    image: built:1
`
	archs := func(_ context.Context, ref string, _ *http.Client) ([]string, error) {
		switch ref {
		case "both:1":
			return []string{"amd64", "arm64"}, nil
		case "amd-only:1":
			return []string{"amd64"}, nil
		}
		return nil, errors.New("unauthorized")
	}
	wrong, unread := checkArchs(context.Background(), "s", compose, "", "arm64", archs)
	if len(wrong) != 1 || !strings.HasPrefix(wrong[0], "amd-only:1 ") || len(unread) != 1 || unread[0] != "private:1" {
		t.Fatalf("wrong %v unread %v", wrong, unread)
	}
	if wrong, unread := checkArchs(context.Background(), "s", compose, "", "", archs); len(wrong) != 0 || len(unread) != 3 {
		t.Fatalf("unknown target arch: wrong %v unread %v", wrong, unread)
	}
}
