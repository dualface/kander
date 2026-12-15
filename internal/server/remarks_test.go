package server

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func TestOnlineImportRoutesSourceRemarks(t *testing.T) {
	source := v1Board(t)
	var fallback []string
	old := board.Remark
	board.Remark = func(code, _ string) { fallback = append(fallback, code) }
	t.Cleanup(func() { board.Remark = old })

	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))
	s, err := Open(Options{DataDir: t.TempDir(), Logger: logger, Remarks: func(code, text string) {
		logger.Info("board remark", "code", code, "text", strings.TrimRight(text, "\r\n"))
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})

	if _, _, err := s.register(api.RegisterProject{Name: "online"}); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	h := httptest.NewServer(s.Handler())
	t.Cleanup(h.Close)
	if _, err := onlineImport(t, s, h.URL, api.ImportRequest{Project: "online", From: source}); err != nil {
		t.Fatal(err)
	}
	h.Close()
	const partitioned = "board_journal_partitioned"
	if got := output.String(); strings.Contains(got, `code=`+partitioned) || len(fallback) != 0 {
		t.Fatalf("read-only v1 import must not run writable recovery remarks: fallback %v, log:\n%s", fallback, got)
	}
	info, err := s.projectByName("online")
	if err != nil {
		t.Fatal(err)
	}
	output.Reset()
	board.EmitRemark(info.BoardPath, partitioned, "routed remark\n")
	if got := output.String(); strings.Count(got, `msg="board remark" code=`+partitioned) != 1 || len(fallback) != 0 {
		t.Fatalf("project remark not routed to its instance: fallback %v, log:\n%s", fallback, got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	board.EmitRemark(info.BoardPath, partitioned, "fallback remark\n")
	if !slices.Equal(fallback, []string{partitioned}) {
		t.Fatalf("project remark sink outlived Close: fallback %v", fallback)
	}
}

func TestStandaloneProjectOpenAndOfflineImportUseBoardRemark(t *testing.T) {
	source := v1Board(t)
	var fallback []string
	old := board.Remark
	board.Remark = func(code, _ string) { fallback = append(fallback, code) }
	t.Cleanup(func() { board.Remark = old })
	options := Options{DataDir: t.TempDir(), Logger: slog.New(slog.DiscardHandler)}
	s, err := Open(options)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.register(api.RegisterProject{Name: "offline"}); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	const partitioned = "board_journal_partitioned"
	fallback = nil
	s, err = Open(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := s.ImportWithProgress(t.Context(), "offline", "", source, func(api.ImportProgress) {}); err != nil {
		t.Fatal(err)
	}
	if len(fallback) != 0 {
		t.Fatalf("read-only offline v1 import must not run writable recovery remarks: %v", fallback)
	}
	info, err := s.projectByName("offline")
	if err != nil {
		t.Fatal(err)
	}
	board.EmitRemark(info.BoardPath, partitioned, "standalone remark\n")
	if !slices.Equal(fallback, []string{partitioned}) {
		t.Fatalf("standalone project without Options.Remarks bypassed board.Remark: %v", fallback)
	}
}
