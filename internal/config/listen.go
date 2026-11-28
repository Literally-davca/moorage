package config

import (
	"errors"
	"fmt"
	"net"
	"syscall"
)

// ListenError explains a failed listen (M21L). A port taken while Moorage listens on all
// addresses is often held on one address only, e.g. by tailscaled for Tailscale Serve
// next to a Moorage with network_mode: host; listening on 127.0.0.1 avoids it.
func ListenError(env, addr string, err error) error {
	host, port, splitErr := net.SplitHostPort(addr)
	allAddrs := splitErr == nil && (host == "" || host == "0.0.0.0" || host == "::")
	if allAddrs && errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Errorf("listen %s: %w – if another program holds port %s on one address (Tailscale Serve on the tailnet IP, with network_mode: host), set %s=127.0.0.1:%s; see docs/self-stack.md",
			addr, err, port, env, port)
	}
	return fmt.Errorf("listen %s: %w", addr, err)
}
