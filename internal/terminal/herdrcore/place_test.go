package herdrcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

const layoutBefore = `{
  "spaces": [
    {"folder": "/a", "id": "sp1", "name": "", "pinned": 9007199254740993, "tabs": [
      {"id": "tbCaller", "name": "", "root": {"children": [{"size": {"weight": 0.520574152469635}, "content": {"terminal": "t1"}}], "type": "row"}},
      {"id": "tbRight", "name": "right", "root": null}
    ]},
    {"folder": "/b", "id": "sp2", "name": "second", "tabs": [
      {"id": "tbOther", "name": "kept", "root": null}
    ]}
  ],
  "future": {"id": 18446744073709551615, "text": "a<b>&c"}
}`

type fakeHC struct {
	t           *testing.T
	callerGet   string
	terminals   string
	getErr      bool
	listErr     bool
	labelErr    bool
	docErr      bool
	docNotFound bool
	setErr      bool
	appearAfter int
	neverAppear bool
	conflicts   int
	insertAfter string
	lateTab     string
	blockInput  bool

	layout    string
	version   uint64
	labels    [][]string
	gets      int
	listCalls int
	reads     int
	sets      int
	pending   string
	pendingS  string
}

func (f *fakeHC) conn() terminal.Conn {
	return terminal.Conn{
		Program: "hc",
		Run: func(ctx context.Context, _ string, args []string) (probe.Result, error) {
			switch args[0] {
			case "get":
				f.gets++
				if f.getErr {
					return probe.Result{Code: 3, Stderr: `{"error":{"kind":"not_found"}}`}, nil
				}
				return probe.Result{Stdout: f.callerGet}, nil
			case "label":
				f.labels = append(f.labels, append([]string{}, args...))
				if f.labelErr {
					return probe.Result{Code: 5, Stderr: "down"}, nil
				}
				var space, tab string
				for _, arg := range args[3:] {
					switch {
					case strings.HasPrefix(arg, "herdr.space="):
						space = strings.TrimPrefix(arg, "herdr.space=")
					case strings.HasPrefix(arg, "herdr.tab="):
						tab = strings.TrimPrefix(arg, "herdr.tab=")
					}
				}
				f.pendingS, f.pending = space, tab
				return probe.Result{Stdout: `{}`}, nil
			}
			f.t.Fatalf("unexpected hc %q", args)
			return probe.Result{}, nil
		},
		RunInput: func(ctx context.Context, _ string, args []string, input string) (probe.Result, error) {
			if f.blockInput {
				<-ctx.Done()
				return probe.Result{}, ctx.Err()
			}
			if !reflect.DeepEqual(args, []string{"connect", "--json"}) {
				f.t.Fatalf("unexpected argv %q", args)
			}
			var request struct {
				ID     int             `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if err := json.Unmarshal([]byte(input), &request); err != nil {
				f.t.Fatalf("request %q: %v", input, err)
			}
			event := `{"event":"layout.changed"}` + "\n"
			reply := func(result string) probe.Result {
				return probe.Result{Stdout: event + `{"jsonrpc":"2.0","id":` + strconv.Itoa(request.ID) + `,"result":` + result + "}\n"}
			}
			fail := func(kind string) probe.Result {
				return probe.Result{Stdout: event + `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"m","data":{"kind":"` + kind + `"}}}` + "\n"}
			}
			switch request.Method {
			case "terminal.list":
				f.listCalls++
				if f.listErr {
					return fail("internal"), nil
				}
				terms := f.terminals
				if terms == "" {
					terms = "[]"
				}
				var compact bytes.Buffer
				if err := json.Compact(&compact, []byte(terms)); err != nil {
					f.t.Fatalf("compact terminals: %v", err)
				}
				return reply(`{"terminals":` + compact.String() + `}`), nil
			case "doc.get":
				if f.docErr {
					return fail("internal"), nil
				}
				if f.docNotFound {
					return fail("not_found"), nil
				}
				f.reads++
				if f.pending != "" && !f.neverAppear && f.reads > f.appearAfter {
					f.addTab()
				}
				return reply(`{"value":` + f.layout + `,"version":` + strconv.FormatUint(f.version, 10) + `}`), nil
			case "doc.set":
				if f.docErr || f.setErr {
					return fail("internal"), nil
				}
				f.sets++
				var params struct {
					Name    string          `json:"name"`
					Value   json.RawMessage `json:"value"`
					Version uint64          `json:"version"`
				}
				if err := json.Unmarshal(request.Params, &params); err != nil || params.Name != "herdr-app" {
					f.t.Fatalf("params %s: %v", request.Params, err)
				}
				if f.conflicts > 0 {
					f.conflicts--
					if f.lateTab != "" {
						f.appendTab(f.pendingS, f.lateTab)
						f.lateTab = ""
					}
					f.version++
					return fail("conflict"), nil
				}
				if params.Version != f.version {
					return fail("conflict"), nil
				}
				f.layout = string(params.Value)
				f.version++
				return reply(`{"version":` + strconv.FormatUint(f.version, 10) + `}`), nil
			}
			f.t.Fatalf("unexpected method %q", request.Method)
			return probe.Result{}, nil
		},
	}
}

func (f *fakeHC) addTab() {
	doc := decode(f.t, f.layout)
	spaces := doc["spaces"].([]any)
	for _, entry := range spaces {
		space := entry.(map[string]any)
		if space["id"] != f.pendingS {
			continue
		}
		tabs := space["tabs"].([]any)
		added := map[string]any{"id": f.pending, "name": "", "root": nil}
		at := len(tabs)
		for i, tab := range tabs {
			if tab.(map[string]any)["id"] == f.insertAfter {
				at = i + 1
			}
		}
		space["tabs"] = append(tabs[:at:at], append([]any{added}, tabs[at:]...)...)
	}
	f.layout = encode(f.t, doc)
	f.version++
	f.pending = ""
}

func (f *fakeHC) appendTab(spaceID, id string) {
	doc := decode(f.t, f.layout)
	for _, entry := range doc["spaces"].([]any) {
		space := entry.(map[string]any)
		if space["id"] == spaceID {
			space["tabs"] = append(space["tabs"].([]any), map[string]any{"id": id, "name": "late", "root": nil})
		}
	}
	f.layout = encode(f.t, doc)
	f.version++
}

func decode(t *testing.T, text string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var doc map[string]any
	testassert.NoErr(t, decoder.Decode(&doc))
	return doc
}

func encode(t *testing.T, doc any) string {
	t.Helper()
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	testassert.NoErr(t, encoder.Encode(doc))
	return strings.TrimSpace(out.String())
}

func tabName(t *testing.T, layout, tab string) any {
	t.Helper()
	for _, space := range decode(t, layout)["spaces"].([]any) {
		for _, entry := range space.(map[string]any)["tabs"].([]any) {
			if entry.(map[string]any)["id"] == tab {
				return entry.(map[string]any)["name"]
			}
		}
	}
	t.Fatalf("tab %q not in %s", tab, layout)
	return nil
}

func tabOrder(t *testing.T, layout, spaceID string) []string {
	t.Helper()
	for _, space := range decode(t, layout)["spaces"].([]any) {
		if space.(map[string]any)["id"] != spaceID {
			continue
		}
		var ids []string
		for _, entry := range space.(map[string]any)["tabs"].([]any) {
			ids = append(ids, entry.(map[string]any)["id"].(string))
		}
		return ids
	}
	t.Fatalf("space %q not in %s", spaceID, layout)
	return nil
}

func newFake(t *testing.T, callerLabels string) *fakeHC {
	t.Helper()
	oldTotal, oldCall, oldWait, oldPoll, oldMax := totalBudget, callBudget, tabWait, tabPoll, maxConflicts
	t.Cleanup(func() {
		totalBudget, callBudget, tabWait, tabPoll, maxConflicts = oldTotal, oldCall, oldWait, oldPoll, oldMax
	})
	totalBudget, callBudget, tabWait, tabPoll = 5*time.Second, time.Second, 300*time.Millisecond, time.Millisecond
	var compact bytes.Buffer
	testassert.NoErr(t, json.Compact(&compact, []byte(layoutBefore)))
	return &fakeHC{t: t, layout: compact.String(), version: 52, callerGet: `{"address":"t3","labels":` + callerLabels + `}`}
}

func place(f *fakeHC, env map[string]string, title, label string) terminal.HookResult {
	return placeWithProject(f, env, title, label, "")
}

func placeWithProject(f *fakeHC, env map[string]string, title, label, project string) terminal.HookResult {
	return PlaceTab(context.Background(), terminal.HookCall{
		Launcher: "herdr-core", Point: terminal.HookPointPlaceContainer, Conn: f.conn(),
		Getenv: func(key string) string { return env[key] },
		Values: map[string]string{"container": "t9", "pane": "t9", "title": title, "label": label, "project": project},
	})
}

var callerEnv = map[string]string{"HC_TERMINAL_ID": "t3"}

func placedLabels(t *testing.T, f *fakeHC) (space, tab string) {
	t.Helper()
	testassert.Eq(t, len(f.labels), 1, "labels=%q", f.labels)
	args := f.labels[0]
	testassert.False(t, len(args) != 5 || args[0] != "label" || args[1] != "--json" || args[2] != "t9", "label argv=%q", args)
	return strings.TrimPrefix(args[3], "herdr.space="), strings.TrimPrefix(args[4], "herdr.tab=")
}

func TestPlaceTabNamesNewTab(t *testing.T) {
	for _, labels := range []string{`{"herdr.space":"sp1","herdr.tab":"tbCaller","where":"w / 1"}`, `{"herdr.space":"sp1"}`} {
		for _, insertAfter := range []string{"tbCaller", "tbRight"} {
			f := newFake(t, labels)
			f.insertAfter = insertAfter
			f.appearAfter = 2
			if result := place(f, callerEnv, "Open each agent", "kb-x"); result.Status != terminal.HookOK {
				t.Fatalf("labels %s insertAfter %q: %+v", labels, insertAfter, result)
			}
			testassert.Eq(t, f.sets, 1, "insertAfter %q: sets=%d, want the rename and the move in one write", insertAfter, f.sets)
			space, tab := placedLabels(t, f)
			testassert.False(t, space != "sp1" || !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(tab) || tab == "tbCaller", "space=%q tab=%q", space, tab)
			for _, arg := range f.labels[0] {
				if strings.HasPrefix(arg, "where=") {
					t.Fatalf("where copied: %q", f.labels[0])
				}
			}
			want := decode(t, layoutBefore)
			sp1 := want["spaces"].([]any)[0].(map[string]any)
			sp1["tabs"] = append(sp1["tabs"].([]any), map[string]any{"id": tab, "name": "Open each agent", "root": nil})
			if got := decode(t, f.layout); !reflect.DeepEqual(got, want) {
				t.Fatalf("insertAfter %q: layout changed beyond the tab name and place\n got=%s\nwant=%s", insertAfter, encode(t, got), encode(t, want))
			}
			for _, text := range []string{"9007199254740993", "18446744073709551615", "0.520574152469635", "a<b>&c"} {
				testassert.Contains(t, f.layout, text, "layout lost %q: %s", text, f.layout)
			}
		}
	}
}

func TestPlaceTabWithoutCallerSpace(t *testing.T) {
	for name, tc := range map[string]struct {
		env    map[string]string
		labels string
	}{
		"no HC_TERMINAL_ID":  {nil, `{"herdr.space":"sp1","herdr.tab":"tb"}`},
		"blank id":           {map[string]string{"HC_TERMINAL_ID": "  "}, `{"herdr.space":"sp1"}`},
		"no labels":          {callerEnv, `null`},
		"only tab":           {callerEnv, `{"herdr.tab":"tb1"}`},
		"empty space":        {callerEnv, `{"herdr.space":""}`},
		"illegal space":      {callerEnv, `{"herdr.space":"sp 1"}`},
		"non-string space":   {callerEnv, `{"herdr.space":1}`},
		"forged label value": {callerEnv, `{"note":"{\"herdr.space\":\"x\"}"}`},
	} {
		f := newFake(t, tc.labels)
		if result := place(f, tc.env, "t", "l"); result.Status != terminal.HookOK {
			t.Fatalf("%s: %+v", name, result)
		}
		testassert.False(t, len(f.labels) != 0 || f.reads != 0 || f.sets != 0, "%s: labels=%q reads=%d sets=%d", name, f.labels, f.reads, f.sets)
		testassert.False(t, tc.env == nil && f.gets != 0, "%s: read the caller without an ID", name)
	}
}

func TestPlaceTabProjectSpaceWithoutCallerID(t *testing.T) {
	t.Run("unique live terminal foreground.cwd wins over cwd and places tab last", func(t *testing.T) {
		f := newFake(t, `{}`)
		f.insertAfter = "tbCaller"
		f.terminals = `[
			{"address":"t1","state":"live","cwd":"/elsewhere","foreground":{"cwd":"/a"},"labels":{"herdr.space":"sp1"}}
		]`
		res := placeWithProject(f, nil, "Worker task", "kb-worker", "/a")
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		space, tab := placedLabels(t, f)
		testassert.Eq(t, space, "sp1")
		testassert.Eq[any](t, tabName(t, f.layout, tab), "Worker task")
		order := tabOrder(t, f.layout, "sp1")
		testassert.Eq(t, order[len(order)-1], tab)
		testassert.Eq(t, f.gets, 0)
		testassert.Eq(t, f.listCalls, 1)
	})

	t.Run("worktree subdirectory matches project and multiple terminals in same space stay unique", func(t *testing.T) {
		f := newFake(t, `{}`)
		f.terminals = `[
			{"address":"t1","state":"live","cwd":"/a/worktrees/task-1/g1","labels":{"herdr.space":"sp1"}},
			{"address":"t2","state":"live","cwd":"/a/internal/worker","labels":{"herdr.space":"sp1"}}
		]`
		res := placeWithProject(f, nil, "Subdir task", "kb-sub", "/a")
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		space, _ := placedLabels(t, f)
		testassert.Eq(t, space, "sp1")
	})

	t.Run("excludes self pane, remote panes, finished panes, sibling prefix, and invalid space", func(t *testing.T) {
		f := newFake(t, `{}`)
		f.terminals = `[
			{"address":"t9","state":"live","cwd":"/b","labels":{"herdr.space":"sp1"}},
			{"address":"remote/t1","state":"live","cwd":"/b","labels":{"herdr.space":"sp1"}},
			{"address":"t2","state":"finished","cwd":"/b","labels":{"herdr.space":"sp1"}},
			{"address":"t3","state":"live","cwd":"/b-other","labels":{"herdr.space":"sp1"}},
			{"address":"t4","state":"live","cwd":"/b","labels":{"herdr.space":"bad space"}}
		]`
		res := placeWithProject(f, nil, "Layout fallback", "kb-b", "/b")
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		space, tab := placedLabels(t, f)
		testassert.Eq(t, space, "sp2")
		testassert.Eq[any](t, tabName(t, f.layout, tab), "Layout fallback")
	})

	t.Run("ambiguous live terminals across two spaces silently skip without polling", func(t *testing.T) {
		f := newFake(t, `{}`)
		f.terminals = `[
			{"address":"t1","state":"live","cwd":"/a","labels":{"herdr.space":"sp1"}},
			{"address":"t2","state":"live","cwd":"/a/sub","labels":{"herdr.space":"sp2"}}
		]`
		res := placeWithProject(f, nil, "Ambiguous", "kb-amb", "/a")
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		testassert.Len(t, f.labels, 0)
		testassert.Eq(t, f.reads, 0)
		testassert.Eq(t, f.sets, 0)
	})

	t.Run("zero matches in live terminals and layout silently skip without polling", func(t *testing.T) {
		f := newFake(t, `{}`)
		f.terminals = `[{"address":"t1","state":"live","cwd":"/other","labels":{"herdr.space":"sp1"}}]`
		res := placeWithProject(f, nil, "Unmatched", "kb-none", "/unmatched")
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		testassert.Len(t, f.labels, 0)
		testassert.Eq(t, f.reads, 1)
		testassert.Eq(t, f.sets, 0)
	})

	t.Run("ambiguous layout folder matches silently skip", func(t *testing.T) {
		f := newFake(t, `{}`)
		f.layout = `{"spaces":[{"folder":"/dup","id":"sp1","tabs":[]},{"folder":"/dup","id":"sp2","tabs":[]}]}`
		f.terminals = `[]`
		res := placeWithProject(f, nil, "Dup", "kb-dup", "/dup")
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		testassert.Len(t, f.labels, 0)
		testassert.Eq(t, f.sets, 0)
	})

	t.Run("missing herdr-app document on layout fallback silently skips", func(t *testing.T) {
		f := newFake(t, `{}`)
		f.docNotFound = true
		f.terminals = `[]`
		res := placeWithProject(f, nil, "NoApp", "kb-noapp", "/a")
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		testassert.Len(t, f.labels, 0)
		testassert.Eq(t, f.sets, 0)
	})

	t.Run("trailing whitespace in POSIX directory names is preserved", func(t *testing.T) {
		const layoutWithSpaces = `{"spaces":[{"folder":"/work/app","id":"sp1","tabs":[{"id":"tb1","name":"a","root":null}]},{"folder":"/work/app ","id":"sp2","tabs":[{"id":"tb2","name":"b","root":null}]}]}`
		for _, tc := range []struct {
			name      string
			terminals string
		}{
			{"empty terminal list", `[]`},
			{"live terminal in untrimmed sibling path", `[{"address":"t1","state":"live","cwd":"/work/app","labels":{"herdr.space":"sp1"}}]`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newFake(t, `{}`)
				f.layout = layoutWithSpaces
				f.terminals = tc.terminals
				res := placeWithProject(f, nil, "Space dir", "kb-space", "/work/app ")
				testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
				space, tab := placedLabels(t, f)
				testassert.Eq(t, space, "sp2")
				testassert.Eq[any](t, tabName(t, f.layout, tab), "Space dir")
				order := tabOrder(t, f.layout, "sp2")
				testassert.Eq(t, order[len(order)-1], tab)
			})
		}
	})

	t.Run("non-empty HC_TERMINAL_ID keeps caller-only behavior without project fallback", func(t *testing.T) {
		f := newFake(t, `{}`)
		f.terminals = `[{"address":"t1","state":"live","cwd":"/a","labels":{"herdr.space":"sp1"}}]`
		res := placeWithProject(f, callerEnv, "CallerOnly", "kb-caller", "/a")
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		testassert.Eq(t, f.gets, 1)
		testassert.Eq(t, f.listCalls, 0)
		testassert.Len(t, f.labels, 0)
	})

	t.Run("IO failures in project-space path degrade without failing launch", func(t *testing.T) {
		cases := map[string]func(*fakeHC){
			"terminal.list error": func(f *fakeHC) { f.listErr = true },
			"doc.get fallback error": func(f *fakeHC) {
				f.terminals = `[]`
				f.docErr = true
			},
			"label error": func(f *fakeHC) {
				f.terminals = `[{"address":"t1","state":"live","cwd":"/a","labels":{"herdr.space":"sp1"}}]`
				f.labelErr = true
			},
			"doc.set error": func(f *fakeHC) {
				f.terminals = `[{"address":"t1","state":"live","cwd":"/a","labels":{"herdr.space":"sp1"}}]`
				f.setErr = true
			},
		}
		for name, setup := range cases {
			t.Run(name, func(t *testing.T) {
				f := newFake(t, `{}`)
				setup(f)
				res := placeWithProject(f, nil, "IOFail", "kb-io", "/a")
				testassert.Eq(t, res.Status, terminal.HookDegraded, "%+v", res)
				testassert.NotEq(t, res.Note, "")
			})
		}
	})
}

func TestPlaceTabDegrades(t *testing.T) {
	const placed = `{"herdr.space":"sp1","herdr.tab":"tbCaller"}`
	cases := map[string]func(*fakeHC){
		"caller read fails":   func(f *fakeHC) { f.getErr = true },
		"caller not JSON":     func(f *fakeHC) { f.callerGet = "not json" },
		"label fails":         func(f *fakeHC) { f.labelErr = true },
		"layout read fails":   func(f *fakeHC) { f.docErr = true },
		"tab never appears":   func(f *fakeHC) { f.neverAppear = true },
		"space not in layout": func(f *fakeHC) { f.callerGet = `{"labels":{"herdr.space":"gone"}}` },
	}
	for name, setup := range cases {
		f := newFake(t, placed)
		setup(f)
		result := place(f, callerEnv, "t", "l")
		testassert.False(t, result.Status != terminal.HookDegraded || result.Note == "", "%s: %+v", name, result)
		testassert.Eq(t, f.sets, 0, "%s: wrote the layout", name)
	}
}

func TestPlaceTabRetriesConflicts(t *testing.T) {
	f0 := newFake(t, `{"herdr.space":"sp1"}`)
	f0.insertAfter = "tbCaller"
	f0.conflicts = 1
	f0.lateTab = "tbLate"
	if result := place(f0, callerEnv, "name", "l"); result.Status != terminal.HookOK {
		t.Fatalf("%+v", result)
	}
	_, tab0 := placedLabels(t, f0)
	testassert.DeepEq(t, tabOrder(t, f0.layout, "sp1"), []string{"tbCaller", "tbRight", "tbLate", tab0}, "a tab Herdr App appended during the conflict: sp1 tabs")
	testassert.False(t, tabName(t, f0.layout, tab0) != "name" || tabName(t, f0.layout, "tbLate") != "late", "names wrong: %s", f0.layout)

	f := newFake(t, `{"herdr.space":"sp1"}`)
	f.conflicts = 1
	if result := place(f, callerEnv, "name", "l"); result.Status != terminal.HookOK {
		t.Fatalf("%+v", result)
	}
	testassert.Eq(t, f.sets, 2, "sets=%d, want a conflict then a success", f.sets)
	if _, tab := placedLabels(t, f); tabName(t, f.layout, tab) != "name" {
		t.Fatalf("tab not named: %s", f.layout)
	}

	f = newFake(t, `{"herdr.space":"sp1"}`)
	f.conflicts = 100
	result := place(f, callerEnv, "name", "l")
	testassert.Eq(t, result.Status, terminal.HookDegraded, "%+v", result)
	testassert.Eq(t, f.sets, maxConflicts, "sets=%d, want the cap %d", f.sets, maxConflicts)
}

func TestPlaceTabTotalBudget(t *testing.T) {
	f := newFake(t, `{"herdr.space":"sp1"}`)
	f.blockInput = true
	totalBudget = 60 * time.Millisecond
	start := time.Now()
	result := place(f, callerEnv, "t", "l")
	testassert.Eq(t, result.Status, terminal.HookDegraded, "%+v", result)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("hook ran %v past its budget", elapsed)
	}
}

func TestPlaceTabTitleIsData(t *testing.T) {
	for _, tc := range []struct{ title, label, want string }{
		{"say \"hi\" \\ <b>\x00\x1b[31m\n tail", "l", `say "hi" \ <b>[31m tail`},
		{"", "kb-fallback", "kb-fallback"},
		{"\x01\x02", "kb-fallback", "kb-fallback"},
		{`"],"x":{`, "l", `"],"x":{`},
	} {
		f := newFake(t, `{"herdr.space":"sp1"}`)
		if result := place(f, callerEnv, tc.title, tc.label); result.Status != terminal.HookOK {
			t.Fatalf("%q: %+v", tc.title, result)
		}
		_, tab := placedLabels(t, f)
		testassert.Eq[any](t, tabName(t, f.layout, tab), tc.want, "title %q: name", tc.title)
		testassert.NoKey(t, decode(t, f.layout), "x", "title %q injected a field", tc.title)
	}
}

func TestPlaceTabWithoutAnyTitle(t *testing.T) {
	f := newFake(t, `{"herdr.space":"sp1"}`)
	if result := place(f, callerEnv, "\x01", "\x02"); result.Status != terminal.HookOK {
		t.Fatalf("%+v", result)
	}
	testassert.False(t, len(f.labels) != 1 || f.reads != 0, "labels=%q reads=%d", f.labels, f.reads)
}

func TestPlaceTabLastIgnoresMalformedDocuments(t *testing.T) {
	for _, doc := range []any{nil, "x", []any{}, map[string]any{"spaces": "x"}, map[string]any{"spaces": []any{1, map[string]any{"id": "sp", "tabs": []any{nil}}}}} {
		testassert.False(t, placeTabLast(doc, "sp", "tb", "n"), "named a tab in %v", doc)
	}
}

func TestRPCErrors(t *testing.T) {
	f := newFake(t, `{}`)
	conn := f.conn()
	conn.RunInput = func(context.Context, string, []string, string) (probe.Result, error) {
		return probe.Result{Stdout: `{"id":7,"result":{}}` + "\n"}, nil
	}
	testassert.ErrContains(t, testassert.ErrOf((hc{conn: conn}).rpc(context.Background(), "doc.get", nil)), "no response")
	conn.RunInput = func(context.Context, string, []string, string) (probe.Result, error) {
		return probe.Result{Code: 2, Stderr: "boom"}, nil
	}
	testassert.ErrContains(t, testassert.ErrOf((hc{conn: conn}).rpc(context.Background(), "doc.get", nil)), "boom")
	conn.RunInput = func(context.Context, string, []string, string) (probe.Result, error) {
		return probe.Result{}, errors.New("spawn failed")
	}
	testassert.Err(t, testassert.ErrOf((hc{conn: conn}).rpc(context.Background(), "doc.get", nil)), "spawn failure not reported")
}

func TestPlaceTabFallbackSpaceAndSnapshot(t *testing.T) {
	t.Run("SnapshotCallerSpace reads valid space and ignores errors or invalid values", func(t *testing.T) {
		f := newFake(t, `{"herdr.space":"sp1"}`)
		testassert.Eq(t, SnapshotCallerSpace(t.Context(), f.conn(), func(k string) string { return callerEnv[k] }), "sp1")

		f.getErr = true
		testassert.Eq(t, SnapshotCallerSpace(t.Context(), f.conn(), func(k string) string { return callerEnv[k] }), "")

		f = newFake(t, `{"herdr.space":"bad space"}`)
		testassert.Eq(t, SnapshotCallerSpace(t.Context(), f.conn(), func(k string) string { return callerEnv[k] }), "")
		testassert.Eq(t, SnapshotCallerSpace(t.Context(), f.conn(), func(string) string { return "" }), "")
	})

	t.Run("closed caller terminal uses fallback_space", func(t *testing.T) {
		f := newFake(t, `{"herdr.space":"sp1"}`)
		f.getErr = true
		res := PlaceTab(t.Context(), terminal.HookCall{
			Launcher: "herdr-core",
			Point:    terminal.HookPointPlaceContainer,
			Conn:     f.conn(),
			Getenv:   func(k string) string { return callerEnv[k] },
			Values: map[string]string{
				"container":       "t9",
				"pane":            "t9",
				"title":           "Fallback tab",
				"label":           "kb-fb",
				"project":         "/b",
				"fallback_space":  "sp1",
				"origin_fallback": "true",
			},
		})
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		space, tab := placedLabels(t, f)
		testassert.Eq(t, space, "sp1")
		testassert.Eq[any](t, tabName(t, f.layout, tab), "Fallback tab")
	})

	t.Run("closed caller terminal without fallback_space falls back to project space when origin_fallback is true", func(t *testing.T) {
		f := newFake(t, `{}`)
		f.getErr = true
		f.terminals = `[{"address":"t1","state":"live","cwd":"/b","labels":{"herdr.space":"sp2"}}]`
		res := PlaceTab(t.Context(), terminal.HookCall{
			Launcher: "herdr-core",
			Point:    terminal.HookPointPlaceContainer,
			Conn:     f.conn(),
			Getenv:   func(k string) string { return callerEnv[k] },
			Values: map[string]string{
				"container":       "t9",
				"pane":            "t9",
				"title":           "Project fallback tab",
				"label":           "kb-pfb",
				"project":         "/b",
				"origin_fallback": "true",
			},
		})
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		space, tab := placedLabels(t, f)
		testassert.Eq(t, space, "sp2")
		testassert.Eq[any](t, tabName(t, f.layout, tab), "Project fallback tab")
	})

	t.Run("closed caller terminal without fallback_space or origin_fallback still degrades", func(t *testing.T) {
		f := newFake(t, `{"herdr.space":"sp1"}`)
		f.getErr = true
		res := placeWithProject(f, callerEnv, "Degrade", "kb-deg", "/a")
		testassert.Eq(t, res.Status, terminal.HookDegraded, "%+v", res)
		testassert.Len(t, f.labels, 0)
	})

	t.Run("empty caller ID with valid fallback_space skips terminal.list", func(t *testing.T) {
		f := newFake(t, `{}`)
		res := PlaceTab(t.Context(), terminal.HookCall{
			Launcher: "herdr-core",
			Point:    terminal.HookPointPlaceContainer,
			Conn:     f.conn(),
			Getenv:   func(string) string { return "" },
			Values: map[string]string{
				"container":      "t9",
				"pane":           "t9",
				"title":          "Direct snapshot",
				"label":          "kb-ds",
				"project":        "/b",
				"fallback_space": "sp1",
			},
		})
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
		space, _ := placedLabels(t, f)
		testassert.Eq(t, space, "sp1")
		testassert.Eq(t, f.listCalls, 0)
	})
}
