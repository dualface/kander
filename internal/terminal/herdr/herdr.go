package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
)

var reportSeq atomic.Int64

func ReportSession(ctx context.Context, call terminal.HookCall) terminal.HookResult {
	if call.Report == nil {
		return terminal.HookResult{Status: terminal.HookFailed, Err: errors.New("herdr session hook requires a report")}
	}
	err := reportSession(ctx, call)
	if errors.Is(err, terminal.ErrNoReportChannel) {
		return terminal.HookResult{Status: terminal.HookDegraded, Note: err.Error()}
	}
	if err != nil {
		return terminal.HookResult{Status: terminal.HookFailed, Err: err}
	}
	return terminal.HookResult{Status: terminal.HookOK}
}

func FocusPane(ctx context.Context, call terminal.HookCall) terminal.HookResult {
	if err := focusPane(ctx, call.Getenv("HERDR_SOCKET_PATH"), call.Values["pane"]); err != nil {
		return terminal.HookResult{Status: terminal.HookDegraded, Note: probe.FailureDetail(err)}
	}
	return terminal.HookResult{Status: terminal.HookOK}
}

func CheckOriginReady(ctx context.Context, conn terminal.Conn, getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	workspace := strings.TrimSpace(getenv("HERDR_WORKSPACE_ID"))
	if workspace == "" {
		return false
	}
	if socketPath := strings.TrimSpace(getenv("HERDR_SOCKET_PATH")); socketPath != "" {
		dialCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		ch, err := dialChannel(dialCtx, socketPath)
		cancel()
		if err != nil {
			return false
		}
		_ = ch.Close()
	}
	run := conn.Run
	if run == nil {
		run = terminal.ProbeRunner
	}
	probeCtx, cancel := probe.WithDefaultTimeout(ctx)
	defer cancel()
	res, err := run(probeCtx, conn.Program, []string{"workspace", "get", workspace})
	if err != nil || res.Code != 0 {
		return false
	}
	var response struct {
		Error  any `json:"error"`
		Result *struct {
			WorkspaceID string `json:"workspace_id"`
			Workspace   *struct {
				WorkspaceID string `json:"workspace_id"`
				ID          string `json:"id"`
			} `json:"workspace"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &response); err != nil || response.Error != nil || response.Result == nil {
		return false
	}
	gotID := response.Result.WorkspaceID
	if gotID == "" && response.Result.Workspace != nil {
		gotID = response.Result.Workspace.WorkspaceID
		if gotID == "" {
			gotID = response.Result.Workspace.ID
		}
	}
	return gotID == "" || gotID == workspace
}

func textError(id string, args ...any) *probe.Error {
	return &probe.Error{Message: config.Text(id, args...)}
}

func orNA(value string) string {
	if value == "" {
		return "N/A"
	}
	return value
}

func withBoundConn(ctx context.Context, conn net.Conn, deadline time.Time, ignoreDeadlineErr bool, fn func() error) error {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := conn.SetDeadline(deadline); err != nil && !ignoreDeadlineErr {
		return err
	}
	return fn()
}

func focusPane(ctx context.Context, socket, pane string) error {
	if socket == "" {
		return errors.New(config.Text("focus.socket_missing"))
	}
	conn, err := dialChannel(ctx, socket)
	if err != nil {
		return err
	}
	return sendPaneFocus(ctx, conn, pane)
}

func sendPaneFocus(parent context.Context, conn net.Conn, pane string) error {
	ctx, cancel := probe.WithDefaultTimeout(parent)
	defer cancel()
	deadline, _ := ctx.Deadline()
	return withBoundConn(ctx, conn, deadline, false, func() error {
		const requestID = "kander-focus"
		request := struct {
			ID     string            `json:"id"`
			Method string            `json:"method"`
			Params map[string]string `json:"params"`
		}{requestID, "pane.focus", map[string]string{"pane_id": pane}}
		if err := json.NewEncoder(conn).Encode(request); err != nil {
			return err
		}
		var response struct {
			ID     string `json:"id"`
			Result struct {
				Type string `json:"type"`
				Pane struct {
					ID string `json:"pane_id"`
				} `json:"pane"`
			} `json:"result"`
		}
		if err := json.NewDecoder(io.LimitReader(conn, 64*1024)).Decode(&response); err != nil {
			return err
		}
		if response.ID != requestID || response.Result.Type != "pane_info" || response.Result.Pane.ID != pane {
			return errors.New(config.Text("focus.pane_rejected"))
		}
		return nil
	})
}

func reportSession(ctx context.Context, call terminal.HookCall) error {
	report := *call.Report
	socketPath := strings.TrimSpace(call.Getenv("HERDR_SOCKET_PATH"))
	if socketPath == "" {
		return terminal.ErrNoReportChannel
	}
	seq := reportSeq.Add(1)
	if n := time.Now().UnixNano(); n > seq {
		reportSeq.Store(n)
		seq = n
	}
	requestID := "kander:" + report.Agent + ":" + strconv.Itoa(int(seq))
	req := map[string]any{
		"id":     requestID,
		"method": "pane.report_agent_session",
		"params": map[string]any{
			"pane_id":          report.Pane,
			"source":           "herdr:" + report.Agent,
			"agent":            report.Agent,
			"seq":              seq,
			"agent_session_id": report.Reference,
		},
	}
	payload, _ := json.Marshal(req)
	payload = append(payload, '\n')
	dialCtx, cancelDial := context.WithTimeout(ctx, report.Deadline.Sub(report.Now()))
	conn, err := dialChannel(dialCtx, socketPath)
	cancelDial()
	if err != nil {
		return err
	}
	var line []byte
	if err := withBoundConn(ctx, conn, report.Deadline, true, func() error {
		if _, err := conn.Write(payload); err != nil {
			return err
		}
		var readErr error
		line, readErr = bufio.NewReader(conn).ReadBytes('\n')
		if err := ctx.Err(); err != nil {
			return err
		}
		if readErr != nil && len(line) == 0 {
			return textError("launch.herdr_socket_returned_no_response")
		}
		return nil
	}); err != nil {
		return err
	}
	var response map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(line))), &response); err != nil {
		return textError("launch.herdr_socket_response_is_not_valid_json", err.Error())
	}
	result, _ := response["result"].(map[string]any)
	id, _ := response["id"].(string)
	typ, _ := result["type"].(string)
	if id != requestID || typ != "ok" {
		return textError("launch.herdr_socket_response_is_not_ok")
	}
	remaining := report.Deadline.Sub(report.Now())
	if remaining <= 0 {
		return textError("launch.timed_out_reading_back_the_herdr_session_identity")
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	backend, ok := terminal.Lookup(call.Launcher)
	if !ok {
		return terminal.ErrUnsupported
	}
	facts, err := backend.PaneFacts(ctx, report.Conn, report.Pane)
	if err != nil {
		return err
	}
	if facts.Gone {
		return textError("launch.pane_does_not_exist_2", report.Pane)
	}
	verdict, detail := terminal.MatchAgentSession(ctx, report.Agent, facts.AgentSessionKind, facts.AgentSession, report.Reference)
	if verdict == terminal.SessionMatches {
		return nil
	}
	actual := orNA(facts.AgentSession)
	if verdict == terminal.SessionUncertain {
		actual = detail
	}
	return textError("launch.herdr_session_identity_read_back_mismatch_reported_pane", report.Reference, actual)
}
