// Package netutil contains helpers shared by the REST and WebSocket layers.
package netutil

import (
	"net"
	"net/http"
	"strings"
)

// ClientIP extracts the socket peer address. Proxy headers are intentionally
// ignored unless the deployment terminates TLS on a trusted reverse proxy.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return strings.TrimSpace(host)
}
