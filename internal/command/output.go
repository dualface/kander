package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dualface/kander/v2/internal/config"
)

const (
	CodeUsage       = "usage"
	CodeInteractive = "interactive_required"
	CodeFailed      = "failed"
)

type Notice struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Failure struct {
	Code    string
	Status  int
	Message string
	Err     error
}

func (f *Failure) Error() string {
	switch {
	case f.Message != "":
		return f.Message
	case f.Err != nil:
		return f.Err.Error()
	}
	return f.Code
}

func (f *Failure) Unwrap() error { return f.Err }

func Coded(code string, err error) error { return &Failure{Code: code, Err: err} }

func Interactive(reason string) error {
	return &Failure{Code: CodeInteractive, Status: 2, Message: reason}
}

type Classifier func(err error) (code, message string, ok bool)

var (
	classifiersMu sync.Mutex
	classifiers   []Classifier
)

func RegisterClassifier(c Classifier) {
	classifiersMu.Lock()
	defer classifiersMu.Unlock()
	classifiers = append(classifiers, c)
}

func Describe(err error) (code, message string) {
	var failure *Failure
	if errors.As(err, &failure) && failure.Code != "" {
		return failure.Code, describeMessage(failure)
	}
	var usage *UsageError
	if errors.As(err, &usage) {
		return CodeUsage, usage.Message
	}
	classifiersMu.Lock()
	known := slices.Clone(classifiers)
	classifiersMu.Unlock()
	for _, classify := range known {
		if code, message, ok := classify(err); ok {
			return code, message
		}
	}
	return CodeFailed, err.Error()
}

func describeMessage(f *Failure) string {
	if f.Message != "" || f.Err == nil {
		return f.Error()
	}
	_, message := Describe(f.Err)
	return message
}

func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

type session struct {
	mu             sync.Mutex
	json           bool
	provisional    bool
	streaming      bool
	started        bool
	result         []byte
	status         int
	notices        []Notice
	failure        error
	reported       bool
	remarked       map[string]bool
	stdinConsumed  bool
	stdinData      []byte
	stdinErr       error
	stdinTruncated bool
}

var current session

func (s *session) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.json, s.provisional, s.streaming, s.started = false, false, false, false
	s.result, s.status, s.notices, s.failure, s.reported = nil, 0, nil, nil, false
	s.remarked = nil
	s.stdinConsumed, s.stdinData, s.stdinErr, s.stdinTruncated = false, nil, nil, false
}

func FirstRemark(key string) bool {
	current.mu.Lock()
	defer current.mu.Unlock()
	if current.remarked[key] {
		return false
	}
	if current.remarked == nil {
		current.remarked = map[string]bool{}
	}
	current.remarked[key] = true
	return true
}

func JSON() bool {
	current.mu.Lock()
	defer current.mu.Unlock()
	return current.json
}

type jsonFlag struct{}

func (jsonFlag) String() string { return "false" }
func (jsonFlag) Type() string   { return "bool" }
func (jsonFlag) Set(raw string) error {
	on, err := strconv.ParseBool(raw)
	if err != nil {
		return err
	}
	current.mu.Lock()
	current.json = on
	current.mu.Unlock()
	return nil
}

func addJSONFlag(root *cobra.Command) {
	f := root.PersistentFlags().VarPF(jsonFlag{}, "json", "", "")
	f.NoOptDefVal = "true"
}

func scanJSON(root *cobra.Command, args []string) bool {
	var target *cobra.Command
	if root != nil {
		if found, _, err := root.Find(args); err == nil && found != nil {
			target = found
		} else {
			target = root
		}
		if target.DisableFlagParsing {
			return false
		}
	}
	var flags pflag.FlagSet
	flags.Init("json", pflag.ContinueOnError)
	flags.SetInterspersed(true)
	flags.SetOutput(io.Discard)
	flags.ParseErrorsAllowlist.UnknownFlags = true
	if target != nil {
		copyScanFlags(&flags, target)
	}
	if flags.Lookup("help") == nil {
		short := ""
		if flags.ShorthandLookup("h") == nil {
			short = "h"
		}
		helpFlag := flags.VarPF(scanDiscardValue{}, "help", short, "")
		helpFlag.NoOptDefVal = "true"
	}
	value := flags.Bool("json", false, "")
	_ = flags.Parse(args)
	return *value
}

type scanDiscardValue struct{}

func (scanDiscardValue) String() string   { return "" }
func (scanDiscardValue) Set(string) error { return nil }
func (scanDiscardValue) Type() string     { return "string" }

func copyScanFlags(dst *pflag.FlagSet, target *cobra.Command) {
	add := func(src *pflag.FlagSet) {
		if src == nil {
			return
		}
		src.VisitAll(func(f *pflag.Flag) {
			if f.Name == "json" || dst.Lookup(f.Name) != nil {
				return
			}
			short := f.Shorthand
			if short != "" && dst.ShorthandLookup(short) != nil {
				short = ""
			}
			copied := dst.VarPF(scanDiscardValue{}, f.Name, short, "")
			if f.NoOptDefVal != "" {
				copied.NoOptDefVal = f.NoOptDefVal
			}
		})
	}
	add(target.LocalNonPersistentFlags())
	for c := target; c != nil; c = c.Parent() {
		add(c.PersistentFlags())
	}
}

func NoJSON() error {
	if JSON() {
		return Usage("cli.error_json_unsupported")
	}
	return nil
}

func Streaming(c *cobra.Command) *cobra.Command {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	c.Annotations[streamingAnnotation] = "true"
	return c
}

const streamingAnnotation = "kander/streaming"

func Result(v any) int { return ResultStatus(v, 0) }

func ResultStatus(v any, status int) int {
	data, err := marshal(v)
	if err == nil && !bytes.HasPrefix(data, []byte("{")) {
		err = errors.New("the result of a command must be a JSON object")
	}
	if err != nil {
		return Fail(err)
	}
	current.mu.Lock()
	current.result, current.status = data, status
	current.mu.Unlock()
	return status
}

func Object(v any) int { return ObjectStatus(v, 0) }

func ObjectStatus(v any, status int) int {
	if JSON() {
		return ResultStatus(v, status)
	}
	if code := Emit(v); code != 0 {
		return code
	}
	return status
}

func Emit(v any) int {
	data, err := marshal(v)
	if err != nil {
		return Fail(err)
	}
	if _, err := os.Stdout.Write(append(data, '\n')); err != nil {
		return Fail(err)
	}
	StreamStarted()
	return 0
}

func StreamStarted() {
	current.mu.Lock()
	if !current.json || !current.streaming || current.started {
		current.mu.Unlock()
		return
	}
	current.started = true
	pending := current.notices
	current.notices = nil
	current.mu.Unlock()
	for _, notice := range pending {
		streamNotice(notice)
	}
}

var streamLineWriter = func(line string) error {
	_, err := os.Stderr.WriteString(line + "\n")
	return err
}

func SetStreamLineWriter(w func(line string) error) (restore func()) {
	current.mu.Lock()
	previous := streamLineWriter
	streamLineWriter = w
	current.mu.Unlock()
	return func() {
		current.mu.Lock()
		streamLineWriter = previous
		current.mu.Unlock()
	}
}

func streamNotice(notice Notice) {
	data, err := marshal(map[string]any{"notice": notice})
	if err != nil {
		return
	}
	current.mu.Lock()
	write := streamLineWriter
	current.mu.Unlock()
	_ = write(string(data))
}

func Notify(code, text string) {
	if !JSON() {
		fmt.Fprint(os.Stderr, withNewline(text))
		return
	}
	notice := Notice{Code: code, Message: strings.TrimRight(text, "\r\n")}
	current.mu.Lock()
	line := current.streaming && current.started
	if !line {
		current.notices = append(current.notices, notice)
	}
	current.mu.Unlock()
	if line {
		streamNotice(notice)
	}
}

func MergeNotices(notices []Notice, text func(first Notice, more int) string) []Notice {
	counts := map[string]int{}
	var merged []Notice
	for _, notice := range notices {
		if counts[notice.Code]++; counts[notice.Code] == 1 {
			merged = append(merged, notice)
		}
	}
	for i, notice := range merged {
		if more := counts[notice.Code] - 1; more > 0 {
			merged[i].Message = text(notice, more)
		}
	}
	return merged
}

func MergePendingNotices(text func(first Notice, more int) string) {
	current.mu.Lock()
	defer current.mu.Unlock()
	current.notices = MergeNotices(current.notices, text)
}

func NoticeWriter(code string) io.Writer { return noticeWriter(code) }

type noticeWriter string

func (w noticeWriter) Write(data []byte) (int, error) {
	Notify(string(w), string(data))
	return len(data), nil
}

func withNewline(text string) string {
	if strings.HasSuffix(text, "\n") {
		return text
	}
	return text + "\n"
}

func Fail(err error) int { return FailStatus(1, err) }

func FailStatus(status int, err error) int {
	var failure *Failure
	if errors.As(err, &failure) && failure.Status != 0 {
		status = failure.Status
	}
	current.mu.Lock()
	if current.failure == nil {
		current.failure = err
	}
	jsonMode := current.json
	current.mu.Unlock()
	if !jsonMode {
		_, message := Describe(err)
		fmt.Fprintf(os.Stderr, "kander: %s\n", message)
	}
	return status
}

func ErrorLine(err error) string {
	code, message := Describe(err)
	if !JSON() {
		return "kander: " + message
	}
	object := map[string]any{"error": Notice{Code: code, Message: message}}
	current.mu.Lock()
	if len(current.notices) > 0 && current.streaming {
		object["notices"] = current.notices
	}
	current.mu.Unlock()
	data, _ := marshal(object)
	return string(data)
}

func FailReported(err error) int {
	current.mu.Lock()
	if current.failure == nil {
		current.failure = err
	}
	current.reported = true
	current.mu.Unlock()
	return 1
}

func finish(c *cobra.Command, err error) int {
	current.mu.Lock()
	jsonMode := current.json || (current.provisional && err != nil && isUsage(err))
	streaming := current.streaming
	result, status, notices, failure := current.result, current.status, current.notices, current.failure
	reported := current.reported
	current.mu.Unlock()

	if !jsonMode {
		return Report(c, err)
	}
	if err == nil {
		if !streaming || len(result) > 0 {
			if werr := writeResult(result, notices); werr != nil {
				return writeFailed(werr)
			}
		} else {
			for _, notice := range notices {
				streamNotice(notice)
			}
		}
		return status
	}
	var exit *ExitError
	if errors.As(err, &exit) {
		if failure == nil {
			if len(result) > 0 {
				if werr := writeResult(result, notices); werr != nil {
					return writeFailed(werr)
				}
				return exit.Code
			}
			failure = fmt.Errorf("exit status %d", exit.Code)
		}
		err = failure
		status = exit.Code
	} else {
		status = 1
	}
	var f *Failure
	var usage *UsageError
	switch {
	case errors.As(err, &usage):
		status = 2
	case errors.As(err, &f) && f.Status != 0:
		status = f.Status
	}
	if reported {
		return status
	}
	code, message := Describe(err)
	object := map[string]any{"error": Notice{Code: code, Message: message}}
	if len(notices) > 0 {
		object["notices"] = notices
	}
	data, _ := marshal(object)
	fmt.Fprintln(os.Stderr, string(data))
	return status
}

func isUsage(err error) bool {
	var usage *UsageError
	return errors.As(err, &usage)
}

func writeResult(result []byte, notices []Notice) error {
	if len(result) == 0 {
		result = []byte("{}")
	}
	if len(notices) > 0 {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(result, &fields); err == nil && fields != nil {
			if raw, exists := fields["notices"]; exists {
				var merged []Notice
				_ = json.Unmarshal(raw, &merged)
				merged = append(merged, notices...)
				extra, err := marshal(merged)
				if err != nil {
					return err
				}
				fields["notices"] = extra
				encoded, err := marshal(fields)
				if err != nil {
					return err
				}
				result = encoded
			} else {
				extra, err := marshal(notices)
				if err != nil {
					return err
				}
				body := bytes.TrimSuffix(result, []byte("}"))
				if len(bytes.TrimSpace(body)) > 1 {
					body = append(body, ',')
				}
				result = append(append(append(body, []byte(`"notices":`)...), extra...), '}')
			}
		}
	}
	_, err := os.Stdout.Write(append(result, '\n'))
	return err
}

func writeFailed(err error) int {
	code, message := Describe(err)
	data, _ := marshal(map[string]any{"error": Notice{Code: code, Message: message}})
	fmt.Fprintln(os.Stderr, string(data))
	return 1
}

func begin(root *cobra.Command, args []string) {
	current.reset()
	config.ForgetServerPolicies()
	current.mu.Lock()
	current.provisional = scanJSON(root, args)
	current.mu.Unlock()
}

func useProvisionalJSON() {
	current.mu.Lock()
	current.json = current.provisional
	current.mu.Unlock()
}

func markStreaming(c *cobra.Command) {
	if c.Annotations[streamingAnnotation] == "true" {
		current.mu.Lock()
		current.streaming = true
		current.mu.Unlock()
	}
}
