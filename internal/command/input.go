package command

import (
	"bytes"
	"errors"
	"io"
	"os"

	"github.com/dualface/kander/v2/internal/fs"
)

const (
	MaxJSONInputBytes        int64 = 1 << 20
	MaxDocumentInputBytes    int64 = 4 << 20
	MaxDescriptionInputBytes int64 = 128 << 10
	MaxSmallJSONInputBytes   int64 = 64 << 10
)

var (
	ErrInputTooLarge = errors.New("input exceeds maximum allowed size")
	ErrInputSymlink  = errors.New("input file must not be a symlink or reparse point")
)

var stdinReader io.Reader = os.Stdin

func SetStdin(r io.Reader) (restore func()) {
	current.mu.Lock()
	previous := stdinReader
	if r == nil {
		stdinReader = os.Stdin
	} else {
		stdinReader = r
	}
	current.mu.Unlock()
	return func() {
		current.mu.Lock()
		stdinReader = previous
		current.mu.Unlock()
	}
}

func IsStdinPath(path string) bool {
	return path == "-"
}

func ValidateSingleStdin(paths ...string) error {
	count := 0
	for _, path := range paths {
		if IsStdinPath(path) {
			count++
		}
	}
	if count > 1 {
		return Usage("cli.error_multiple_stdin")
	}
	return nil
}

func StdinConsumed() bool {
	current.mu.Lock()
	defer current.mu.Unlock()
	return current.stdinConsumed
}

func ReadInput(path string, maxBytes int64) ([]byte, error) {
	if IsStdinPath(path) {
		return readStdin(maxBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, maxBytes+1))
	err = errors.Join(readErr, f.Close())
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrInputTooLarge
	}
	return data, nil
}

func ReadNoSymlinkInput(path string, maxBytes int64) ([]byte, error) {
	if IsStdinPath(path) {
		return readStdin(maxBytes)
	}
	if fs.IsReparsePoint(path) {
		return nil, ErrInputSymlink
	}
	return ReadInput(path, maxBytes)
}

func readStdin(maxBytes int64) ([]byte, error) {
	current.mu.Lock()
	defer current.mu.Unlock()
	if !current.stdinConsumed {
		data, err := io.ReadAll(io.LimitReader(stdinReader, maxBytes+1))
		current.stdinConsumed = true
		current.stdinErr = err
		current.stdinData = data
		current.stdinTruncated = int64(len(data)) > maxBytes
	}
	if current.stdinErr != nil {
		return nil, current.stdinErr
	}
	if current.stdinTruncated || int64(len(current.stdinData)) > maxBytes {
		return nil, ErrInputTooLarge
	}
	return bytes.Clone(current.stdinData), nil
}
