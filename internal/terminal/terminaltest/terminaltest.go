package terminaltest

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const ActivationEnv = "KANDER_FAKE_TERMINAL_DIR"

type Reply struct {
	Args   []string      `json:"args"`
	Stdout string        `json:"stdout,omitempty"`
	Stderr string        `json:"stderr,omitempty"`
	Code   int           `json:"code,omitempty"`
	Sleep  time.Duration `json:"sleep,omitempty"`
	Times  int           `json:"times,omitempty"`
	EnvSet string        `json:"env_set,omitempty"`
}

func Main() {
	dir := os.Getenv(ActivationEnv)
	if dir == "" {
		return
	}
	os.Exit(serve(dir, os.Args[1:]))
}

func serve(dir string, args []string) int {
	line, _ := json.Marshal(args)
	if log, err := os.OpenFile(filepath.Join(dir, "calls.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_, _ = log.Write(append(line, '\n'))
		_ = log.Close()
	}
	replies := readReplies(dir)
	for index := range replies {
		reply := &replies[index]
		if !hasPrefix(args, reply.Args) || (reply.EnvSet != "" && os.Getenv(reply.EnvSet) == "") || !consume(dir, index, reply.Times) {
			continue
		}
		time.Sleep(reply.Sleep)
		_, _ = os.Stdout.WriteString(reply.Stdout)
		_, _ = os.Stderr.WriteString(reply.Stderr)
		return reply.Code
	}
	return 0
}

func readReplies(dir string) []Reply {
	data, err := os.ReadFile(filepath.Join(dir, "replies.json"))
	if err != nil {
		return nil
	}
	var replies []Reply
	_ = json.Unmarshal(data, &replies)
	return replies
}

func hasPrefix(args, prefix []string) bool {
	if len(prefix) > len(args) {
		return false
	}
	for index := range prefix {
		if args[index] != prefix[index] {
			return false
		}
	}
	return true
}

func consume(dir string, index, times int) bool {
	if times == 0 {
		return true
	}
	prefix := filepath.Join(dir, "used-"+strconv.Itoa(index)+"-")
	for use := 0; use < times; use++ {
		file, err := os.OpenFile(prefix+strconv.Itoa(use), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = file.Close()
			return true
		}
	}
	return false
}

type Fake struct {
	Program string
	dir     string
}

func New(t *testing.T, replies ...Reply) *Fake {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fake := &Fake{Program: program, dir: t.TempDir()}
	fake.SetReplies(t, replies...)
	t.Setenv(ActivationEnv, fake.dir)
	return fake
}

func (f *Fake) SetReplies(t *testing.T, replies ...Reply) {
	t.Helper()
	data, err := json.Marshal(replies)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "replies.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(f.dir, "used-*"))
	for _, match := range matches {
		_ = os.Remove(match)
	}
}

func (f *Fake) Calls(t *testing.T) [][]string {
	t.Helper()
	path := filepath.Join(f.dir, "calls.jsonl")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path)
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, args)
	}
	return calls
}

var terminalEnv = []string{
	"HC_TERMINAL_ID", "HC_SOCKET", "HC_SESSION",
	"HERDR_ENV", "HERDR_WORKSPACE_ID", "HERDR_SOCKET_PATH",
	"LUVUS_ENV", "LUVUS_PANE_ID",
	"TMUX", "TMUX_PANE",
}

func ClearEnv() {
	for _, name := range terminalEnv {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}
}

func CopyExecutable(t *testing.T, path string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(target, source); err != nil {
		_ = target.Close()
		t.Fatal(err)
	}
	if err := target.Close(); err != nil {
		t.Fatal(err)
	}
}
