package terminal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dualface/kander/v2/internal/process"
)

const DefinitionSchemaVersion = 1

const (
	OpPrepare          = "prepare"
	OpCreateContainer  = "create_container"
	OpWaitReady        = "wait_ready"
	OpRunCommand       = "run_command"
	OpSetSessionMarker = "set_session_marker"
	OpPaneFacts        = "pane_facts"
	OpProcessFacts     = "process_facts"
	OpPaneDirectory    = "pane_directory"
	OpAgentList        = "agent_list"
	OpReadOutput       = "read_output"
	OpWaitOutput       = "wait_output"
	OpDeliverText      = "deliver_text"
	OpTopology         = "topology"
	OpContainerExists  = "container_exists"
	OpReverseLookup    = "reverse_lookup"
	OpFocus            = "focus"
	OpCloseContainer   = "close_container"
)

const (
	HookPointReportSession   = "report_session"
	HookPointFocusPane       = "focus_pane"
	HookPointPlaceContainer  = "place_container"
	HookPointBackgroundReady = "background_ready"
)

const (
	OnErrorFail        = "fail"
	OnErrorContinue    = "continue"
	OnErrorMetaMissing = "meta_missing"
)

type Definition struct {
	SchemaVersion int                           `json:"schema_version"`
	Name          string                        `json:"name"`
	Binary        string                        `json:"binary"`
	VersionArgs   []string                      `json:"version_args,omitempty"`
	Capabilities  DefinitionCapabilities        `json:"capabilities"`
	Address       []AddressField                `json:"address"`
	Launchers     map[string]LauncherDefinition `json:"launchers"`
	Errors        ErrorRules                    `json:"errors"`
	Hooks         map[string]string             `json:"hooks,omitempty"`
	Ops           map[string]Op                 `json:"ops"`
}

type DefinitionCapabilities struct {
	Container         bool `json:"container"`
	Focus             bool `json:"focus"`
	PaneMetadata      bool `json:"pane_metadata"`
	ForegroundProcess bool `json:"foreground_process"`
	WaitOutput        bool `json:"wait_output"`
	SessionReport     bool `json:"session_report"`
	AgentIdentity     bool `json:"agent_identity"`
	ProgramStatus     bool `json:"program_status"`
}

type AddressField struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern,omitempty"`
}

type LauncherDefinition struct {
	AutoPriority  int           `json:"auto_priority,omitempty"`
	Requires      Requires      `json:"requires"`
	Background    bool          `json:"background,omitempty"`
	OriginEnv     []string      `json:"origin_env,omitempty"`
	OriginPaneEnv string        `json:"origin_pane_env,omitempty"`
	StartedLines  []MessageLine `json:"started_lines,omitempty"`
	Ops           map[string]Op `json:"ops,omitempty"`
}

type Requires struct {
	Platform      string           `json:"platform"`
	Binary        bool             `json:"binary"`
	InsideSession bool             `json:"inside_session"`
	Env           []EnvRequirement `json:"env,omitempty"`
	Messages      RequireMessages  `json:"messages,omitempty"`
}

type EnvRequirement struct {
	Name         string   `json:"name"`
	Value        *string  `json:"value,omitempty"`
	Trim         bool     `json:"trim,omitempty"`
	BeforeBinary bool     `json:"before_binary,omitempty"`
	SkipAuto     bool     `json:"skip_auto,omitempty"`
	AutoOnly     bool     `json:"auto_only,omitempty"`
	Message      *Message `json:"message,omitempty"`
}

type RequireMessages struct {
	Platform *Message `json:"platform,omitempty"`
	Binary   *Message `json:"binary,omitempty"`
	Env      *Message `json:"env,omitempty"`
}

type ErrorRules struct {
	Gone        []string `json:"gone,omitempty"`
	MetaMissing []string `json:"meta_missing,omitempty"`
}

type Op struct {
	Steps       []Step            `json:"steps,omitempty"`
	Candidates  *Candidates       `json:"candidates,omitempty"`
	Rows        *Rows             `json:"rows,omitempty"`
	Result      map[string]string `json:"result,omitempty"`
	Unavailable []MessageLine     `json:"unavailable,omitempty"`
	ClosedWhen  Conditions        `json:"closed_when,omitempty"`
}

type Step struct {
	Store         string              `json:"store,omitempty"`
	When          Conditions          `json:"when,omitempty"`
	Argv          []string            `json:"argv,omitempty"`
	Stdin         string              `json:"stdin,omitempty"`
	UnsetEnv      []string            `json:"unset_env,omitempty"`
	Fail          *Message            `json:"fail,omitempty"`
	Output        *process.OutputSpec `json:"output,omitempty"`
	Fields        map[string]string   `json:"fields,omitempty"`
	Expect        Conditions          `json:"expect,omitempty"`
	GoneWhen      Conditions          `json:"gone_when,omitempty"`
	Poll          *Poll               `json:"poll,omitempty"`
	OnError       string              `json:"on_error,omitempty"`
	Timeout       string              `json:"timeout,omitempty"`
	StopOnSuccess bool                `json:"stop_on_success,omitempty"`
	Messages      StepMessages        `json:"messages,omitempty"`
	Delay         string              `json:"delay,omitempty"`
}

type StepMessages struct {
	Exec          *Message `json:"exec,omitempty"`
	Exit          *Message `json:"exit,omitempty"`
	Invalid       *Message `json:"invalid,omitempty"`
	NotJSON       *Message `json:"not_json,omitempty"`
	NotObject     *Message `json:"not_object,omitempty"`
	MissingResult *Message `json:"missing_result,omitempty"`
	Gone          *Message `json:"gone,omitempty"`
}

func (m StepMessages) forKind(kind ErrorKind) *Message {
	refined := map[ErrorKind]*Message{KindNotJSON: m.NotJSON, KindNotObject: m.NotObject, KindMissingResult: m.MissingResult}[kind]
	if refined != nil {
		return refined
	}
	return m.Invalid
}

type Poll struct {
	Interval string `json:"interval"`
	Timeout  string `json:"timeout"`
	Until    string `json:"until"`
}

type Candidates struct {
	Values   []string          `json:"values"`
	Steps    []Step            `json:"steps"`
	Select   []CandidateSelect `json:"select"`
	Fallback []Step            `json:"fallback,omitempty"`
}

type CandidateSelect struct {
	When   Conditions        `json:"when"`
	Result map[string]string `json:"result"`
}

type Rows struct {
	From     string            `json:"from"`
	Split    string            `json:"split,omitempty"`
	Fields   map[string]string `json:"fields"`
	Expect   Conditions        `json:"expect,omitempty"`
	Checks   []RowCheck        `json:"checks,omitempty"`
	Match    Conditions        `json:"match"`
	Session  *RowsSession      `json:"session,omitempty"`
	Result   map[string]string `json:"result"`
	Messages RowMessages       `json:"messages"`
}

type RowsSession struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type RowCheck = MessageLine

type RowMessages struct {
	Missing    *Message `json:"missing,omitempty"`
	Invalid    *Message `json:"invalid,omitempty"`
	None       *Message `json:"none,omitempty"`
	Ambiguous  *Message `json:"ambiguous,omitempty"`
	Incomplete *Message `json:"incomplete,omitempty"`
}

type MessageLine struct {
	When    Conditions `json:"when,omitempty"`
	Message Message    `json:"message"`
}

type Conditions [][]string

func (c *Conditions) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*c = Conditions{{single}}
		return nil
	}
	var groups [][]string
	if err := json.Unmarshal(data, &groups); err != nil {
		return fmt.Errorf("conditions must be a string or an array of string arrays")
	}
	*c = groups
	return nil
}

type Message struct {
	Template string
	ID       string
	Args     []Message
	Or       []Message
}

func (m *Message) UnmarshalJSON(data []byte) error {
	var template string
	if err := json.Unmarshal(data, &template); err == nil {
		*m = Message{Template: template}
		return nil
	}
	var object struct {
		ID   string    `json:"id"`
		Args []Message `json:"args"`
		Or   []Message `json:"or"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&object); err != nil {
		return fmt.Errorf("message must be a template string, {\"id\", \"args\"} or {\"or\"}: %w", err)
	}
	*m = Message{ID: object.ID, Args: object.Args, Or: object.Or}
	return nil
}

func DecodeDefinition(source string, data []byte) (*Definition, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var def Definition
	if err := decoder.Decode(&def); err != nil {
		return nil, &DefinitionError{Source: source, Detail: err.Error()}
	}
	if decoder.More() {
		return nil, &DefinitionError{Source: source, Detail: "trailing data after the definition object"}
	}
	if err := ValidateDefinition(source, &def); err != nil {
		return nil, err
	}
	return &def, nil
}

type DefinitionError struct {
	Source string
	Op     string
	Step   string
	Field  string
	Detail string
}

func (e *DefinitionError) Error() string {
	parts := []string{e.Source}
	if e.Op != "" {
		parts = append(parts, "op "+e.Op)
	}
	if e.Step != "" {
		parts = append(parts, "step "+e.Step)
	}
	if e.Field != "" {
		parts = append(parts, "field "+e.Field)
	}
	return strings.Join(parts, ": ") + ": " + e.Detail
}
