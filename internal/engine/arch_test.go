package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestImageArchs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/multi/manifests/v1":
			w.Write([]byte(`{"manifests":[{"platform":{"os":"linux","architecture":"arm64"}},{"platform":{"os":"linux","architecture":"amd64"}},{"platform":{"os":"unknown","architecture":"unknown"}}]}`))
		case "/v2/single/manifests/v1":
			w.Write([]byte(`{"config":{"digest":"sha256:` + strings.Repeat("c", 64) + `"}}`))
		case "/v2/single/blobs/sha256:" + strings.Repeat("c", 64):
			w.Write([]byte(`{"architecture":"amd64"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	reg := strings.TrimPrefix(srv.URL, "http://")
	for ref, want := range map[string][]string{reg + "/multi:v1": {"amd64", "arm64"}, reg + "/single:v1": {"amd64"}} {
		got, err := ImageArchs(context.Background(), ref, srv.Client())
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v, want %v", ref, got, err, want)
		}
	}
	if _, err := ImageArchs(context.Background(), reg+"/gone:v1", srv.Client()); err == nil {
		t.Error("a missing image must be an error, not an empty list")
	}
	if NormalizeArch("aarch64") != "arm64" || NormalizeArch("x86_64") != "amd64" {
		t.Error("engine names")
	}
}
