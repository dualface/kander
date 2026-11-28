package install

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// seedLegacyLeaderSkill writes a receipt-verified kander-leader skill directory matching what
// earlier releases installed, so cleanup and uninstall tests can exercise removal and safety checks.
func seedLegacyLeaderSkill(t *testing.T, dir string, paths config.InstallPaths) {
	t.Helper()
	files := map[string]string{
		"SKILL.md":                  "# kander-leader\n",
		"references/handover.md":    "# handover\n",
		"references/deployment.md":  "# deployment\n",
		"references/server-mode.md": "# server-mode\n",
	}
	digests := make(map[string]string, len(files))
	for name, content := range files {
		writeIntegrateFile(t, filepath.Join(dir, filepath.FromSlash(name)), content)
		digests[name] = fileHash([]byte(content))
	}
	dest := dir
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dest = resolved
	}
	receipt := skillReceipt{
		Target: dest,
		Scope:  paths.RulesDir,
		Files:  digests,
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	writeIntegrateFile(t, filepath.Join(dir, leaderReceipt), string(data))
}

func TestPerformExtractsLeaderDocsAndCleansLegacySkills(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(home, ".agents", "skills", leaderName)
	claude := filepath.Join(home, ".claude", "skills", leaderName)
	seedLegacyLeaderSkill(t, shared, paths)
	seedLegacyLeaderSkill(t, claude, paths)

	result, err := Perform(Request{Language: "en", Source: stubBinary(t)})
	if err != nil {
		t.Fatal(err)
	}
	if result.LegacyCleanup.Err != nil {
		t.Fatalf("legacy cleanup err: %v", result.LegacyCleanup.Err)
	}
	// Leader docs live inside ~/.agents/kander/leader/.
	for _, rel := range []string{
		"leader/leader.md",
		"leader/references/handover.md",
		"leader/references/deployment.md",
		"leader/references/server-mode.md",
	} {
		if _, err := os.Stat(filepath.Join(result.Paths.RulesDir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("missing extracted leader doc %s: %v", rel, err)
		}
	}
	// Managed legacy kander-leader directories and files were deleted, while parent skills/ dirs stay.
	for _, gone := range []string{shared, claude} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("legacy skill dir kept: %s (%v)", gone, err)
		}
		if info, err := os.Stat(filepath.Dir(gone)); err != nil || !info.IsDir() {
			t.Fatalf("parent skills/ dir must stay: %s (%v)", filepath.Dir(gone), err)
		}
	}
}

func TestCleanLegacyKeepsModifiedAndUnmanagedLeaderSkills(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(home, ".agents", "skills", leaderName)
	claude := filepath.Join(home, ".claude", "skills", leaderName)
	seedLegacyLeaderSkill(t, shared, paths)
	writeIntegrateFile(t, filepath.Join(shared, "SKILL.md"), "my custom leader\n")
	writeIntegrateFile(t, filepath.Join(claude, "SKILL.md"), "user owned without receipt\n")

	res := CleanLegacy(paths, true)
	if res.Err != nil || len(res.Removed) != 0 {
		t.Fatalf("cleanup=%+v", res)
	}
	if got := readBytes(t, filepath.Join(shared, "SKILL.md")); got != "my custom leader\n" {
		t.Fatalf("modified skill altered: %q", got)
	}
	if got := readBytes(t, filepath.Join(shared, "references", "handover.md")); got == "" {
		t.Fatal("modified skill references removed")
	}
	if !slices.ContainsFunc(res.Kept, func(k UninstallItem) bool {
		return k.Path == shared && k.Reason == config.Text("install.leader_skill_modified")
	}) {
		t.Fatalf("modified skill not reported as kept: %+v", res.Kept)
	}
	if got := readBytes(t, filepath.Join(claude, "SKILL.md")); got != "user owned without receipt\n" {
		t.Fatalf("unmanaged skill altered: %q", got)
	}
}

func TestLeaderSkillPreservesManualDirectoryAndClaudeLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory symlinks require privileges")
	}
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(home, ".agents", "skills", leaderName)
	entry := filepath.Join(shared, "SKILL.md")
	writeIntegrateFile(t, entry, "my own")
	link := filepath.Join(home, ".claude", "skills", leaderName)
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", ".agents", "skills", leaderName), link); err != nil {
		t.Fatal(err)
	}
	if res := CleanLegacy(paths, true); res.Err != nil {
		t.Fatalf("cleanup=%+v", res)
	}
	if err := ApplyUninstall(context.Background(), PlanUninstall(context.Background(), paths), io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Readlink(link); err != nil || readBytes(t, entry) != "my own" {
		t.Fatalf("unmanaged skill or link changed: %v", err)
	}
}

func TestLeaderUninstallRechecksPreview(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".agents", "skills", leaderName)
	seedLegacyLeaderSkill(t, dir, paths)
	plan := PlanUninstall(context.Background(), paths)
	writeIntegrateFile(t, filepath.Join(dir, "SKILL.md"), "changed at confirmation")
	if err := ApplyUninstall(context.Background(), plan, io.Discard); err == nil {
		t.Fatal("expected stale preview error")
	}
	if readBytes(t, filepath.Join(dir, "references", "deployment.md")) == "" {
		t.Fatal("removed reference before checking for edits")
	}
}

func TestLeaderCleanupKeepsExtraFiles(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".agents", "skills", leaderName)
	seedLegacyLeaderSkill(t, dir, paths)
	extra := filepath.Join(dir, "references", "personal.md")
	writeIntegrateFile(t, extra, "personal notes")
	if res := CleanLegacy(paths, true); res.Err != nil {
		t.Fatalf("cleanup=%+v", res)
	}
	if got := readBytes(t, extra); got != "personal notes" {
		t.Fatalf("cleanup changed extra file: %q", got)
	}
	for _, name := range append([]string{leaderReceipt}, leaderFiles...) {
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Fatalf("managed file %s remains: %v", name, err)
		}
	}
}

func TestLeaderCleanupSharedAgentConfigRoot(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, ".agents")
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	dir := filepath.Join(root, "skills", leaderName)
	seedLegacyLeaderSkill(t, dir, paths)
	if res := CleanLegacy(paths, true); res.Err != nil {
		t.Fatalf("cleanup=%+v", res)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("shared skill remains: %v", err)
	}
	if info, err := os.Stat(filepath.Join(root, "skills")); err != nil || !info.IsDir() {
		t.Fatalf("parent skills/ dir removed: %v", err)
	}
}

func TestLeaderCleanupPreservesCopiedReceipt(t *testing.T) {
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(home, ".agents", "skills", leaderName)
	dst := filepath.Join(home, ".claude", "skills", leaderName)
	seedLegacyLeaderSkill(t, src, paths)
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	if res := CleanLegacy(paths, true); res.Err != nil {
		t.Fatalf("cleanup=%+v", res)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("original managed skill remains: %v", err)
	}
	if readBytes(t, filepath.Join(dst, "SKILL.md")) == "" || readBytes(t, filepath.Join(dst, leaderReceipt)) == "" {
		t.Fatal("user's copied skill or receipt removed")
	}
}

func TestLeaderCleanupSkipsLinkedParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory symlinks require privileges")
	}
	home := setupInstallHome(t)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	dotfiles := t.TempDir()
	seedLegacyLeaderSkill(t, filepath.Join(dotfiles, leaderName), paths)
	root := filepath.Join(home, ".claude")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dotfiles, filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	if res := CleanLegacy(paths, true); res.Err != nil {
		t.Fatalf("cleanup=%+v", res)
	}
	if got := readBytes(t, filepath.Join(dotfiles, leaderName, "SKILL.md")); got != "# kander-leader\n" {
		t.Fatalf("deleted through linked parent: %q", got)
	}
}
