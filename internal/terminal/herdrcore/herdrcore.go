package herdrcore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
)

var (
	totalBudget  = 15 * time.Second
	callBudget   = 3 * time.Second
	tabWait      = 5 * time.Second
	tabPoll      = 200 * time.Millisecond
	maxConflicts = 5
)

const (
	layoutDocument = "herdr-app"
	spaceLabel     = "herdr.space"
	tabLabel       = "herdr.tab"
)

var (
	idPattern     = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	errTabMissing = errors.New("herdrcore: the new tab did not appear in the layout")
	errConflict   = errors.New("herdrcore: the layout document changed")
)

func PlaceTab(ctx context.Context, call terminal.HookCall) terminal.HookResult {
	callerID := strings.TrimSpace(call.Getenv("HC_TERMINAL_ID"))
	if callerID == "" {
		return terminal.HookResult{Status: terminal.HookOK}
	}
	ctx, cancel := context.WithTimeout(ctx, totalBudget)
	defer cancel()
	h := hc{conn: call.Conn}
	space, err := h.callerSpace(ctx, callerID)
	if err != nil {
		return degraded("herdr_core.place_failed", probe.FailureDetail(err))
	}
	if space == "" {
		return terminal.HookResult{Status: terminal.HookOK}
	}
	tab, err := newTabID()
	if err != nil {
		return degraded("herdr_core.place_failed", err.Error())
	}
	pane := call.Values["pane"]
	if _, err := h.run(ctx, "label", "--json", pane, spaceLabel+"="+space, tabLabel+"="+tab); err != nil {
		return degraded("herdr_core.place_failed", probe.FailureDetail(err))
	}
	title := tabTitle(call.Values["title"], call.Values["label"])
	if title == "" {
		return terminal.HookResult{Status: terminal.HookOK}
	}
	if err := h.placeTab(ctx, space, tab, title); err != nil {
		if errors.Is(err, errTabMissing) {
			return degraded("herdr_core.tab_missing", tabWait.String())
		}
		return degraded("herdr_core.tab_name_failed", probe.FailureDetail(err))
	}
	return terminal.HookResult{Status: terminal.HookOK}
}

func degraded(id string, args ...any) terminal.HookResult {
	return terminal.HookResult{Status: terminal.HookDegraded, Note: config.Text(id, args...)}
}

func newTabID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "tb" + hex.EncodeToString(raw[:]), nil
}

func tabTitle(title, label string) string {
	for _, candidate := range []string{title, label} {
		cleaned := strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, candidate))
		if cleaned != "" {
			return cleaned
		}
	}
	return ""
}

type hc struct {
	conn terminal.Conn
}

func (h hc) callerSpace(ctx context.Context, callerID string) (string, error) {
	out, err := h.run(ctx, "get", "--json", callerID)
	if err != nil {
		return "", err
	}
	var caller struct {
		Labels map[string]any `json:"labels"`
	}
	if err := json.Unmarshal([]byte(out), &caller); err != nil {
		return "", fmt.Errorf("hc get: %w", err)
	}
	space, _ := caller.Labels[spaceLabel].(string)
	if !idPattern.MatchString(space) {
		return "", nil
	}
	return space, nil
}

func (h hc) run(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, callBudget)
	defer cancel()
	res, err := h.conn.Run(ctx, h.conn.Program, args)
	if err != nil {
		return "", err
	}
	if res.Code != 0 {
		return "", fmt.Errorf("hc %s: exit %d: %s", args[0], res.Code, firstText(res.Stderr, res.Stdout))
	}
	return res.Stdout, nil
}

func (h hc) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	const requestID = 1
	request, err := encodeJSON(map[string]any{"jsonrpc": "2.0", "id": requestID, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, callBudget)
	defer cancel()
	run := h.conn.RunInput
	if run == nil {
		run = terminal.ProbeInputRunner
	}
	res, err := run(ctx, h.conn.Program, []string{"connect", "--json"}, request+"\n")
	if err != nil {
		return nil, err
	}
	if res.Code != 0 {
		return nil, fmt.Errorf("hc connect: exit %d: %s", res.Code, firstText(res.Stderr, res.Stdout))
	}
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		var response struct {
			ID     *int            `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
				Data    struct {
					Kind string `json:"kind"`
				} `json:"data"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(line), &response) != nil || response.ID == nil || *response.ID != requestID {
			continue
		}
		if response.Error != nil {
			if response.Error.Data.Kind == "conflict" {
				return nil, errConflict
			}
			return nil, fmt.Errorf("%s: %s", method, response.Error.Message)
		}
		return response.Result, nil
	}
	return nil, fmt.Errorf("%s: no response", method)
}

func (h hc) getLayout(ctx context.Context) (any, uint64, error) {
	raw, err := h.rpc(ctx, "doc.get", map[string]string{"name": layoutDocument})
	if err != nil {
		return nil, 0, err
	}
	var result struct {
		Value   json.RawMessage `json:"value"`
		Version uint64          `json:"version"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, 0, fmt.Errorf("doc.get: %w", err)
	}
	var doc any
	decoder := json.NewDecoder(bytes.NewReader(result.Value))
	decoder.UseNumber()
	if err := decoder.Decode(&doc); err != nil {
		return nil, 0, fmt.Errorf("doc.get: %w", err)
	}
	return doc, result.Version, nil
}

func (h hc) setLayout(ctx context.Context, doc any, version uint64) error {
	value, err := encodeJSON(doc)
	if err != nil {
		return err
	}
	_, err = h.rpc(ctx, "doc.set", map[string]any{"name": layoutDocument, "value": json.RawMessage(value), "version": version})
	return err
}

func encodeJSON(value any) (string, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func (h hc) placeTab(ctx context.Context, space, tab, title string) error {
	deadline := time.Now().Add(tabWait)
	conflicts := 0
	for {
		doc, version, err := h.getLayout(ctx)
		if err != nil {
			return err
		}
		if placeTabLast(doc, space, tab, title) {
			err := h.setLayout(ctx, doc, version)
			if !errors.Is(err, errConflict) {
				return err
			}
			if conflicts++; conflicts >= maxConflicts {
				return fmt.Errorf("doc.set: %w after %d attempts", errConflict, conflicts)
			}
			continue
		}
		if !time.Now().Before(deadline) {
			return errTabMissing
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(tabPoll):
		}
	}
}

func placeTabLast(doc any, space, tab, title string) bool {
	root, _ := doc.(map[string]any)
	spaces, _ := root["spaces"].([]any)
	for _, entry := range spaces {
		spaceEntry, _ := entry.(map[string]any)
		if spaceEntry["id"] != space {
			continue
		}
		tabs, _ := spaceEntry["tabs"].([]any)
		for i, tabValue := range tabs {
			tabEntry, _ := tabValue.(map[string]any)
			if tabEntry["id"] != tab {
				continue
			}
			tabEntry["name"] = title
			moved := make([]any, 0, len(tabs))
			moved = append(moved, tabs[:i]...)
			moved = append(moved, tabs[i+1:]...)
			spaceEntry["tabs"] = append(moved, tabValue)
			return true
		}
	}
	return false
}

func firstText(values ...string) string {
	for _, value := range values {
		if text := strings.TrimSpace(value); text != "" {
			return text
		}
	}
	return ""
}
