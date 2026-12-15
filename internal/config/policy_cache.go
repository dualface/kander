package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
)

const EnvClientHome = "KANDER_CLIENT_HOME"

func ClientHome() (string, error) {
	if dir := os.Getenv(EnvClientHome); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", errors.New(EnvClientHome + " must be an absolute path")
		}
		return dir, nil
	}
	paths, err := GlobalInstallPaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(paths.ShareDir, "client"), nil
}

func ProjectIDForName(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "p-" + hex.EncodeToString(sum[:8])
}

func PolicyOrigin(serverURL string) string {
	u, err := url.Parse(strings.TrimRight(serverURL, "/"))
	if err != nil || u.Host == "" {
		return strings.TrimRight(serverURL, "/")
	}
	origin := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
	return origin + strings.TrimRight(u.EscapedPath(), "/")
}

const (
	policyCacheDir    = "policies"
	policyCacheSchema = 1
)

func PolicyCachePath(home, serverURL, projectID string) string {
	sum := sha256.Sum256([]byte(PolicyOrigin(serverURL) + "\x00" + projectID))
	return filepath.Join(home, policyCacheDir, hex.EncodeToString(sum[:])+".json")
}

type PolicySnapshot struct {
	Epoch     string          `json:"epoch,omitempty"`
	Revision  uint64          `json:"revision"`
	Values    json.RawMessage `json:"values,omitempty"`
	UpdatedAt time.Time       `json:"updated_at,omitzero"`
	UpdatedBy string          `json:"updated_by,omitempty"`
}

type policyCacheRecord struct {
	Schema    int    `json:"schema"`
	Origin    string `json:"origin"`
	ProjectID string `json:"project_id"`
	PolicySnapshot
	StoredAt time.Time `json:"stored_at"`
}

type PolicyCacheStatus int

const (
	PolicyCacheMissing PolicyCacheStatus = iota

	PolicyCacheInvalid

	PolicyCacheUnset

	PolicyCacheSet
)

type PolicyCache struct {
	Status   PolicyCacheStatus
	Snapshot PolicySnapshot

	Values  PolicyValues
	Ignored []string

	Err error
}

func kernelCacheStatus(status PolicyCacheStatus) projectpolicy.CacheStatus {
	switch status {
	case PolicyCacheMissing:
		return projectpolicy.CacheStatusMissing
	case PolicyCacheInvalid:
		return projectpolicy.CacheStatusInvalid
	case PolicyCacheUnset:
		return projectpolicy.CacheStatusUnset
	case PolicyCacheSet:
		return projectpolicy.CacheStatusSet
	default:
		return projectpolicy.CacheStatusInvalid
	}
}

func (current PolicyCache) Accepts(snapshot PolicySnapshot) bool {
	_, shouldWrite := projectpolicy.Step(
		projectpolicy.Initial(projectpolicy.Params{}),
		projectpolicy.CacheStore{
			Status:        kernelCacheStatus(current.Status),
			SameEpoch:     snapshot.Epoch == current.Snapshot.Epoch,
			NextRevGtBase: snapshot.Revision > current.Snapshot.Revision,
		},
		projectpolicy.Params{},
	)
	return shouldWrite
}

func KnownPolicy(snapshot PolicySnapshot) PolicyCache {
	status := PolicyCacheSet
	if snapshot.Revision == 0 {
		status = PolicyCacheUnset
	}
	return PolicyCache{Status: status, Snapshot: snapshot}
}

func (c PolicyCache) Behind(epoch string, revision uint64) bool {
	_, ok := projectpolicy.Step(
		projectpolicy.Initial(projectpolicy.Params{}),
		projectpolicy.CacheBehind{
			Status:          kernelCacheStatus(c.Status),
			SameEpoch:       epoch == c.Snapshot.Epoch,
			NextRevGtBase:   revision > c.Snapshot.Revision,
			NextRevPositive: revision > 0,
		},
		projectpolicy.Params{},
	)
	return ok
}

func ReadPolicyCache(home, serverURL, projectID string) PolicyCache {
	path := PolicyCachePath(home, serverURL, projectID)
	data, found, err := readPolicyCacheFile(home, path)
	if err != nil {
		return PolicyCache{Status: PolicyCacheInvalid, Err: err}
	}
	if !found {
		return PolicyCache{Status: PolicyCacheMissing}
	}
	record, err := decodePolicyCache(data, serverURL, projectID)
	if err != nil {
		return PolicyCache{Status: PolicyCacheInvalid, Err: err}
	}
	if record.Revision == 0 {
		return PolicyCache{Status: PolicyCacheUnset, Snapshot: record.PolicySnapshot}
	}
	values, ignored, err := ReadPolicyValues(record.Values)
	if err != nil {
		return PolicyCache{Status: PolicyCacheInvalid, Snapshot: record.PolicySnapshot, Err: err}
	}
	return PolicyCache{Status: PolicyCacheSet, Snapshot: record.PolicySnapshot, Values: values, Ignored: ignored}
}

func readPolicyCacheFile(home, path string) ([]byte, bool, error) {
	exists, err := fs.DirectoryExists(home, filepath.Dir(path))
	if err != nil || !exists {
		return nil, false, err
	}
	return fs.ReadRegularFileIfExists(home, path)
}

func decodePolicyCache(data []byte, serverURL, projectID string) (policyCacheRecord, error) {
	var record policyCacheRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return record, err
	}
	switch {
	case record.Schema != policyCacheSchema:
		return record, errors.New(Text("policy.cache_schema", record.Schema))
	case record.Origin != PolicyOrigin(serverURL) || record.ProjectID != projectID:
		return record, errors.New(Text("policy.cache_foreign"))
	case record.Revision > 0 && record.Epoch == "":
		return record, errors.New(Text("policy.cache_no_epoch"))
	}
	return record, nil
}

type PolicyRefresh struct {
	home, serverURL, projectID string
	file                       *fs.AppendFile
	lock                       *fs.ExclusiveLock
}

func BeginPolicyRefresh(ctx context.Context, home, serverURL, projectID string) (*PolicyRefresh, error) {
	path := PolicyCachePath(home, serverURL, projectID)
	if err := ensurePrivateDir(home, filepath.Dir(path)); err != nil {
		return nil, err
	}
	file, err := fs.OpenAppendFile(home, path+".lock")
	if err != nil {
		return nil, err
	}
	lock, err := fs.LockExclusiveContext(ctx, file.File)
	if err != nil {
		file.Close()
		return nil, err
	}
	return &PolicyRefresh{home: home, serverURL: serverURL, projectID: projectID, file: file, lock: lock}, nil
}

func (r *PolicyRefresh) Store(snapshot PolicySnapshot) (bool, error) {
	current := ReadPolicyCache(r.home, r.serverURL, r.projectID)
	if !current.Accepts(snapshot) {
		return false, nil
	}
	record := policyCacheRecord{Schema: policyCacheSchema, Origin: PolicyOrigin(r.serverURL), ProjectID: r.projectID, PolicySnapshot: snapshot, StoredAt: time.Now().UTC()}
	if record.Revision == 0 {
		record.PolicySnapshot = PolicySnapshot{}
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return false, err
	}
	if err := fs.WriteTextAtomic(r.home, PolicyCachePath(r.home, r.serverURL, r.projectID), string(data)+"\n", true); err != nil {
		return false, err
	}
	return true, nil
}

func (r *PolicyRefresh) End() {
	_ = r.lock.Unlock()
	_ = r.file.Close()
}

func StorePolicy(home, serverURL, projectID string, snapshot PolicySnapshot) (bool, error) {
	refresh, err := BeginPolicyRefresh(context.Background(), home, serverURL, projectID)
	if err != nil {
		return false, err
	}
	defer refresh.End()
	return refresh.Store(snapshot)
}

func ensurePrivateDir(home, dir string) error {
	if err := os.MkdirAll(filepath.Dir(home), 0o700); err != nil {
		return err
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(home), home, true); err != nil {
		return err
	}
	return fs.EnsurePrivateDirectory(home, dir, true)
}

const (
	PolicySourceLocal = "local"

	PolicySourceServerCache = "server_cache"

	PolicySourceServer = "server"
)

const (
	NoticePolicyUnset        = "project_policy_unset"
	NoticePolicyCacheMissing = "project_policy_cache_missing"
	NoticePolicyCacheInvalid = "project_policy_cache_invalid"
	NoticePolicyIgnored      = "project_policy_ignored"
	NoticePolicyOverride     = "project_policy_override"
)

type PolicyState struct {
	Source    string
	Epoch     string
	Revision  uint64
	Notices   []PolicyNotice
	Overrides []PolicyOverride
}

type PolicyNotice struct {
	Code    string
	Message string
}

type PolicyStatus struct {
	Epoch    string `json:"epoch,omitempty"`
	Revision uint64 `json:"revision"`
	Source   string `json:"source"`
}

func (s PolicyState) Status() PolicyStatus {
	source := s.Source
	if source == "" {
		source = PolicySourceLocal
	}
	return PolicyStatus{Epoch: s.Epoch, Revision: s.Revision, Source: source}
}

func (s PolicyState) Applied() bool {
	return s.Source == PolicySourceServerCache || s.Source == PolicySourceServer
}

func applyPolicyCache(cfg *Config, layers []policyLayer) {
	if cfg.Project.Name == "" {
		return
	}
	home, err := ClientHome()
	if err != nil {
		cfg.Policy.Notices = []PolicyNotice{{NoticePolicyCacheInvalid, Text("policy.cache_invalid", err.Error())}}
		return
	}
	serverURL, projectID := ServerURL(cfg), ProjectIDForName(cfg.Project.Name)
	if snapshot, ok := rememberedPolicy(home, serverURL, projectID); ok {

		ApplyServerPolicy(cfg, snapshot)
		if cfg.Policy.Source == PolicySourceServer {
			values, _, _ := ReadPolicyValues(snapshot.Values)
			addPolicyOverrides(cfg, values, layers)
		}
		return
	}
	cache := ReadPolicyCache(home, serverURL, projectID)
	ApplyPolicyCache(cfg, cache)
	if cache.Status == PolicyCacheSet {
		addPolicyOverrides(cfg, cache.Values, layers)
	}
}

func addPolicyOverrides(cfg *Config, values PolicyValues, layers []policyLayer) {
	cfg.Policy.Overrides = policyOverrides(values, layers)
	for _, override := range cfg.Policy.Overrides {
		cfg.Policy.Notices = append(cfg.Policy.Notices, PolicyNotice{NoticePolicyOverride, PolicyOverrideText(override)})
	}
}

var (
	rememberedMu       sync.Mutex
	rememberedPolicies = make(map[string]PolicySnapshot)
)

func ForgetServerPolicies() {
	rememberedMu.Lock()
	defer rememberedMu.Unlock()
	clear(rememberedPolicies)
}

func RememberServerPolicy(home, serverURL, projectID string, snapshot PolicySnapshot) {
	key := PolicyCachePath(home, serverURL, projectID)
	rememberedMu.Lock()
	defer rememberedMu.Unlock()
	if current, ok := rememberedPolicies[key]; ok && !KnownPolicy(current).Accepts(snapshot) {
		return
	}
	rememberedPolicies[key] = snapshot
}

func rememberedPolicy(home, serverURL, projectID string) (PolicySnapshot, bool) {
	key := PolicyCachePath(home, serverURL, projectID)
	rememberedMu.Lock()
	defer rememberedMu.Unlock()
	value, ok := rememberedPolicies[key]
	return value, ok
}

func ApplyPolicyCache(cfg *Config, cache PolicyCache) {
	switch cache.Status {
	case PolicyCacheMissing:
		cfg.Policy = localPolicy(NoticePolicyCacheMissing, Text("policy.cache_missing"))
	case PolicyCacheInvalid:
		cfg.Policy = localPolicy(NoticePolicyCacheInvalid, Text("policy.cache_invalid", cache.Err.Error()))
	case PolicyCacheUnset:
		cfg.Policy = localPolicy(NoticePolicyUnset, Text("policy.unset"))
	case PolicyCacheSet:
		applyPolicyValues(cfg, PolicySourceServerCache, cache.Snapshot, cache.Values, cache.Ignored)
	}
}

func ApplyServerPolicy(cfg *Config, snapshot PolicySnapshot) {
	if snapshot.Revision == 0 {
		LocalPolicyValues(cfg).ApplyTo(cfg)
		cfg.Policy = localPolicy(NoticePolicyUnset, Text("policy.unset"))
		return
	}
	values, ignored, err := ReadPolicyValues(snapshot.Values)
	if err != nil {
		LocalPolicyValues(cfg).ApplyTo(cfg)
		cfg.Policy = localPolicy(NoticePolicyCacheInvalid, Text("policy.server_invalid", err.Error()))
		return
	}
	applyPolicyValues(cfg, PolicySourceServer, snapshot, values, ignored)
}

func LocalPolicyValues(cfg *Config) PolicyValues {
	if cfg.policyLocal != nil {
		return *cfg.policyLocal
	}
	return PolicyValuesOf(cfg)
}

func localPolicy(code, message string) PolicyState {
	return PolicyState{Source: PolicySourceLocal, Notices: []PolicyNotice{{Code: code, Message: message}}}
}

func applyPolicyValues(cfg *Config, source string, snapshot PolicySnapshot, values PolicyValues, ignored []string) {
	if cfg.policyLocal == nil {
		local := PolicyValuesOf(cfg)
		cfg.policyLocal = &local
	}
	values.ApplyTo(cfg)
	cfg.layered = true
	state := PolicyState{Source: source, Epoch: snapshot.Epoch, Revision: snapshot.Revision}
	for _, path := range ignored {
		state.Notices = append(state.Notices, PolicyNotice{NoticePolicyIgnored, Text("policy.ignored_key", path)})
	}
	cfg.Policy = state
}

func PolicyOverrideText(o PolicyOverride) string {
	return Text("policy.override", o.Path, o.Source, o.Local, o.Policy)
}

type PolicyCacheFile struct {
	Path, Origin, ProjectID, DecodeError string
}

func ListPolicyCacheFiles(home string) ([]PolicyCacheFile, error) {
	dir := filepath.Join(home, policyCacheDir)
	entries, err := fs.ListDirectory(home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []PolicyCacheFile
	for _, e := range entries {
		if e.Kind != fs.KindFile || !strings.HasSuffix(e.Name, ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name)
		data, found, err := fs.ReadRegularFileIfExists(home, path)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		var r policyCacheRecord
		decodeErr := json.Unmarshal(data, &r)
		item := PolicyCacheFile{Path: path, Origin: r.Origin, ProjectID: r.ProjectID}
		if decodeErr == nil {
			_, decodeErr = decodePolicyCache(data, r.Origin, r.ProjectID)
		}
		if decodeErr != nil {
			item.DecodeError = decodeErr.Error()
		}
		out = append(out, item)
	}
	return out, nil
}

func RemovePolicyCache(ctx context.Context, home, serverURL, projectID string) error {
	refresh, err := BeginPolicyRefresh(ctx, home, serverURL, projectID)
	if err != nil {
		return err
	}
	defer refresh.End()
	path := PolicyCachePath(home, serverURL, projectID)
	data, found, err := fs.ReadRegularFileIfExists(home, path)
	if err != nil || !found {
		return err
	}
	if _, err := decodePolicyCache(data, serverURL, projectID); err != nil {
		return err
	}
	_, err = fs.RemoveRegularFileIfExists(home, path)
	return err
}
