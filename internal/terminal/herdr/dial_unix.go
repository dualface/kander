//go:build !windows

package herdr

import (
	"context"
	"net"
)

func dialChannel(ctx context.Context, socket string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", socket)
}
