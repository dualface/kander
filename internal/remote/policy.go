package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

const CodePolicyUnsupported = "policy_unsupported"

var policyLockWait = 2 * time.Second

func policyLockBudget(ctx context.Context) time.Duration {
	wait := policyLockWait
	if deadline, ok := ctx.Deadline(); ok {
		wait = min(wait, time.Until(deadline)/4)
	}
	return max(wait, 0)
}

func PolicySnapshot(p api.ProjectPolicy) config.PolicySnapshot {
	return config.PolicySnapshot{Epoch: p.Epoch, Revision: p.Revision, Values: p.Values, UpdatedAt: p.UpdatedAt, UpdatedBy: p.UpdatedBy}
}

func RefreshPolicy(ctx context.Context, home, serverURL, projectID string, fetch func() (*api.ProjectPolicy, error)) (cacheErr, err error) {

	lockCtx, cancel := context.WithTimeout(ctx, policyLockBudget(ctx))
	refresh, cacheErr := config.BeginPolicyRefresh(lockCtx, home, serverURL, projectID)
	cancel()
	if refresh != nil {
		defer refresh.End()
	} else if err := ctx.Err(); err != nil {
		return cacheErr, err
	}
	policy, err := fetch()
	if err != nil {
		return cacheErr, err
	}
	var snapshot config.PolicySnapshot
	if policy != nil {
		snapshot = PolicySnapshot(*policy)
	}
	config.RememberServerPolicy(home, serverURL, projectID, snapshot)
	if policy == nil || refresh == nil {
		return cacheErr, nil
	}
	_, cacheErr = refresh.Store(snapshot)
	return cacheErr, nil
}

func (s *Session) FetchPolicy(ctx context.Context) (policy api.ProjectPolicy, cacheErr error, err error) {
	cacheErr, err = RefreshPolicy(ctx, s.Home, s.ServerURL, s.Info.ID, func() (*api.ProjectPolicy, error) {
		answer, err := s.Project.Policy(ctx)
		policy = answer
		return &answer, err
	})
	if err != nil {
		return api.ProjectPolicy{}, nil, err
	}
	return policy, cacheErr, nil
}

func CredentialPolicy(home string, c Credential) config.PolicyCache {
	return config.ReadPolicyCache(home, c.ServerURL, c.ProjectID)
}

func applySessionPolicy(cfg *config.Config, info api.Project, cacheErr error, quiet bool) {
	applySessionPolicyWith(cfg, info, cacheErr, quiet, nil)
}

func applySessionPolicyWith(cfg *config.Config, info api.Project, cacheErr error, quiet bool, onRemark func(code, text string)) {
	reportCacheFailureWith(cacheErr, onRemark)
	var snapshot config.PolicySnapshot
	if info.Policy != nil {
		snapshot = PolicySnapshot(*info.Policy)
	}
	config.ApplyServerPolicy(cfg, snapshot)
	if quiet {
		return
	}
	for _, notice := range cfg.Policy.Notices {

		if notice.Code != config.NoticePolicyOverride && command.FirstRemark("policy\x00"+notice.Code+"\x00"+notice.Message) {
			emitRemark(onRemark, notice.Code, notice.Message)
		}
	}
}

func newPolicyCommand() *cobra.Command {
	show := &cobra.Command{
		Use:  "show",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error { return runPolicyShow() },
	}
	var yes bool
	initialize := &cobra.Command{
		Use:  "init",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error {

			if !yes && !policyInteractive() {
				return fail(command.Interactive(config.Text("policy.init_needs_yes")))
			}
			return runPolicyInit(yes)
		},
	}
	initialize.Flags().BoolVar(&yes, "yes", false, "")
	set := &cobra.Command{
		Use: "set <key> <value>",
		Args: func(c *cobra.Command, args []string) error {
			if err := command.Args(2, 2)(c, args); err != nil {
				return err
			}
			if !slices.Contains(config.PolicyLeafPaths(), args[0]) {
				return command.Usage("policy.set_unknown_key", command.Escape(args[0]), strings.Join(config.PolicyLeafPaths(), ", "))
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error { return runPolicySet(args[0], args[1]) },
	}
	return command.Group("policy", command.RequireProject(show), command.RequireProject(initialize), command.RequireProject(set))
}

var (
	policyPromptIn io.Reader = os.Stdin
	policyTerminal           = func() bool {
		return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
	}
)

func policyInteractive() bool { return interactiveSession(policyTerminal) }

func openPolicySession() (context.Context, *Session, *config.Config, func(), error) {
	base, cancel := commandContext()
	cfg, err := config.Load(false)
	if err != nil {
		cancel()
		return nil, nil, nil, nil, err
	}
	dir, _ := os.Getwd()
	s, err := OpenWith(base, cfg, dir, OpenOptions{QuietPolicy: true})
	if err != nil {
		cancel()
		return nil, nil, nil, nil, err
	}
	if s.Info.Policy == nil {
		cancel()
		return nil, nil, nil, nil, command.Coded(CodePolicyUnsupported, errors.New(config.Text("policy.server_unsupported", s.ServerURL)))
	}
	ctx, finish := s.OperationContext(base)
	return ctx, s, cfg, func() { finish(); cancel() }, nil
}

func withPolicySession(fn func(context.Context, *Session, *config.Config, api.ProjectPolicy) error) error {
	ctx, s, cfg, release, err := openPolicySession()
	if err != nil {
		return fail(err)
	}
	defer release()
	policy, cacheErr, err := s.FetchPolicy(ctx)
	if err != nil {
		return fail(err)
	}
	reportCacheFailure(cacheErr)
	return fn(ctx, s, cfg, policy)
}

func runPolicyShow() error {
	return withPolicySession(func(_ context.Context, _ *Session, _ *config.Config, policy api.ProjectPolicy) error {
		if command.JSON() {
			return emitResult(policy)
		}
		if policy.Revision == 0 {
			fmt.Fprintln(stdout, config.Text("policy.show_unset"))
			return nil
		}
		return printPolicy(policy)
	})
}

func printPolicy(policy api.ProjectPolicy) error {
	fmt.Fprintln(stdout, config.Text("policy.show_version", policy.Revision, policy.Epoch))
	fmt.Fprintln(stdout, config.Text("policy.show_updated", policy.UpdatedBy, policy.UpdatedAt.Format("2006-01-02 15:04:05Z07:00")))
	values, ignored, err := config.ReadPolicyValues(policy.Values)
	if err != nil {
		return fail(err)
	}
	printPolicyValues(stdout, values)
	for _, path := range ignored {
		remark(config.NoticePolicyIgnored, config.Text("policy.ignored_key", path))
	}
	return nil
}

func runPolicyInit(yes bool) error {
	return withPolicySession(func(ctx context.Context, s *Session, cfg *config.Config, policy api.ProjectPolicy) error {
		if policy.Revision > 0 {
			return fail(command.Coded("policy_already_set", errors.New(config.Text("policy.init_already_set", policy.Revision))))
		}
		written, err := initializePolicy(ctx, s, config.LocalPolicyValues(cfg), !yes)
		if err != nil {
			return fail(err)
		}
		if written == nil {
			return command.Exit(1)
		}
		return reportPolicyWrite(*written)
	})
}

func initializePolicy(ctx context.Context, s *Session, values config.PolicyValues, ask bool) (*api.ProjectPolicy, error) {
	if ask {
		fmt.Fprintln(stderr, config.Text("policy.init_preview", s.Info.Name))
		printPolicyValues(stderr, values)
		fmt.Fprint(stderr, config.Text("policy.init_confirm"))
		line, err := bufio.NewReader(policyPromptIn).ReadString('\n')
		if answer := strings.TrimSpace(line); err != nil || (answer != "y" && answer != "Y") {
			fmt.Fprintln(stderr, config.Text("policy.init_cancelled"))
			return nil, nil
		}
	}
	data, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	return putPolicy(ctx, s, api.PolicyWrite{ExpectedRevision: 0, Values: data})
}

func runPolicySet(key, value string) error {
	return withPolicySession(func(ctx context.Context, s *Session, _ *config.Config, policy api.ProjectPolicy) error {
		if policy.Revision == 0 {
			return fail(command.Coded(config.NoticePolicyUnset, errors.New(config.Text("policy.set_unset"))))
		}
		values, err := setPolicyLeaf(policy.Values, key, value)
		if err != nil {
			return fail(err)
		}
		written, err := putPolicy(ctx, s, api.PolicyWrite{ExpectedRevision: policy.Revision, Values: values})
		if err != nil {
			return fail(err)
		}
		return reportPolicyWrite(*written)
	})
}

func putPolicy(ctx context.Context, s *Session, write api.PolicyWrite) (*api.ProjectPolicy, error) {
	written, cacheErr, err := s.WritePolicy(ctx, write)
	if err != nil {
		return nil, err
	}
	reportCacheFailure(cacheErr)
	return &written, nil
}

func (s *Session) WritePolicy(ctx context.Context, write api.PolicyWrite) (written api.ProjectPolicy, cacheErr, err error) {
	write.Submitter = GitSubmitter(ctx)
	key := client.NewKey()
	cacheErr, err = RefreshPolicy(ctx, s.Home, s.ServerURL, s.Info.ID, func() (*api.ProjectPolicy, error) {
		answer, err := s.Project.PutPolicy(ctx, key, write)
		written = answer
		return &answer, err
	})
	if err != nil {
		return api.ProjectPolicy{}, nil, err
	}
	return written, cacheErr, nil
}

func reportPolicyWrite(policy api.ProjectPolicy) error {
	return jsonOrLine(policy, config.Text("policy.written", policy.Revision, policy.Epoch))
}

func reportCacheFailure(err error) {
	reportCacheFailureWith(err, nil)
}

func reportCacheFailureWith(err error, onRemark func(code, text string)) {
	if err != nil {
		emitRemark(onRemark, "project_policy_cache_failed", config.Text("policy.cache_write_failed", err.Error()))
	}
}

func printPolicyValues(w io.Writer, values config.PolicyValues) {
	for _, leaf := range values.Leaves() {
		fmt.Fprintf(w, "  %s = %s\n", leaf.Path, leaf.Value)
	}
}

func setPolicyLeaf(values json.RawMessage, key, value string) (json.RawMessage, error) {
	doc, err := decodeJSONUseNumber[map[string]any](config.WithoutRetiredPolicyKeys(values))
	if err != nil || doc == nil {
		return nil, errors.New(config.Text("policy.values_not_object"))
	}
	parts := strings.Split(key, ".")
	current := doc
	for _, part := range parts[:len(parts)-1] {
		next, ok := current[part].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[part] = next
		}
		current = next
	}
	current[parts[len(parts)-1]] = value
	return json.Marshal(doc)
}

var sessionPolicyMu sync.Mutex

func (s *Session) PolicyRevision() uint64 {
	return s.CurrentPolicy().Revision
}

func (s *Session) CurrentPolicy() api.ProjectPolicy {
	sessionPolicyMu.Lock()
	defer sessionPolicyMu.Unlock()
	if s.Info.Policy == nil {
		return api.ProjectPolicy{}
	}
	return *s.Info.Policy
}

func (s *Session) PolicyAnnounced(epoch string, revision uint64) bool {
	if revision == 0 {
		return false
	}
	return config.KnownPolicy(PolicySnapshot(s.CurrentPolicy())).Behind(epoch, revision)
}

func (s *Session) BranchMode() string {
	sessionPolicyMu.Lock()
	defer sessionPolicyMu.Unlock()
	return s.branchModeLocked()
}

func (s *Session) branchModeLocked() string {
	if s.config == nil {
		return config.DefaultGit().BranchMode
	}
	return s.config.Git.BranchMode
}

func (s *Session) requestPolicy() (uint64, string) {
	sessionPolicyMu.Lock()
	defer sessionPolicyMu.Unlock()
	var revision uint64
	if s.Info.Policy != nil {
		revision = s.Info.Policy.Revision
	}
	return revision, s.branchModeLocked()
}

func (s *Session) RefreshPolicy(ctx context.Context) error {
	policy, cacheErr, err := s.FetchPolicy(ctx)
	if err != nil {
		return err
	}
	reportCacheFailure(cacheErr)
	s.AdoptPolicy(policy)
	return nil
}

func (s *Session) AdoptPolicy(policy api.ProjectPolicy) {
	sessionPolicyMu.Lock()
	defer sessionPolicyMu.Unlock()
	snapshot := PolicySnapshot(policy)
	if current := s.Info.Policy; current != nil && !config.KnownPolicy(PolicySnapshot(*current)).Accepts(snapshot) {
		return
	}
	s.Info.Policy = &policy
	if s.config != nil {
		config.ApplyServerPolicy(s.config, snapshot)
	}
}

func (s *Session) WithCurrentPolicy(ctx context.Context, send func(revision uint64, branchMode string) error, refreshed func() error) error {
	err := send(s.requestPolicy())
	if !api.IsCode(err, api.CodePolicyRevisionStale) {
		return err
	}
	if err := s.RefreshPolicy(ctx); err != nil {
		return err
	}
	if refreshed != nil {
		if err := refreshed(); err != nil {
			return err
		}
	}
	return s.StillStale(ctx, send(s.requestPolicy()))
}

func (s *Session) StillStale(ctx context.Context, err error) error {
	if !api.IsCode(err, api.CodePolicyRevisionStale) {
		return err
	}
	answer := err.Error()
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		answer = apiErr.Message
	}
	client := strconv.FormatUint(s.PolicyRevision(), 10)
	current := "?"
	if policy, readErr := s.Project.Policy(ctx); readErr == nil {
		current = strconv.FormatUint(policy.Revision, 10)
	}
	if current == client {
		return &staleNotCarried{err: &api.Error{Code: api.CodePolicyRevisionStale, Message: config.Text("remote.policy_stale_not_carried", current, client, answer)}}
	}
	return &api.Error{Code: api.CodePolicyRevisionStale, Message: config.Text("remote.policy_still_stale", current, client, answer)}
}

type staleNotCarried struct{ err *api.Error }

func (s *staleNotCarried) Error() string { return s.err.Error() }

func (s *staleNotCarried) Unwrap() error { return s.err }
