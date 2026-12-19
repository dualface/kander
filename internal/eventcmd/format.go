package eventcmd

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
)

func parseTimestamp(flagName, raw string) (time.Time, error) {
	ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, command.Usage("events.invalid_time", flagName, command.Escape(raw))
	}
	return ts.UTC(), nil
}

type listFlagValue struct {
	dst      *[]string
	flagName string
	maxItems int
	count    int
	validate func(string) error
}

func (v *listFlagValue) String() string {
	if v.dst == nil {
		return ""
	}
	return strings.Join(*v.dst, ",")
}

func (v *listFlagValue) Type() string { return "string" }

func (v *listFlagValue) Set(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return command.Usage("board.option_requires_a_value", v.flagName)
	}
	for part := range strings.SplitSeq(raw, ",") {
		item := strings.TrimSpace(part)
		if item == "" {
			return command.Usage("events.empty_list_item", v.flagName)
		}
		v.count++
		if v.count > v.maxItems {
			return command.Usage("events.too_many_filters", v.flagName, v.maxItems)
		}
		if v.validate != nil {
			if err := v.validate(item); err != nil {
				return err
			}
		}
		if !slices.Contains(*v.dst, item) {
			*v.dst = append(*v.dst, item)
		}
	}
	return nil
}

func registerProjectFlag(flags *pflag.FlagSet, dst *[]string) {
	flags.Var(&listFlagValue{
		dst:      dst,
		flagName: "--project",
		maxItems: api.MaxEventProjectFilters,
		validate: validateProjectFilter,
	}, "project", "")
}

func registerTypeFlag(flags *pflag.FlagSet, dst *[]string) {
	flags.Var(&listFlagValue{
		dst:      dst,
		flagName: "--type",
		maxItems: api.MaxEventTypeFilters,
		validate: func(raw string) error {
			if !api.ValidEventTypeFilter(raw) {
				return command.Usage("events.invalid_type", command.Escape(raw))
			}
			return nil
		},
	}, "type", "")
}

type checkedOnceString struct {
	dst   *string
	set   bool
	flag  string
	valid func(string) error
}

func (v *checkedOnceString) String() string {
	if v.dst == nil {
		return ""
	}
	return *v.dst
}

func (v *checkedOnceString) Type() string { return "string" }

func (v *checkedOnceString) Set(raw string) error {
	if v.set {
		return command.Usage("cli.error_duplicate_option", v.flag)
	}
	if v.valid != nil {
		if err := v.valid(raw); err != nil {
			return err
		}
	}
	*v.dst, v.set = raw, true
	return nil
}

func registerCheckedOnce(flags *pflag.FlagSet, dst *string, name string, valid func(string) error) {
	flags.Var(&checkedOnceString{dst: dst, flag: "--" + name, valid: valid}, name, "")
}

type timestampFlagValue struct {
	dst  **time.Time
	raw  string
	set  bool
	flag string
}

func (v *timestampFlagValue) String() string { return v.raw }
func (v *timestampFlagValue) Type() string   { return "timestamp" }

func (v *timestampFlagValue) Set(raw string) error {
	if v.set {
		return command.Usage("cli.error_duplicate_option", v.flag)
	}
	ts, err := parseTimestamp(v.flag, raw)
	if err != nil {
		return err
	}
	*v.dst = &ts
	v.raw, v.set = raw, true
	return nil
}

func registerTimestampFlag(flags *pflag.FlagSet, dst **time.Time, name string) {
	flags.Var(&timestampFlagValue{dst: dst, flag: "--" + name}, name, "")
}

type uint64FlagValue struct {
	dst     *uint64
	set     bool
	flag    string
	minVal  uint64
	errCode string
}

func (v *uint64FlagValue) String() string {
	if v.dst == nil {
		return "0"
	}
	return strconv.FormatUint(*v.dst, 10)
}

func (v *uint64FlagValue) Type() string { return "uint64" }

func (v *uint64FlagValue) Set(raw string) error {
	if v.set {
		return command.Usage("cli.error_duplicate_option", v.flag)
	}
	parsed, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || parsed < v.minVal {
		return command.Usage(v.errCode, command.Escape(raw))
	}
	*v.dst, v.set = parsed, true
	return nil
}

type intFlagValue struct {
	dst     *int
	set     bool
	flag    string
	minVal  int
	maxVal  int
	errCode string
}

func (v *intFlagValue) String() string {
	if v.dst == nil {
		return "0"
	}
	return strconv.Itoa(*v.dst)
}

func (v *intFlagValue) Type() string { return "int" }

func (v *intFlagValue) Set(raw string) error {
	if v.set {
		return command.Usage("cli.error_duplicate_option", v.flag)
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || parsed < v.minVal || (v.maxVal > 0 && parsed > v.maxVal) {
		if v.maxVal > 0 {
			return command.Usage(v.errCode, command.Escape(raw), v.maxVal)
		}
		return command.Usage(v.errCode, command.Escape(raw))
	}
	*v.dst, v.set = parsed, true
	return nil
}

func formatEventProject(ev api.Event) string {
	return cmp.Or(ev.ProjectName, ev.ProjectID, "-")
}

func formatEventSubject(ev api.Event) string {
	if ev.TaskID != "" {
		return ev.TaskID
	}
	if ev.SubjectKind != "" && ev.SubjectID != "" {
		return ev.SubjectKind + ":" + ev.SubjectID
	}
	if ev.GroupID != "" {
		return "group:" + ev.GroupID
	}
	return cmp.Or(ev.SubjectID, ev.OrderID, ev.RequestID, "-")
}

func formatEventType(ev api.Event) string {
	return cmp.Or(ev.Type, ev.Kind, "-")
}

func formatEventTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

func formatTailLine(ev api.Event) string {
	line := fmt.Sprintf("%d  %s  %s  %s  %s  %s  %s",
		ev.Seq,
		formatEventTime(ev.At),
		formatEventType(ev),
		formatEventProject(ev),
		formatEventSubject(ev),
		cmp.Or(ev.Actor, "-"),
		cmp.Or(ev.Source, "-"),
	)
	if ev.Type == api.EventTypeHandoffFinished {
		var report struct {
			Summary string `json:"summary"`
			Command string `json:"report_command"`
		}
		if json.Unmarshal(ev.Data, &report) == nil && report.Summary != "" {
			line += "  " + command.Escape(report.Summary) + "  " + command.Escape(report.Command)
		}
	}
	return line
}
