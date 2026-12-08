package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Which CPUs an image has a build for, so a move can tell before it stops anything.

// NormalizeArch turns what the engine or a manifest calls a CPU into Go's names.
func NormalizeArch(a string) string {
	switch a = strings.ToLower(a); a {
	case "x86_64", "x86-64":
		return "amd64"
	case "aarch64":
		return "arm64"
	case "armv7l", "armv6l", "armhf", "armel":
		return "arm"
	case "i386", "i686":
		return "386"
	}
	return a
}

// ImageArchs lists the linux architectures of ref. A nil client uses the netguard-protected
// registry client and the credentials Moorage has for that registry.
func ImageArchs(ctx context.Context, ref string, cl *http.Client) ([]string, error) {
	creds, err := readRegistryAuth(ref)
	if err != nil {
		return nil, err
	}
	if cl == nil {
		cl = registryHTTPClient
	}
	_, _, object := ParseImageRef(ref)
	if i := strings.Index(ref, "@"); i >= 0 {
		object = ref[i+1:]
	}
	read := func(path, accept string, into any) error {
		body, status, err := registryRead(ctx, cl, ref, path, accept, creds)
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return fmt.Errorf("registry answered %d", status)
		}
		return json.Unmarshal(body, into)
	}
	var m struct {
		Manifests []struct {
			Platform struct {
				OS           string `json:"os"`
				Architecture string `json:"architecture"`
			} `json:"platform"`
		} `json:"manifests"`
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
	}
	if err := read("/manifests/"+object, manifestAccept, &m); err != nil {
		return nil, err
	}
	var out []string
	for _, p := range m.Manifests {
		if p.Platform.OS == "linux" {
			out = append(out, NormalizeArch(p.Platform.Architecture))
		}
	}
	if len(m.Manifests) == 0 { // a single-platform image says it in its config
		if !digestRe.MatchString(m.Config.Digest) {
			return nil, errors.New("the manifest names no platform")
		}
		var cfg struct {
			Architecture string `json:"architecture"`
		}
		if err := read("/blobs/"+m.Config.Digest, "*/*", &cfg); err != nil {
			return nil, err
		}
		if cfg.Architecture == "" {
			return nil, errors.New("the image names no architecture")
		}
		out = []string{NormalizeArch(cfg.Architecture)}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
