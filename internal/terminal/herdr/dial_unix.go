//go:build !windows

package herdr

import (
	"context"
	"net"
)

// dialChannel opens the herdr control channel named by HERDR_SOCKET_PATH.
// POSIX herdr listens on a unix socket at that path; the context bounds the
// dial, and a failure returns the original error without any fallback.
func dialChannel(ctx context.Context, socket string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", socket)
}
