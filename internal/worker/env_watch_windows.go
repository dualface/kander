//go:build windows

package worker

import (
	"context"
	"fmt"
	"sync"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// registryNotifyFilter asks for changes of the values of a key. REG_NOTIFY_THREAD_AGNOSTIC keeps
// a registration alive when the thread that made it exits: a goroutine can move between threads.
const registryNotifyFilter = windows.REG_NOTIFY_CHANGE_LAST_SET | windows.REG_NOTIFY_THREAD_AGNOSTIC

// environmentKeys are the registry keys the environment of a user comes from.
var environmentKeys = []struct {
	root registry.Key
	path string
}{
	{registry.CURRENT_USER, `Environment`},
	{registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
}

// defaultWatcher watches the registry environment keys.
func defaultWatcher() EnvironmentWatcher { return watchRegistryEnvironment }

// watchRegistryEnvironment calls changed after every change of a value of the user or the system
// environment key, until ctx ends. Each key has an auto-reset event that an asynchronous
// RegNotifyChangeKeyValue signals once; the registration is renewed after each signal.
func watchRegistryEnvironment(ctx context.Context, changed func()) error {
	var keys []registry.Key
	var events []windows.Handle
	defer func() {
		for _, key := range keys {
			key.Close()
		}
		for _, event := range events {
			windows.CloseHandle(event)
		}
	}()
	for _, k := range environmentKeys {
		key, err := registry.OpenKey(k.root, k.path, registry.NOTIFY)
		if err != nil {
			return fmt.Errorf("open %s: %w", k.path, err)
		}
		keys = append(keys, key)
		event, err := windows.CreateEvent(nil, 0, 0, nil)
		if err != nil {
			return fmt.Errorf("create the event of %s: %w", k.path, err)
		}
		events = append(events, event)
		if err := notifyKeyChange(key, event); err != nil {
			return fmt.Errorf("watch %s: %w", k.path, err)
		}
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return fmt.Errorf("create the stop event: %w", err)
	}
	// The goroutine that sets the stop event ends before the event is closed.
	returned := make(chan struct{})
	var signaler sync.WaitGroup
	signaler.Go(func() {
		select {
		case <-ctx.Done():
			windows.SetEvent(stop)
		case <-returned:
		}
	})
	defer func() {
		close(returned)
		signaler.Wait()
		windows.CloseHandle(stop)
	}()
	handles := append(append([]windows.Handle(nil), events...), stop)
	for {
		result, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if err != nil {
			return fmt.Errorf("wait for a registry change: %w", err)
		}
		index := int(result - windows.WAIT_OBJECT_0)
		if index == len(events) || ctx.Err() != nil {
			return nil
		}
		if index < 0 || index > len(events) {
			return fmt.Errorf("unexpected wait result %#x", result)
		}
		if err := notifyKeyChange(keys[index], events[index]); err != nil {
			return fmt.Errorf("watch %s again: %w", environmentKeys[index].path, err)
		}
		changed()
	}
}

// notifyKeyChange registers event for the next change of a value of key.
func notifyKeyChange(key registry.Key, event windows.Handle) error {
	return windows.RegNotifyChangeKeyValue(windows.Handle(key), false, registryNotifyFilter, event, true)
}
