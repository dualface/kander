package remote

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
)

type jsonDecodeError struct {
	err error
}

func (e jsonDecodeError) Error() string { return e.err.Error() }

func (e jsonDecodeError) Unwrap() error { return e.err }

func isJSONDecodeError(err error) bool {
	var dec jsonDecodeError
	return errors.As(err, &dec)
}

func withExclusiveLock(root, lockPath string, fn func() error) (err error) {
	file, err := fs.OpenLockFile(root, lockPath)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := file.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	lock, err := fs.LockExclusive(file)
	if err != nil {
		return err
	}
	defer func() {
		if uerr := lock.Unlock(); uerr != nil {
			err = errors.Join(err, uerr)
		}
	}()
	return fn()
}

func marshalJSONText(value any, indent, newline bool) (string, error) {
	var (
		data []byte
		err  error
	)
	if indent {
		data, err = json.MarshalIndent(value, "", "  ")
	} else {
		data, err = json.Marshal(value)
	}
	if err != nil {
		return "", err
	}
	if newline {
		return string(data) + "\n", nil
	}
	return string(data), nil
}

func writeJSON(root, path string, value any) error {
	text, err := marshalJSONText(value, false, false)
	if err != nil {
		return err
	}
	return fs.WriteTextAtomic(root, path, text, true)
}

func writeJSONLine(root, path string, value any) error {
	text, err := marshalJSONText(value, false, true)
	if err != nil {
		return err
	}
	return fs.WriteTextAtomic(root, path, text, true)
}

func writeJSONIndent(root, path string, value any) error {
	text, err := marshalJSONText(value, true, true)
	if err != nil {
		return err
	}
	return fs.WriteTextAtomic(root, path, text, true)
}

func writePrivateJSON(root, path string, value any) error {
	text, err := marshalJSONText(value, false, false)
	if err != nil {
		return err
	}
	return fs.WriteTextAtomicPrivate(root, path, text, true)
}

func writePrivateJSONLine(root, path string, value any) error {
	text, err := marshalJSONText(value, false, true)
	if err != nil {
		return err
	}
	return fs.WriteTextAtomicPrivate(root, path, text, true)
}

func readJSON[T any](root, path string) (T, error) {
	var zero T
	data, err := fs.ReadRegularFile(root, path)
	if err != nil {
		return zero, err
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return zero, jsonDecodeError{err: err}
	}
	return value, nil
}

func readJSONIfExists[T any](root, path string) (T, bool, error) {
	var zero T
	data, found, err := fs.ReadRegularFileIfExists(root, path)
	if err != nil || !found {
		return zero, found, err
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return zero, true, jsonDecodeError{err: err}
	}
	return value, true, nil
}

func decodeJSONUseNumber[T any](raw []byte) (T, error) {
	var value T
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return value, err
	}
	return value, nil
}

func decodeStrictJSONFile[T any](path string, limit int64, invalid error) (T, error) {
	var zero T
	f, err := os.Open(path)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return zero, err
	}
	if int64(len(data)) > limit || !utf8.Valid(data) {
		return zero, invalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var input *T
	if err := d.Decode(&input); err != nil || input == nil {
		return zero, invalid
	}
	if _, err := d.Token(); err != io.EOF {
		return zero, invalid
	}
	return *input, nil
}

func askYesNo(ctx context.Context, in io.Reader, out io.Writer, prompt string, newlineOnCancel bool) (bool, error) {
	fmt.Fprint(out, prompt)
	type answer struct {
		line string
		err  error
	}
	read := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(in).ReadString('\n')
		read <- answer{line, err}
	}()
	var a answer
	select {
	case <-ctx.Done():
		if newlineOnCancel {
			fmt.Fprintln(out)
		}
		return false, nil
	case a = <-read:
	}
	if a.err != nil && strings.TrimSpace(a.line) == "" {
		if errors.Is(a.err, io.EOF) {
			return false, nil
		}
		return false, a.err
	}
	reply := strings.ToLower(strings.TrimSpace(a.line))
	return reply == "y" || reply == "yes", nil
}

func readClientID(home string, checkHomeDir bool) (string, bool, error) {
	if checkHomeDir {
		exists, err := fs.DirectoryExists(filepath.Dir(home), home)
		if err != nil || !exists {
			return "", false, err
		}
	}
	path := filepath.Join(home, "client-id")
	data, found, err := fs.ReadRegularFileIfExists(home, path)
	if err != nil || !found {
		return "", false, err
	}
	id := strings.TrimSpace(string(data))
	if !api.ValidIdentity(id) {
		return "", true, errors.New("client identity file " + path + " is damaged")
	}
	return id, true, nil
}

func walkJSONEntries(home, dir string, regularOnly bool, fn func(name, path string) error) error {
	entries, err := fs.ListDirectory(home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if regularOnly && entry.Kind != fs.KindFile {
			continue
		}
		if !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		if err := fn(entry.Name, filepath.Join(dir, entry.Name)); err != nil {
			return err
		}
	}
	return nil
}
