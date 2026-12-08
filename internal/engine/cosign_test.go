package engine

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVerifyImageSignature(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	pub, err := ParseSigningKey(string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseSigningKey("not a key"); err == nil {
		t.Error("junk accepted as a key")
	}

	digest := "sha256:" + strings.Repeat("a", 64)
	signedFor, signer := digest, priv
	signed := true
	sign := func() ([]byte, string, string) {
		payload := []byte(`{"critical":{"image":{"docker-manifest-digest":"` + signedFor + `"},"type":"cosign container image signature"}}`)
		sum := sha256.Sum256(payload)
		sig, _ := ecdsa.SignASN1(rand.Reader, signer, sum[:])
		return payload, "sha256:" + hex.EncodeToString(sum[:]), base64.StdEncoding.EncodeToString(sig)
	}
	var payload []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/me/app/manifests/v1":
			w.Header().Set("Docker-Content-Digest", digest)
		case r.URL.Path == "/v2/me/app/manifests/sha256-"+strings.Repeat("a", 64)+".sig" && signed:
			p, d, sig := sign()
			payload = p
			fmt.Fprintf(w, `{"layers":[{"mediaType":%q,"digest":%q,"annotations":{%q:%q}}]}`, cosignPayloadType, d, cosignSigKey, sig)
		case strings.HasPrefix(r.URL.Path, "/v2/me/app/blobs/"):
			w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	ref := strings.TrimPrefix(srv.URL, "http://") + "/me/app:v1"
	verify := func() (string, error) {
		return VerifyImageSignature(context.Background(), ref, RegistryCreds{}, pub, srv.Client())
	}

	if got, err := verify(); err != nil || got != digest {
		t.Fatalf("a good signature: %q %v", got, err)
	}
	signer = other
	if _, err := verify(); err == nil {
		t.Error("another key was accepted")
	}
	signer, signedFor = priv, "sha256:"+strings.Repeat("b", 64)
	if _, err := verify(); err == nil {
		t.Error("a signature for another image was accepted")
	}
	signed = false
	if _, err := verify(); err != errNoSignature {
		t.Errorf("unsigned: %v", err)
	}
}
