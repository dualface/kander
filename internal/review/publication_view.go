package review

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
)

const maxMaterialText = 4096

type publicationView struct {
	PublicationID    string                  `json:"publication_id"`
	Operation        string                  `json:"operation"`
	Status           string                  `json:"status"`
	Digest           string                  `json:"digest"`
	CreatedAt        time.Time               `json:"created_at"`
	Sanitized        bool                    `json:"sanitized"`
	Members          []publicationMemberView `json:"members"`
	Payload          any                     `json:"payload"`
	CompactedRuns    []string                `json:"compacted_runs,omitempty"`
	CompactionErrors map[string]string       `json:"compaction_errors,omitempty"`
}

type publicationMemberView struct {
	TaskID     string `json:"task_id"`
	Revision   uint64 `json:"revision"`
	Generation uint64 `json:"generation"`
	Confirmed  bool   `json:"confirmed"`
	Stale      bool   `json:"stale"`
}

type confirmResult struct {
	PublicationID string   `json:"publication_id"`
	Operation     string   `json:"operation"`
	TaskID        string   `json:"task_id"`
	Status        string   `json:"status"`
	Digest        string   `json:"digest"`
	Pending       []string `json:"pending"`
}

func confirmPublication(ctx context.Context, session *remote.Session, id, task string) (confirmResult, error) {
	publication, err := session.ConfirmReviewPublication(ctx, id, task)
	if err != nil {
		return confirmResult{}, err
	}
	return confirmResult{PublicationID: publication.ID, Operation: publication.Operation, TaskID: task, Status: "confirmed", Digest: publication.Digest, Pending: remote.UnconfirmedMembers(publication)}, nil
}

func readPublicationView(ctx context.Context, session *remote.Session, id string) (publicationView, error) {
	publication, err := session.Project.Publication(ctx, id)
	if err != nil {
		return publicationView{}, err
	}
	return newPublicationView(publication, func(member api.PublicationMember) (bool, error) { return session.MemberStale(ctx, member) })
}

func newPublicationView(publication api.Publication, stale func(api.PublicationMember) (bool, error)) (publicationView, error) {
	var text materialText
	view := publicationView{
		PublicationID: text.clean(publication.ID),
		Operation:     text.clean(publication.Operation),
		Status:        text.clean(publication.Status),
		Digest:        text.clean(publication.Digest),
		CreatedAt:     publication.CreatedAt,
		Members:       []publicationMemberView{},
	}
	for _, member := range publication.Members {
		stale, err := stale(member)
		if err != nil {
			return publicationView{}, err
		}
		view.Members = append(view.Members, publicationMemberView{TaskID: text.clean(member.TaskID), Revision: member.Revision, Generation: member.Generation, Confirmed: remote.MemberConfirmed(publication, member), Stale: stale})
	}
	var err error
	if view.Payload, err = text.payload(publication); err != nil {
		return publicationView{}, err
	}
	for _, run := range publication.CompactedRuns {
		view.CompactedRuns = append(view.CompactedRuns, text.clean(run))
	}
	for run, reason := range publication.CompactionErrors {
		if view.CompactionErrors == nil {
			view.CompactionErrors = map[string]string{}
		}
		view.CompactionErrors[text.clean(run)] = text.clean(reason)
	}
	view.Sanitized = text.replaced
	return view, nil
}

type materialText struct{ replaced bool }

var ansiSequence = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x{9b}[0-?]*[ -/]*[@-~]|(?:\x1b\]|\x{9d})[^\x07\x1b\x18\x1a\x{9c}]*(?:\x07|\x{9c}|\x1b\\)`)

func (m *materialText) clean(value string) string { return m.cleanPrefix(value, -1) }

func (m *materialText) cleanPrefix(value string, limit int) string {
	if limit < 0 && strings.IndexFunc(value, unsafeRune) < 0 {
		return value
	}
	sequences := ansiSequence.FindAllStringIndex(value, -1)
	var out strings.Builder
	for at, taken := 0, 0; at < len(value) && (limit < 0 || taken < limit); {
		if len(sequences) > 0 && sequences[0][0] == at {
			end := sequences[0][1]
			r, _ := utf8.DecodeRuneInString(value[at:])
			m.mark(&out, r)
			taken += utf8.RuneCountInString(value[at:end])
			at, sequences = end, sequences[1:]
			continue
		}
		r, size := utf8.DecodeRuneInString(value[at:])
		if unsafeRune(r) {
			m.mark(&out, r)
		} else {
			out.WriteRune(r)
		}
		at += size
		taken++
	}
	return out.String()
}

func (m *materialText) mark(out *strings.Builder, r rune) {
	m.replaced = true
	fmt.Fprintf(out, "<U+%04X>", r)
}

func unsafeRune(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return r == 0x200e || r == 0x200f || r == 0x061c
}

func (m *materialText) payload(publication api.Publication) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(publication.Payload))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("publication material is not JSON: %w", err)
	}
	object, ok := value.(map[string]any)
	if !ok || publication.Operation != "review-prepare" {
		return m.value(value), nil
	}
	raw, present := object["originals"]
	files, err := summarizeOriginals(raw)
	if err != nil {
		return nil, err
	}
	delete(object, "originals")
	cleaned := m.object(object)
	if present {
		cleaned["originals"] = m.originals(files)
	}
	return cleaned, nil
}

type originalSummary struct {
	name   string
	bytes  int
	sha256 string
}

func summarizeOriginals(value any) ([]originalSummary, error) {
	if value == nil {
		return nil, nil
	}
	files, ok := value.(map[string]any)
	if !ok {
		return nil, archiveError("publication material has invalid originals")
	}
	list := make([]originalSummary, 0, len(files))
	for _, name := range slices.Sorted(maps.Keys(files)) {
		var data []byte
		if files[name] != nil {
			encoded, ok := files[name].(string)
			if !ok {
				return nil, archiveError("publication material has invalid originals")
			}
			var err error
			if data, err = base64.StdEncoding.DecodeString(encoded); err != nil {
				return nil, archiveError("publication material has invalid originals")
			}
		}
		sum := sha256.Sum256(data)
		list = append(list, originalSummary{name: name, bytes: len(data), sha256: hex.EncodeToString(sum[:])})
	}
	return list, nil
}

func (m *materialText) originals(files []originalSummary) any {
	if files == nil {
		return nil
	}
	list := make([]any, len(files))
	for i, file := range files {
		list[i] = map[string]any{"name": m.clean(file.name), "bytes": file.bytes, "sha256": file.sha256}
	}
	return list
}

func (m *materialText) value(value any) any {
	switch v := value.(type) {
	case string:
		length := utf8.RuneCountInString(v)
		if length <= maxMaterialText {
			return m.clean(v)
		}
		sum := sha256.Sum256([]byte(v))
		return map[string]any{"text": m.cleanPrefix(v, maxMaterialText), "truncated": true, "length": length, "sha256": hex.EncodeToString(sum[:])}
	case []any:
		list := make([]any, len(v))
		for i, item := range v {
			list[i] = m.value(item)
		}
		return list
	case map[string]any:
		return m.object(v)
	}
	return value
}

func (m *materialText) object(object map[string]any) map[string]any {
	cleaned := make(map[string]any, len(object))
	for _, key := range slices.Sorted(maps.Keys(object)) {
		name := m.clean(key)
		for n := 2; ; n++ {
			if _, taken := cleaned[name]; !taken {
				break
			}
			name = fmt.Sprintf("%s#%d", m.clean(key), n)
		}
		cleaned[name] = m.value(object[key])
	}
	return cleaned
}
