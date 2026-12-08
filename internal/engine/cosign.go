package engine

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Key-based cosign signatures for own Moorage builds: the signature cosign stores in the
// image's repository under the tag sha256-<digest>.sig. Keyless signatures, the
// transparency log and the newer bundle format are not supported.

const (
	cosignPayloadType = "application/vnd.dev.cosign.simplesigning.v1+json"
	cosignSigKey      = "dev.cosignproject.cosign/signature"
)

var errNoSignature = errors.New("no signature found for this image. Sign the digest with: cosign sign --key cosign.key --new-bundle-format=false --use-signing-config=false <image>@<digest>")

// ParseSigningKey reads a cosign public key (PEM).
func ParseSigningKey(text string) (crypto.PublicKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(text)))
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, errors.New("paste the public key (cosign.pub), starting with -----BEGIN PUBLIC KEY-----")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("not a readable public key: %w", err)
	}
	switch key.(type) {
	case *ecdsa.PublicKey, *rsa.PublicKey, ed25519.PublicKey:
		return key, nil
	}
	return nil, errors.New("this kind of key isn't supported")
}

func signatureOK(key crypto.PublicKey, payload, sig []byte) bool {
	sum := sha256.Sum256(payload)
	switch k := key.(type) {
	case *ecdsa.PublicKey:
		return ecdsa.VerifyASN1(k, sum[:], sig)
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(k, crypto.SHA256, sum[:], sig) == nil
	case ed25519.PublicKey:
		return ed25519.Verify(k, payload, sig)
	}
	return false
}

// registryRead fetches one object of a repository, answering the registry's token
// challenge. It never reads more than 1 MB.
func registryRead(ctx context.Context, cl *http.Client, ref, path, accept string, creds RegistryCreds) ([]byte, int, error) {
	regHost, repo, _ := ParseImageRef(ref)
	get := func(base, bearer string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v2/"+repo+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Moorage")
		req.Header.Set("Accept", accept)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		} else if creds.Username != "" || creds.Password != "" {
			req.SetBasicAuth(creds.Username, creds.Password)
		}
		return cl.Do(req)
	}
	base := "https://" + regHost
	resp, err := get(base, "")
	if err != nil && isLocalRegistryHost(regHost) {
		base = "http://" + regHost
		resp, err = get(base, "")
	}
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		challenge := resp.Header.Get("WWW-Authenticate")
		resp.Body.Close()
		tok, err := fetchBearerToken(ctx, cl, challenge, creds)
		if err != nil {
			return nil, 0, err
		}
		if resp, err = get(base, tok); err != nil {
			return nil, 0, err
		}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return b, resp.StatusCode, err
}

// VerifyImageSignature returns the digest ref points at now, if that digest is signed
// with key. A nil client uses the netguard-protected registry client.
func VerifyImageSignature(ctx context.Context, ref string, creds RegistryCreds, key crypto.PublicKey, cl *http.Client) (string, error) {
	if cl == nil {
		cl = registryHTTPClient
	}
	digest, err := RemoteDigestFromRegistry(ctx, ref, creds, cl)
	if err != nil {
		return "", fmt.Errorf("ask the registry for the image: %w", err)
	}
	tag := strings.Replace(digest, ":", "-", 1) + ".sig"
	body, status, err := registryRead(ctx, cl, ref, "/manifests/"+tag, manifestAccept, creds)
	if err != nil {
		return "", fmt.Errorf("fetch the signature: %w", err)
	}
	if status == http.StatusNotFound {
		return "", errNoSignature
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("registry answered %d for the signature", status)
	}
	var manifest struct {
		Layers []struct {
			MediaType   string            `json:"mediaType"`
			Digest      string            `json:"digest"`
			Annotations map[string]string `json:"annotations"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(body, &manifest); err != nil {
		return "", errors.New("the signature is in a format Moorage can't read")
	}
	found := false
	for i, l := range manifest.Layers {
		if i >= 20 {
			break
		}
		sig, err := base64.StdEncoding.DecodeString(l.Annotations[cosignSigKey])
		if l.MediaType != cosignPayloadType || err != nil || len(sig) == 0 || !digestRe.MatchString(l.Digest) {
			continue
		}
		found = true
		payload, status, err := registryRead(ctx, cl, ref, "/blobs/"+l.Digest, "*/*", creds)
		if err != nil || status != http.StatusOK {
			continue
		}
		sum := sha256.Sum256(payload)
		if "sha256:"+hex.EncodeToString(sum[:]) != l.Digest || !signatureOK(key, payload, sig) {
			continue
		}
		var signed struct {
			Critical struct {
				Image struct {
					Digest string `json:"docker-manifest-digest"`
				} `json:"image"`
			} `json:"critical"`
		}
		// the signature must name this very image, not another one signed by the same key
		if json.Unmarshal(payload, &signed) == nil && signed.Critical.Image.Digest == digest {
			return digest, nil
		}
	}
	if !found {
		return "", errors.New("the signature is in a format Moorage can't read")
	}
	return "", errors.New("the signature doesn't match your public key and this image")
}

// PullVerified pulls the newer image of Moorage's own service only if it is signed with
// keyPEM, and points the compose tag at exactly the signed digest. Apply & restart then
// starts that image.
func (e *Engine) PullVerified(ctx context.Context, stack, keyPEM string) (*Op, error) {
	key, err := ParseSigningKey(keyPEM)
	if err != nil {
		return nil, ValidationError{err.Error()}
	}
	service, composeText, envText, ok := e.SelfStackFiles()
	if !ok || !e.IsSelf(stack) {
		return nil, ErrNotFound
	}
	proj, err := LoadProject(ctx, stack, "", composeText, envText)
	if err != nil {
		return nil, err
	}
	svc := proj.Services[service]
	ref := strings.TrimSpace(svc.Image)
	switch {
	case ref == "" || strings.Contains(ref, "@"):
		return nil, ValidationError{"The Moorage service needs an image with a tag."}
	case svc.PullPolicy == "always":
		return nil, ValidationError{"Remove pull_policy: always, otherwise the restart would pull an unverified image."}
	}
	if !e.lock(stack) {
		return nil, ErrBusy
	}
	op := e.ops.add(stack, "pull")
	go func() {
		defer e.unlock(stack)
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		err := func() error {
			creds, err := readRegistryAuth(ref)
			if err != nil {
				return err
			}
			vctx, vcancel := context.WithTimeout(ctx, time.Minute)
			defer vcancel()
			digest, err := VerifyImageSignature(vctx, ref, creds, key, nil)
			if err != nil {
				return err
			}
			fmt.Fprintf(op, "Signature verified for %s\n", digest)
			b := e.imageBackend()
			pinned := RepoWithDigest(ref, digest)
			if err := b.PullImage(ctx, pinned, creds); err != nil {
				return fmt.Errorf("pull %s: %w", pinned, err)
			}
			return b.TagImage(ctx, pinned, ref)
		}()
		if err != nil {
			fmt.Fprintf(op, "✗ pull failed: %v\n", err)
			e.log.Warn("verified pull refused", "ref", ref, "err", err)
		} else {
			fmt.Fprintln(op, "✓ pull finished")
		}
		op.finish(err)
	}()
	return op, nil
}
