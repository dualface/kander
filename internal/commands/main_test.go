package commands

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/testtemp"
)

func TestMain(m *testing.M) { os.Exit(testtemp.Run(m)) }
