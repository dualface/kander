package remote

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/version"
)

const HostRecordName = "host.json"

const hostRecordSchema = 1

type HostRecord struct {
	Schema int `json:"schema"`

	Version string `json:"version,omitempty"`

	InstalledVersion      string                  `json:"installed_version,omitempty"`
	UpgradedFrom          string                  `json:"upgraded_from,omitempty"`
	V1MigrationPending    bool                    `json:"v1_migration_pending,omitzero"`
	V1MigrationBackupPath string                  `json:"v1_migration_backup_path,omitempty"`
	V1MigrationSummary    *config.V1ConfigSummary `json:"v1_migration_summary,omitempty"`
	V1MigrationGuidedAt   string                  `json:"v1_migration_guided_at,omitempty"`
	WhatsNewDismissed     string                  `json:"whats_new_dismissed,omitempty"`
	Projects              []ProjectRegistration   `json:"projects"`
	V1Imports             []V1ImportRecord        `json:"v1_imports,omitempty"`
	Scan                  *HostScan               `json:"scan,omitempty"`
	Renames               []ProjectRename         `json:"renames,omitempty"`

	extra map[string]json.RawMessage
}

const (
	V1ImportStatusImported  = "imported"
	V1ImportStatusDismissed = "dismissed"
)

type V1ImportRecord struct {
	BoardPath  string    `json:"board_path"`
	Status     string    `json:"status"`
	ServerURL  string    `json:"server_url,omitempty"`
	ProjectID  string    `json:"project_id,omitempty"`
	Project    string    `json:"project,omitempty"`
	RecordedAt time.Time `json:"recorded_at,omitzero"`
}

type ProjectRegistration struct {
	ServerURL    string    `json:"server_url"`
	ProjectID    string    `json:"project_id,omitempty"`
	Project      string    `json:"project"`
	Root         string    `json:"root"`
	RegisteredAt time.Time `json:"registered_at"`
}

func (p ProjectRegistration) EffectiveProjectID() string {
	return effectiveProjectID(p.ProjectID, p.Project)
}

type ProjectRename struct {
	ServerURL string `json:"server_url"`
	ProjectID string `json:"project_id"`
	OldName   string `json:"old_name"`
	NewName   string `json:"new_name"`
}

type HostScan struct {
	ScannedAt time.Time `json:"scanned_at"`
	Path      string    `json:"path"`

	Env      map[string]string `json:"env,omitempty"`
	Projects []ProjectScan     `json:"projects"`
}

type ProjectScan struct {
	ServerURL string      `json:"server_url"`
	ProjectID string      `json:"project_id,omitempty"`
	Project   string      `json:"project"`
	Agents    []AgentScan `json:"agents"`
	Launchers []string    `json:"launchers"`
}

func (p ProjectScan) EffectiveProjectID() string {
	return effectiveProjectID(p.ProjectID, p.Project)
}

func effectiveProjectID(id, name string) string {
	if id != "" || name == "" {
		return id
	}
	return api.ProjectID(name)
}

type AgentScan struct {
	Name string            `json:"name"`
	Path string            `json:"path"`
	Env  map[string]string `json:"env,omitempty"`
}

func (r HostRecord) Registration(serverURL, projectID string) (ProjectRegistration, bool) {
	if i := slices.IndexFunc(r.Projects, func(p ProjectRegistration) bool {
		return p.ServerURL == serverURL && p.EffectiveProjectID() == projectID
	}); i >= 0 {
		return r.Projects[i], true
	}
	return ProjectRegistration{}, false
}

func (r HostRecord) ScanOf(serverURL, projectID string) (ProjectScan, bool) {
	if r.Scan != nil {
		if i := slices.IndexFunc(r.Scan.Projects, func(p ProjectScan) bool {
			return p.ServerURL == serverURL && p.EffectiveProjectID() == projectID
		}); i >= 0 {
			return r.Scan.Projects[i], true
		}
	}
	return ProjectScan{}, false
}

func (r HostRecord) V1ImportOf(boardPath string) (V1ImportRecord, bool) {
	if boardPath == "" {
		return V1ImportRecord{}, false
	}
	if i := slices.IndexFunc(r.V1Imports, func(p V1ImportRecord) bool {
		return sameHostPath(p.BoardPath, boardPath)
	}); i >= 0 {
		return r.V1Imports[i], true
	}
	return V1ImportRecord{}, false
}

func sameHostPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (r HostRecord) ServerURLs() []string {
	var urls []string
	for _, p := range r.Projects {
		urls = append(urls, p.ServerURL)
	}
	slices.Sort(urls)
	return slices.Compact(urls)
}

func (r HostRecord) MarshalJSON() ([]byte, error) {
	type plain HostRecord
	data, err := json.Marshal(plain(r))
	if err != nil || len(r.extra) == 0 {
		return data, err
	}
	var known map[string]json.RawMessage
	if err := json.Unmarshal(data, &known); err != nil {
		return nil, err
	}
	for key, value := range r.extra {
		if _, ok := known[key]; !ok {
			known[key] = value
		}
	}
	return json.Marshal(known)
}

func (r *HostRecord) UnmarshalJSON(data []byte) error {
	type plain HostRecord
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	for _, key := range []string{"schema", "version", "installed_version", "upgraded_from", "v1_migration_pending", "v1_migration_backup_path", "v1_migration_summary", "v1_migration_guided_at", "whats_new_dismissed", "projects", "v1_imports", "scan", "renames"} {
		delete(all, key)
	}
	*r = HostRecord(p)
	if len(all) > 0 {
		r.extra = all
	}
	return nil
}

var ErrHostRecordSchema = errors.New("host.json has a schema this version does not know")

func ReadHostRecord(home string) (HostRecord, error) {
	r, exists, err := readJSONIfExists[HostRecord](home, filepath.Join(home, HostRecordName))
	if err != nil {
		if isJSONDecodeError(err) {
			return HostRecord{}, errors.New("host.json is damaged: " + err.Error())
		}
		return HostRecord{Schema: hostRecordSchema}, err
	}
	if !exists {
		return HostRecord{Schema: hostRecordSchema}, nil
	}
	if r.Schema != hostRecordSchema {
		return HostRecord{}, ErrHostRecordSchema
	}
	r.fillProjectIDs()
	return r, nil
}

func (r *HostRecord) fillProjectIDs() {
	for i, p := range r.Projects {
		r.Projects[i].ProjectID = p.EffectiveProjectID()
	}
	if r.Scan == nil {
		return
	}
	for i, p := range r.Scan.Projects {
		r.Scan.Projects[i].ProjectID = p.EffectiveProjectID()
	}
}

func UpdateHostRecord(home string, change func(*HostRecord) error) error {
	if err := ensureHome(home); err != nil {
		return err
	}
	return withExclusiveLock(home, filepath.Join(home, HostRecordName+".lock"), func() error {
		record, err := ReadHostRecord(home)
		if err != nil {
			return err
		}
		if err := change(&record); err != nil {
			return err
		}
		record.Schema = hostRecordSchema
		record.fillProjectIDs()
		return writeJSONIndent(home, filepath.Join(home, HostRecordName), record)
	})
}

func RegisterProject(home, serverURL, projectID, project, root string, now time.Time) (previous string, err error) {
	err = UpdateHostRecord(home, func(r *HostRecord) error {
		previous = ""
		entry := ProjectRegistration{ServerURL: serverURL, ProjectID: projectID, Project: project, Root: root, RegisteredAt: now.UTC()}
		for i, p := range r.Projects {
			if p.ServerURL == serverURL && p.EffectiveProjectID() == projectID {
				if p.Root != root {
					previous = p.Root
				}
				r.Projects[i] = entry
				return nil
			}
		}
		r.Projects = append(r.Projects, entry)
		slices.SortFunc(r.Projects, func(a, b ProjectRegistration) int {
			return strings.Compare(a.ServerURL+"\x00"+a.Project, b.ServerURL+"\x00"+b.Project)
		})
		return nil
	})
	return previous, err
}

func RegisterProjectIfMissing(home, serverURL, projectID, project, root string, now time.Time) (registered string, added bool, err error) {
	err = UpdateHostRecord(home, func(r *HostRecord) error {
		if existing, ok := r.Registration(serverURL, projectID); ok {
			registered = existing.Root
			return errUnchanged
		}
		registered, added = root, true
		r.Projects = append(r.Projects, ProjectRegistration{ServerURL: serverURL, ProjectID: projectID, Project: project, Root: root, RegisteredAt: now.UTC()})
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return registered, added, err
}

var errUnchanged = errors.New("unchanged")

func recordRename(home string, rename ProjectRename) error {
	return UpdateHostRecord(home, func(r *HostRecord) error {
		r.Renames = slices.DeleteFunc(r.Renames, func(known ProjectRename) bool {
			return sameServer(known.ServerURL, rename.ServerURL) && known.ProjectID == rename.ProjectID
		})
		r.Renames = append(r.Renames, rename)
		return nil
	})
}

func UpdateProjectName(home, serverURL, projectID, project string) (updated bool, err error) {
	err = UpdateHostRecord(home, func(r *HostRecord) error {
		if updated = r.renameProject(serverURL, projectID, project, time.Now()); !updated {
			return errUnchanged
		}
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return updated, err
}

func (r *HostRecord) renameProject(serverURL, projectID, project string, now time.Time) (updated bool) {
	stamped := now.UTC()
	if !stamped.IsZero() {
		for _, other := range r.Projects {
			if sameServer(other.ServerURL, serverURL) && other.Project == project && other.EffectiveProjectID() != projectID && !stamped.After(other.RegisteredAt) {
				stamped = other.RegisteredAt.Add(time.Nanosecond)
			}
		}
	}
	for i, p := range r.Projects {
		if sameServer(p.ServerURL, serverURL) && p.EffectiveProjectID() == projectID && p.Project != project {
			r.Projects[i].ProjectID, r.Projects[i].Project = projectID, project
			if !stamped.IsZero() {
				r.Projects[i].RegisteredAt = stamped
			}
			updated = true
		}
	}
	for i, p := range r.V1Imports {
		if p.Status == V1ImportStatusImported && p.ServerURL != "" && sameServer(p.ServerURL, serverURL) && p.ProjectID != "" && p.ProjectID == projectID && p.Project != project {
			r.V1Imports[i].Project = project
			updated = true
		}
	}
	if r.Scan == nil {
		return updated
	}
	for i, p := range r.Scan.Projects {
		if sameServer(p.ServerURL, serverURL) && p.EffectiveProjectID() == projectID && p.Project != project {
			r.Scan.Projects[i].ProjectID, r.Scan.Projects[i].Project = projectID, project
			updated = true
		}
	}
	return updated
}

func StoreHostScan(home string, scan HostScan) error {
	return UpdateHostRecord(home, func(r *HostRecord) error {
		scan.Projects = slices.DeleteFunc(slices.Clone(scan.Projects), func(p ProjectScan) bool {
			_, registered := r.Registration(p.ServerURL, p.EffectiveProjectID())
			return !registered
		})
		r.Scan = &scan
		return nil
	})
}

func RecordV1Import(home string, entry V1ImportRecord) error {
	if strings.TrimSpace(entry.BoardPath) == "" {
		return errors.New("board_path is required")
	}
	entry.BoardPath = filepath.Clean(entry.BoardPath)
	if entry.RecordedAt.IsZero() {
		entry.RecordedAt = time.Now().UTC()
	} else {
		entry.RecordedAt = entry.RecordedAt.UTC()
	}
	return UpdateHostRecord(home, func(r *HostRecord) error {
		if i := slices.IndexFunc(r.V1Imports, func(existing V1ImportRecord) bool {
			return sameHostPath(existing.BoardPath, entry.BoardPath)
		}); i >= 0 {
			r.V1Imports[i] = entry
		} else {
			r.V1Imports = append(r.V1Imports, entry)
		}
		slices.SortFunc(r.V1Imports, func(a, b V1ImportRecord) int {
			return cmp.Compare(a.BoardPath, b.BoardPath)
		})
		return nil
	})
}

func (r *HostRecord) SetVersion(running string) {
	old := strings.TrimSpace(r.Version)
	if strings.TrimSpace(r.UpgradedFrom) == "" &&
		version.Valid(old) &&
		!version.IsDev(old) &&
		version.Compare(old, "2.0.0") < 0 &&
		version.Compare(old, running) < 0 {
		r.UpgradedFrom = old
	}
	r.Version = running
}

func (r HostRecord) IsPre2UpgradeUser() bool {
	if strings.TrimSpace(r.UpgradedFrom) != "" || strings.TrimSpace(r.V1MigrationGuidedAt) != "" {
		return true
	}
	return slices.ContainsFunc(r.V1Imports, func(p V1ImportRecord) bool {
		return p.Status == V1ImportStatusImported
	})
}

func RecordWhatsNewDismissed(home, version string) error {
	return UpdateHostRecord(home, func(r *HostRecord) error {
		r.WhatsNewDismissed = version
		return nil
	})
}

func RecordHostVersion(home, running string) error {
	return UpdateHostRecord(home, func(r *HostRecord) error {
		r.SetVersion(running)
		return nil
	})
}

const versionRefreshLockName = "version-refresh.lock"

func TryVersionRefreshLock(home string) (release func(), taken bool, err error) {
	if err := ensureHome(home); err != nil {
		return nil, false, err
	}
	file, err := fs.OpenLockFile(home, filepath.Join(home, versionRefreshLockName))
	if err != nil {
		return nil, false, err
	}
	lock, taken, err := fs.TryLockExclusive(file)
	if err != nil || !taken {
		_ = file.Close()
		return nil, false, err
	}
	return func() {
		_ = lock.Unlock()
		_ = file.Close()
	}, true, nil
}

func HostName(home string) (string, error) {
	cfg, err := config.LoadScope(true)
	if err != nil {
		return "", err
	}
	if cfg.Host.Name != "" {
		return cfg.Host.Name, nil
	}
	id, err := ClientID(home)
	if err != nil {
		return "", err
	}
	if name := ClientHost(id); config.ValidHostName(name) {
		return name, nil
	}
	if config.ValidHostName(id) {
		return id, nil
	}
	return "", errors.New(config.Text("host.name_unusable", id))
}

func gitCheckout(dir string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := gitProcess(ctx, "-C", dir, "rev-parse", "--is-inside-work-tree").Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func RegistrationRoot(dir string) (root string, ok bool) {
	if !gitCheckout(dir) {
		return "", false
	}
	return ProjectDir(dir), true
}

func ForgetHostServer(home, serverURL string) error {
	match := func(raw string) bool { return config.PolicyOrigin(raw) == config.PolicyOrigin(serverURL) }
	err := UpdateHostRecord(home, func(r *HostRecord) error {
		before := len(r.Projects)
		r.Projects = slices.DeleteFunc(r.Projects, func(p ProjectRegistration) bool { return match(p.ServerURL) })
		changed := len(r.Projects) != before
		before = len(r.Renames)
		r.Renames = slices.DeleteFunc(r.Renames, func(p ProjectRename) bool { return match(p.ServerURL) })
		changed = changed || len(r.Renames) != before
		before = len(r.V1Imports)
		r.V1Imports = slices.DeleteFunc(r.V1Imports, func(p V1ImportRecord) bool {
			return p.Status == V1ImportStatusImported && p.ServerURL != "" && match(p.ServerURL)
		})
		changed = changed || len(r.V1Imports) != before
		if r.Scan != nil {
			scanBefore := len(r.Scan.Projects)
			r.Scan.Projects = slices.DeleteFunc(r.Scan.Projects, func(p ProjectScan) bool { return match(p.ServerURL) })
			changed = changed || len(r.Scan.Projects) != scanBefore
		}
		if !changed {
			return errUnchanged
		}
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

const hostCommandTimeout = 30 * time.Second

const CodeStartOrderUnsupported = "start_order_unsupported"

func HostRouteError(err error) error {
	var e *api.Error
	if errors.As(err, &e) && e.Status == http.StatusNotFound && e.Code == api.CodeInternal {
		return command.Coded(CodeStartOrderUnsupported, errors.New(config.Text("host.server_unsupported")))
	}
	return err
}

func NewHostCommand() *cobra.Command {
	list := &cobra.Command{
		Use:  "list",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error { return runHostList() },
	}
	return command.Group("host", list, newHostForgetCommand(), newHostRetirementCommand())
}

func NewOrderCommand() *cobra.Command {
	show := &cobra.Command{
		Use:  "show <order-id>",
		Args: orderArgs,
		RunE: func(_ *cobra.Command, args []string) error { return runOrder(args[0], false) },
	}
	cancel := &cobra.Command{
		Use:  "cancel <order-id>",
		Args: orderArgs,
		RunE: func(_ *cobra.Command, args []string) error { return runOrder(args[0], true) },
	}
	return command.Group("order", command.RequireProject(show), command.RequireProject(cancel))
}

func orderArgs(c *cobra.Command, args []string) error {
	if err := command.Args(1, 1)(c, args); err != nil {
		return err
	}
	if !api.ValidIdentity(args[0]) {
		return command.Usage("host.invalid_order_id", command.Escape(args[0]))
	}
	return nil
}

func runHostList() error {
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	home, err := Home()
	if err != nil {
		return fail(err)
	}
	id, err := ClientID(home)
	if err != nil {
		return fail(err)
	}
	c, err := client.New(config.ServerURL(cfg), id)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostCommandTimeout)
	defer cancel()
	list, err := c.Hosts(ctx)
	if err != nil {
		return fail(unreachableWithSources(HostRouteError(err), cfg, ""))
	}
	if command.JSON() {
		return command.Exit(command.Result(list))
	}
	if len(list.Hosts) == 0 {
		fmt.Fprintln(stdout, config.Text("host.list_empty"))
		return nil
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, config.Text("host.list_header"))
	for _, h := range list.Hosts {
		state := config.Text("host.offline")
		if h.Online {
			state = config.Text("host.online")
		}
		accepting := config.Text("host.accepting_no")
		if h.Accepting {
			accepting = config.Text("host.accepting_yes")
		}
		conflict := ""
		if h.Conflict != "" {
			conflict = " " + config.Text("host.list_conflict", h.Conflict)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s%s\n", h.Name, state, h.LastHeartbeat.Local().Format("2006-01-02 15:04:05"), h.Version, accepting, conflict)
		for _, p := range h.Projects {
			fmt.Fprintf(w, "  %s\t%s\t%s\n", p.Project, hostNames(p.Agents), hostNames(p.Launchers))
		}
	}
	return w.Flush()
}

func hostNames(names []string) string {
	if len(names) == 0 {
		return "-"
	}
	return strings.Join(names, ",")
}

func runOrder(id string, cancelOrder bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), hostCommandTimeout)
	defer cancel()
	session, _, err := open(ctx)
	if err != nil {
		return fail(err)
	}
	var order api.StartOrder
	if cancelOrder {
		order, err = session.Project.CancelStartOrder(ctx, client.NewKey(), id)
	} else {
		order, err = session.Project.StartOrder(ctx, id)
	}
	if err != nil {
		return fail(HostRouteError(err))
	}
	if command.JSON() {
		return emitResult(order)
	}
	printStartOrder(stdout, order)
	return nil
}

func printStartOrder(w io.Writer, o api.StartOrder) {
	fmt.Fprintln(w, config.Text("host.order_line", o.ID, o.State, o.TaskID, o.TargetHost))
	if o.Agent != "" || o.Launcher != "" {
		fmt.Fprintln(w, config.Text("host.order_choice", cmp.Or(o.Agent, "-"), cmp.Or(o.Launcher, "-")))
	}
	if o.Generation != 0 {
		fmt.Fprintln(w, config.Text("host.order_generation", o.Generation, o.Window))
	}
	if o.Reason != nil {
		fmt.Fprintln(w, config.Text("host.order_reason", o.Reason.Code, o.Reason.Message))
	}
	fmt.Fprintln(w, config.Text("host.order_times", o.CreatedAt.Local().Format("2006-01-02 15:04:05"), o.UpdatedAt.Local().Format("2006-01-02 15:04:05")))
}
