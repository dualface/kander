//go:build unix

package menu

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestSelectIndexPTYSingleWriteMultiDigitJump(t *testing.T) {
	master, slave := openPTY(t)
	origIn, origOut := os.Stdin, os.Stderr
	os.Stdin, os.Stderr = slave, slave
	t.Cleanup(func() {
		os.Stdin, os.Stderr = origIn, origOut
		_ = slave.Close()
		_ = master.Close()
	})

	labels := make([]string, 12)
	for i := range labels {
		labels[i] = "Option " + strconv.Itoa(i+1)
	}

	var (
		mu   sync.Mutex
		seen []byte
	)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				mu.Lock()
				seen = append(seen, buf[:n]...)
				mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()

	type outcome struct {
		idx int
		err error
	}
	resCh := make(chan outcome, 1)
	go func() {
		idx, err := selectIndex("Choose item", labels, 0, "digits jump", false)
		resCh <- outcome{idx: idx, err: err}
	}()

	deadline := time.Now().Add(5 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		mu.Lock()
		rendered := string(seen)
		mu.Unlock()
		if strings.Contains(rendered, "Option 12") {
			ready = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	testassert.True(t, ready, "selector did not render items on PTY")

	_, err := master.Write([]byte("12\n"))
	testassert.NoErr(t, err)

	select {
	case res := <-resCh:
		testassert.NoErr(t, res.err)
		testassert.Eq(t, res.idx, 11, "single-write 12\\n must select item 12")
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for selectIndex after single-write 12\\n")
	}
	_ = slave.Close()
	_ = master.Close()
	select {
	case <-readDone:
	case <-time.After(2 * time.Second):
	}
}
