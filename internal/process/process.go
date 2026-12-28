package process

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/rules"
)

const (
	defaultTaskPrefix = "kander-task-"
	cmdEnvPrefix      = "KANDER_CMD_"
)

var windowsBatchSuffixes = map[string]struct{}{
	".cmd": {},
	".bat": {},
}

var isWindows = func() bool { return runtime.GOOS == "windows" }

var ErrNoCmd = errors.New("could not resolve an absolute Windows cmd.exe path")

var ErrNUL = errors.New("Windows process arguments cannot contain NUL")

type AgentProgram struct {
	Path  string
	Batch bool
}

type ProcessInvocation struct {
	Argv     []string
	Env      map[string]string
	ShellEnv map[string]string
}

func ResolveAgentProgram(name string) *AgentProgram {
	return resolveAgentProgram(name, os.Getenv("PATH"), exec.LookPath)
}

func ResolveAgentProgramIn(name, pathList string) *AgentProgram {
	return resolveAgentProgram(name, pathList, func(name string) (string, error) {
		return LookPathIn(pathList, name)
	})
}

func LookPathIn(pathList, name string) (string, error) {
	if strings.ContainsAny(name, `/\`) {
		return exec.LookPath(name)
	}
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		if found, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return found, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func resolveAgentProgram(name, pathList string, lookPath func(string) (string, error)) *AgentProgram {
	if !isWindows() {
		found, err := lookPath(name)
		if err != nil {
			return nil
		}
		return &AgentProgram{Path: found}
	}

	if strings.ContainsAny(name, `/\`) {
		if explicit := explicitProgram(name); explicit != nil {
			return explicit
		}
		if filepath.Ext(name) == "" {
			for _, suffix := range []string{".exe", ".cmd", ".bat"} {
				if explicit := explicitProgram(name + suffix); explicit != nil {
					return explicit
				}
			}
		}
		return nil
	}
	if suffix := strings.ToLower(filepath.Ext(name)); suffix != "" {
		if suffix != ".exe" && suffix != ".cmd" && suffix != ".bat" {
			return nil
		}
		for _, candidate := range windowsPathCandidates(name, suffix, pathList) {
			if usableFile(candidate, suffix == ".exe") {
				return &AgentProgram{Path: candidate, Batch: suffix != ".exe"}
			}
		}
		return nil
	}

	for _, candidate := range windowsPathCandidates(name, ".exe", pathList) {
		if usableFile(candidate, true) {
			return &AgentProgram{Path: candidate}
		}
	}
	for _, suffix := range []string{".cmd", ".bat"} {
		for _, candidate := range windowsPathCandidates(name, suffix, pathList) {
			if usableFile(candidate, false) {
				return &AgentProgram{Path: candidate, Batch: true}
			}
		}
	}
	return nil
}

func explicitProgram(name string) *AgentProgram {
	suffix := strings.ToLower(filepath.Ext(name))
	if suffix != ".exe" {
		if _, ok := windowsBatchSuffixes[suffix]; !ok {
			return nil
		}
	}
	if !usableFile(name, suffix == ".exe") {
		return nil
	}
	_, batch := windowsBatchSuffixes[suffix]
	return &AgentProgram{Path: name, Batch: batch}
}

func usableFile(path string, nonempty bool) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if nonempty && info.Size() == 0 {
		return false
	}
	return true
}

func windowsPathCandidates(name, suffix, pathList string) []string {
	filename := name
	if !strings.HasSuffix(strings.ToLower(name), suffix) {
		filename = name + suffix
	}
	separator := string(os.PathListSeparator)
	if isWindows() {
		separator = ";"
	}
	var out []string
	for _, raw := range strings.Split(pathList, separator) {
		directory := strings.Trim(strings.TrimSpace(raw), `"`)
		if directory == "" {
			continue
		}
		out = append(out, filepath.Join(directory, filename))
	}
	return out
}

func quoteWindowsNativeArgument(argument string) (string, error) {
	if strings.ContainsRune(argument, 0) {
		return "", ErrNUL
	}
	var quoted strings.Builder
	quoted.WriteByte('"')
	backslashes := 0
	for _, character := range argument {
		switch character {
		case '\\':
			backslashes++
		case '"':
			quoted.WriteString(strings.Repeat(`\`, backslashes+1))
			backslashes = 0
		default:
			backslashes = 0
		}
		quoted.WriteRune(character)
	}
	quoted.WriteString(strings.Repeat(`\`, backslashes))
	quoted.WriteByte('"')
	return quoted.String(), nil
}

func quoteWindowsBatchArgument(argument string) (string, error) {
	if strings.ContainsRune(argument, 0) {
		return "", ErrNUL
	}
	runes := []rune(argument)
	reverse := []rune{'"'}
	quoteHit := true
	for i := len(runes) - 1; i >= 0; i-- {
		character := runes[i]
		reverse = append(reverse, character)
		if quoteHit && character == '\\' {
			reverse = append(reverse, '\\')
		} else if character == '"' {
			quoteHit = true
			reverse = append(reverse, '"')
		} else {
			quoteHit = false
		}
	}
	reverse = append(reverse, '"')
	for left, right := 0, len(reverse)-1; left < right; left, right = left+1, right-1 {
		reverse[left], reverse[right] = reverse[right], reverse[left]
	}
	return string(reverse), nil
}

func windowsPathName(p string) string {
	normalized := strings.ReplaceAll(p, `/`, `\`)
	if i := strings.LastIndex(normalized, `\`); i >= 0 {
		return normalized[i+1:]
	}
	return normalized
}

func windowsPathAbsolute(p string) bool {
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `//`) {
		return len(p) > 2
	}
	if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') && unicode.IsLetter(rune(p[0])) {
		return true
	}
	return false
}

func windowsJoin(base, elem1, elem2 string) string {
	base = strings.TrimRight(strings.ReplaceAll(base, `/`, `\`), `\`)
	return base + `\` + elem1 + `\` + elem2
}

func lookupEnv(environment map[string]string, name string) string {
	if value, ok := environment[name]; ok {
		return value
	}
	for key, value := range environment {
		if strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}

func windowsCommandInterpreter(environment map[string]string) (string, error) {
	comspec := lookupEnv(environment, "COMSPEC")
	if comspec != "" && windowsPathAbsolute(comspec) && strings.EqualFold(windowsPathName(comspec), "cmd.exe") {
		return comspec, nil
	}
	systemRoot := lookupEnv(environment, "SystemRoot")
	if systemRoot != "" && windowsPathAbsolute(systemRoot) {
		return windowsJoin(systemRoot, "System32", "cmd.exe"), nil
	}
	return "", ErrNoCmd
}

func cloneEnv(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func osEnvironMap() map[string]string {
	env := os.Environ()
	out := make(map[string]string, len(env))
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			out[kv] = ""
			continue
		}
		out[k] = v
	}
	return out
}

func randomCmdNamespace() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return cmdEnvPrefix + strings.ToUpper(hex.EncodeToString(buf[:])), nil
}

func NewProcessInvocation(program AgentProgram, arguments []string, environment map[string]string) (ProcessInvocation, error) {
	return newInvocation(program, arguments, environment, false)
}

func NewShellInvocation(program AgentProgram, arguments []string, environment map[string]string) (ProcessInvocation, error) {
	return newInvocation(program, arguments, environment, true)
}

func newInvocation(program AgentProgram, arguments []string, environment map[string]string, forShell bool) (ProcessInvocation, error) {
	var child map[string]string
	if environment == nil {
		child = osEnvironMap()
	} else {
		child = cloneEnv(environment)
	}
	values := append([]string{program.Path}, arguments...)
	if !isWindows() || !(program.Batch || forShell) {
		return ProcessInvocation{Argv: values, Env: child}, nil
	}

	namespace, err := randomCmdNamespace()
	if err != nil {
		return ProcessInvocation{}, err
	}
	quote, reference, expansion := quoteWindowsBatchArgument, "%", "/v:off"
	if !program.Batch {
		quote, reference, expansion = quoteWindowsNativeArgument, "!", "/v:on"
	}
	references := make([]string, 0, len(values))
	shell := make(map[string]string, len(values))
	for index, value := range values {
		variable := fmt.Sprintf("%s_%d", namespace, index)
		encoded, err := quote(value)
		if err != nil {
			return ProcessInvocation{}, err
		}
		child[variable] = encoded
		shell[variable] = encoded
		references = append(references, reference+variable+reference)
	}
	interpreter, err := windowsCommandInterpreter(child)
	if err != nil {
		return ProcessInvocation{}, err
	}
	return ProcessInvocation{
		Argv:     []string{interpreter, "/d", "/s", expansion, "/c", strings.Join(references, " ")},
		Env:      child,
		ShellEnv: shell,
	}, nil
}

type TaskFileTrailer func(path string) (string, error)

func taskPayload(body, path string, trailer TaskFileTrailer) (string, error) {
	text := strings.TrimRightFunc(body, unicode.IsSpace) + "\n"
	if trailer != nil {
		note, err := trailer(path)
		if err != nil {
			return "", err
		}
		text += "\n" + note
	}
	return text, nil
}

func CreateTaskFile(body, prefix string, trailer TaskFileTrailer) (string, error) {
	if prefix == "" {
		prefix = defaultTaskPrefix
	}
	if Packaged() {
		root, err := PackagedAgentDir()
		if err != nil {
			return "", err
		}
		if strings.ContainsAny(prefix, `/\`) {
			return "", os.ErrInvalid
		}
		path := filepath.Join(root, prefix+rand.Text()+".md")
		payload, err := taskPayload(body, path, trailer)
		if err != nil {
			return "", err
		}
		if err := fs.WriteTextAtomicPrivate(root, path, payload, false); err != nil {
			return "", err
		}
		return path, nil
	}
	handle, err := os.CreateTemp("", prefix+"*.md")
	if err != nil {
		return "", err
	}
	path, err := filepath.Abs(handle.Name())
	if err != nil {
		handle.Close()
		os.Remove(handle.Name())
		return "", err
	}
	payload, err := taskPayload(body, path, trailer)
	if err != nil {
		handle.Close()
		os.Remove(handle.Name())
		return "", err
	}
	if _, err := io.WriteString(handle, payload); err != nil {
		handle.Close()
		os.Remove(handle.Name())
		return "", err
	}
	if err := handle.Close(); err != nil {
		os.Remove(handle.Name())
		return "", err
	}
	return path, nil
}

func WriteTaskFile(root, path, body string, trailer TaskFileTrailer) error {
	payload, err := taskPayload(body, path, trailer)
	if err != nil {
		return err
	}
	return fs.WriteTextAtomic(root, path, payload, false)
}

func TaskFileTrailerFor(rulesDir string) TaskFileTrailer {
	return func(path string) (string, error) {
		text, _, err := rules.Render(rulesDir, "templates/prompt/task-file-cleanup.md", map[string]string{"Path": AgentPath(path)})
		return text, err
	}
}

func TaskFileInstruction(rulesDir, head, path string) (string, error) {
	text, _, err := rules.Render(rulesDir, "templates/prompt/task-file-instruction.md", map[string]string{"Head": strings.TrimRight(head, " ."), "Path": AgentPath(path)})
	return text, err
}
