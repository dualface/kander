package web

import (
	"net"
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/testtemp"
)

func TestMain(m *testing.M) { os.Exit(testtemp.Run(m)) }

func newLoopbackListener() (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }
