package config

import (
	"fmt"
	"strings"
	"syscall"
	"testing"
)

func TestListenError(t *testing.T) {
	inUse := fmt.Errorf("listen tcp :5080: bind: %w", syscall.EADDRINUSE)
	if err := ListenError("MOORAGE_LISTEN", ":5080", inUse); !strings.Contains(err.Error(), "MOORAGE_LISTEN=127.0.0.1:5080") {
		t.Fatalf("all addresses: %v", err)
	}
	if err := ListenError("MOORAGE_LISTEN", "127.0.0.1:5080", inUse); strings.Contains(err.Error(), "127.0.0.1:5080;") || strings.Contains(err.Error(), "set MOORAGE_LISTEN") {
		t.Fatalf("a specific address gets no hint: %v", err)
	}
}
