package svcinstall

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type loginTasks struct {
	schtasks
	runKey, definitions string
}

func nativeTasks(s schtasks) platform {
	return loginTasks{s, `Software\Microsoft\Windows\CurrentVersion\Run`, `Software\Kander\Services`}
}

func (s loginTasks) loginLocation(k Kind) string { return `HKCU\` + s.runKey + `\` + s.task(k) }

func (s loginTasks) location(k Kind) string {
	if _, found, err := loginValue(s.runKey, s.task(k)); found || err != nil {
		return s.loginLocation(k)
	}
	return s.schtasks.location(k)
}

func loginValue(path, name string) (string, bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer key.Close()
	value, typ, err := key.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if typ != registry.SZ {
		return "", false, registry.ErrUnexpectedType
	}
	return value, true, nil
}

func saveLoginValue(path, name, value string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(name, value)
}

func deleteLoginValue(path, name string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.DeleteValue(name)
}

func loginCommand(spec Spec) (string, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	return `"` + filepath.Join(dir, "conhost.exe") + `" --headless "` + spec.Executable + `" service run --login ` + string(spec.Kind), nil
}

func (s loginTasks) definition(k Kind) (marker, bool, error) {
	name := s.task(k)
	command, found, err := loginValue(s.runKey, name)
	if err != nil {
		return marker{}, false, err
	}
	text, stored, err := loginValue(s.definitions, name)
	if err != nil {
		return marker{}, false, err
	}
	if !found && !stored {
		return marker{}, false, nil
	}
	m, ok := decodeMarker([]byte(text))
	valid := ok && m.Kind == k && m.Schema == schtasksMarkerSchema && validate(m.Spec, `"`) == nil && filepath.IsAbs(m.Executable)
	if !found {
		location := `HKCU\` + s.definitions + `\` + name
		canonical, err := encodeMarkerWithSchema(m.Schema, m.Spec)
		if !valid || err != nil || canonical != text {
			return marker{}, false, &ForeignError{Location: location}
		}
		return marker{}, false, &LoginOrphan{Installed{Kind: k, Manager: LoginManager, Location: location, Managed: true, Spec: m.Spec}}
	}
	expected, err := loginCommand(m.Spec)
	if err != nil {
		return marker{}, false, err
	}
	if !valid || expected != command {
		return marker{}, false, &ForeignError{Location: s.loginLocation(k)}
	}
	return m, true, nil
}

func taskMissing(err error) bool {
	if err == nil {
		return false
	}
	for _, language := range []uint32{0, 0x409} {
		var buf [512]uint16
		n, e := windows.FormatMessage(windows.FORMAT_MESSAGE_FROM_SYSTEM|windows.FORMAT_MESSAGE_IGNORE_INSERTS, 0, uint32(windows.ERROR_FILE_NOT_FOUND), language, buf[:], nil)
		if e == nil && n > 0 && strings.HasSuffix(strings.TrimSpace(err.Error()), strings.TrimSpace(windows.UTF16ToString(buf[:n]))) {
			return true
		}
	}
	return false
}

func (s loginTasks) query(ctx context.Context, k Kind) ([]byte, bool, error) {
	out, err := s.schtasks.schtasks(ctx, "/Query", "/TN", s.task(k), "/XML")
	if err != nil {
		if taskMissing(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	desc, _ := taskDescription(decodeTaskOutput(out))
	return []byte(desc), true, nil
}

func (s loginTasks) read(ctx context.Context, k Kind) ([]byte, bool, error) {
	m, found, err := s.definition(k)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return s.query(ctx, k)
	}
	text, err := encodeMarkerWithSchema(m.Schema, m.Spec)
	return []byte(text), true, err
}

func (s loginTasks) write(ctx context.Context, k Kind, data []byte) error {
	old, existing, err := s.definition(k)
	if err != nil {
		return err
	}
	var taskErr error
	if !existing {
		taskErr = s.schtasks.write(ctx, k, data)
		if taskErr == nil {
			return nil
		}
		var exit *exec.ExitError
		if !errors.As(taskErr, &exit) || ctx.Err() != nil {
			return taskErr
		}
		if _, found, queryErr := s.query(ctx, k); found || queryErr != nil {
			return errors.Join(taskErr, queryErr)
		}
	}
	desc, _ := taskDescription(string(data))
	m, ok := decodeMarker([]byte(desc))
	if !ok || m.Kind != k {
		return errors.New("invalid Windows service definition")
	}
	command, err := loginCommand(m.Spec)
	if err != nil {
		return errors.Join(taskErr, err)
	}
	if len(utf16.Encode([]rune(command))) >= 260 {
		return errors.Join(taskErr, fmt.Errorf("Run command exceeds the Windows limit for %s", k))
	}
	text, err := encodeMarkerWithSchema(m.Schema, m.Spec)
	if err != nil {
		return err
	}
	name := s.task(k)
	if err = saveLoginValue(s.definitions, name, text); err != nil {
		return errors.Join(taskErr, err)
	}
	if existing && old.Executable == m.Executable {
		return nil
	}
	if err = saveLoginValue(s.runKey, name, command); err != nil {
		if existing {
			previous, _ := encodeMarkerWithSchema(old.Schema, old.Spec)
			return errors.Join(err, saveLoginValue(s.definitions, name, previous))
		}
		return errors.Join(taskErr, err, deleteLoginValue(s.definitions, name))
	}
	return nil
}

func (s loginTasks) start(ctx context.Context, k Kind) error {
	_, found, err := s.definition(k)
	if err != nil {
		return err
	}
	if !found {
		return s.schtasks.start(ctx, k)
	}
	return runLoginShim(ctx, k, false)
}

func (s loginTasks) restart(ctx context.Context, k Kind) error {
	_, found, err := s.definition(k)
	if err != nil {
		return err
	}
	if found {
		if err := runLoginShim(ctx, k, true); err != nil {
			return err
		}
	}
	return ErrProtocolStop
}

func runLoginShim(ctx context.Context, k Kind, check bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, exe, "service", "run", "--login", string(k))
	if check {
		cmd.Args = append(cmd.Args, "--check")
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return commandError(exe, cmd.Args[1:], out, err)
	}
	return nil
}

func (s loginTasks) remove(ctx context.Context, k Kind) error {
	_, found, err := s.definition(k)
	var orphan *LoginOrphan
	if errors.As(err, &orphan) {
		return deleteLoginValue(s.definitions, s.task(k))
	}
	if err != nil {
		return err
	}
	if !found {
		return s.schtasks.remove(ctx, k)
	}
	if err := deleteLoginValue(s.runKey, s.task(k)); err != nil {
		return err
	}
	return deleteLoginValue(s.definitions, s.task(k))
}

func (s loginTasks) state(ctx context.Context, k Kind) (State, error) {
	_, found, err := s.definition(k)
	if err != nil {
		return State{}, err
	}
	if !found {
		return s.schtasks.state(ctx, k)
	}
	return State{Loaded: true, Active: "registered"}, nil
}
