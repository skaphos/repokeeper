// SPDX-License-Identifier: MIT
package repokeeper

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/skaphos/repokeeper/v2/internal/config"
)

// runInitIn runs "repokeeper init" against a .repokeeper.yaml in a fresh
// workspace containing one committed git repository per name in repos. It
// returns the workspace root, the config path and the init error.
func runInitIn(t *testing.T, ignoredPaths string, force bool, repos ...string) (string, string, error) {
	t.Helper()
	commandTestStateMu.Lock()
	defer commandTestStateMu.Unlock()

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, config.LocalConfigFilename)
	makeGitRepos(t, tmp, repos...)
	return tmp, cfgPath, runInitWithConfig(t, tmp, cfgPath, ignoredPaths, force)
}

// makeGitRepos creates one committed git repository per name under dir.
func makeGitRepos(t *testing.T, dir string, repos ...string) {
	t.Helper()
	for _, name := range repos {
		repoPath := filepath.Join(dir, name)
		mustRunGit(t, dir, "init", repoPath)
		mustRunGit(t, repoPath, "commit", "--allow-empty", "-m", "init")
	}
}

// runInitWithConfig runs init from workDir with --config set to cfgArg (which
// may be relative to workDir) and restores the shared command flag state
// afterwards. Callers hold commandTestStateMu.
func runInitWithConfig(t *testing.T, workDir, cfgArg, ignoredPaths string, force bool) error {
	t.Helper()
	prevConfig, _ := rootCmd.PersistentFlags().GetString("config")
	_ = rootCmd.PersistentFlags().Set("config", cfgArg)
	defer func() { _ = rootCmd.PersistentFlags().Set("config", prevConfig) }()
	origWD, _ := os.Getwd()
	if err := os.Chdir(workDir); err != nil {
		t.Fatalf("chdir %q: %v", workDir, err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	_ = initCmd.Flags().Set("ignored-paths", ignoredPaths)
	_ = initCmd.Flags().Set("force", "false")
	if force {
		_ = initCmd.Flags().Set("force", "true")
	}
	defer func() {
		_ = initCmd.Flags().Set("ignored-paths", "")
		_ = initCmd.Flags().Set("force", "false")
	}()

	initCmd.SetOut(&bytes.Buffer{})
	defer initCmd.SetOut(os.Stdout)
	initCmd.SetContext(context.Background())
	return initCmd.RunE(initCmd, nil)
}

func TestInitIgnoredPathsSkipsRepositoriesAndPersists(t *testing.T) {
	root, cfgPath, err := runInitIn(t, " skip , ,skip,"+strings.Join([]string{"nested", "..", "skip"}, string(filepath.Separator)), false, "keep", "skip")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load generated config: %v", err)
	}
	wantIgnored := []string{filepath.Join(root, "skip")}
	if !slices.Equal(cfg.IgnoredPaths, wantIgnored) {
		t.Fatalf("ignored paths = %#v, want %#v", cfg.IgnoredPaths, wantIgnored)
	}
	if len(cfg.Registry.Entries) != 1 || filepath.Clean(cfg.Registry.Entries[0].Path) != filepath.Join(root, "keep") {
		t.Fatalf("expected only the kept repository in the registry, got %#v", cfg.Registry.Entries)
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# ignored_paths: repositories") {
		t.Fatalf("expected ignored_paths guide comment:\n%s", data)
	}
}

func TestInitWithoutIgnoredPathsWritesCommentedExample(t *testing.T) {
	root, cfgPath, err := runInitIn(t, "", false, "repo")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "#     - "+filepath.Join(root, "archived-repo")) {
		t.Fatalf("expected commented ignored_paths example:\n%s", text)
	}
	if strings.Contains(text, "\nignored_paths:") {
		t.Fatalf("expected no active ignored_paths key without the flag:\n%s", text)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load generated config: %v", err)
	}
	if len(cfg.IgnoredPaths) != 0 || len(cfg.Registry.Entries) != 1 {
		t.Fatalf("unexpected config after plain init: ignored=%#v entries=%#v", cfg.IgnoredPaths, cfg.Registry.Entries)
	}
}

func TestInitRejectsGlobIgnoredPathsWithoutTouchingExistingConfig(t *testing.T) {
	_, cfgPath, err := runInitIn(t, "", false)
	if err != nil {
		t.Fatalf("initial init failed: %v", err)
	}
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	commandTestStateMu.Lock()
	err = runInitWithConfig(t, filepath.Dir(cfgPath), cfgPath, "**/vendor/**", true)
	commandTestStateMu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "--ignored-paths") {
		t.Fatalf("expected --ignored-paths validation error, got %v", err)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("existing config should survive a rejected forced init: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("rejected forced init modified the existing config")
	}
}

// assertOnlyRegistered checks that the registry holds exactly the repository
// named keep and that every ignored path is byte-for-byte a sibling of the
// path discovery reported for it, i.e. written in discovery's own form.
func assertOnlyRegistered(t *testing.T, cfg *config.Config, keep string, ignoredNames ...string) {
	t.Helper()
	if len(cfg.Registry.Entries) != 1 || filepath.Base(cfg.Registry.Entries[0].Path) != keep {
		t.Fatalf("expected only %q in the registry, got %#v", keep, cfg.Registry.Entries)
	}
	discoveredParent := filepath.Dir(cfg.Registry.Entries[0].Path)
	var want []string
	for _, name := range ignoredNames {
		want = append(want, filepath.Join(discoveredParent, name))
	}
	if !slices.Equal(cfg.IgnoredPaths, want) {
		t.Fatalf("ignored paths = %#v, want %#v (discovery form)", cfg.IgnoredPaths, want)
	}
}

// With --config under a symlinked workspace root, discovery walks the link's
// target, so the ignored entry must be written under the target too.
func TestInitIgnoredPathsUnderSymlinkedRoot(t *testing.T) {
	commandTestStateMu.Lock()
	defer commandTestStateMu.Unlock()

	base := t.TempDir()
	realRoot := filepath.Join(base, "real")
	if err := os.Mkdir(realRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	makeGitRepos(t, realRoot, "keep", "skip")

	cfgPath := filepath.Join(link, config.LocalConfigFilename)
	if err := runInitWithConfig(t, base, cfgPath, "skip", false); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load generated config: %v", err)
	}
	assertOnlyRegistered(t, cfg, "keep", "skip")
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IgnoredPaths[0] != filepath.Join(resolved, "skip") {
		t.Fatalf("expected ignored path under the link target %q, got %q", resolved, cfg.IgnoredPaths[0])
	}
}

// A relative --config gives a relative workspace root ("."); entries must still
// be absolute because discovery reports absolute paths.
func TestInitIgnoredPathsWithRelativeConfig(t *testing.T) {
	commandTestStateMu.Lock()
	defer commandTestStateMu.Unlock()

	root := t.TempDir()
	makeGitRepos(t, root, "keep", "old")
	if err := runInitWithConfig(t, root, config.LocalConfigFilename, "old", false); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	cfg, err := config.Load(filepath.Join(root, config.LocalConfigFilename))
	if err != nil {
		t.Fatalf("load generated config: %v", err)
	}
	assertOnlyRegistered(t, cfg, "keep", "old")
	if !filepath.IsAbs(cfg.IgnoredPaths[0]) {
		t.Fatalf("expected an absolute ignored path, got %q", cfg.IgnoredPaths[0])
	}
}

// Case variants are both kept, so whichever spelling discovery reports (it
// reports the on-disk "repo") is present and the repository stays unregistered
// on every OS, including case-insensitive Windows filesystems.
func TestInitIgnoredPathsKeepsCaseVariants(t *testing.T) {
	_, cfgPath, err := runInitIn(t, "Repo,repo", false, "keep", "repo")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load generated config: %v", err)
	}
	assertOnlyRegistered(t, cfg, "keep", "Repo", "repo")
}

func TestInitHelpDocumentsIgnoredPaths(t *testing.T) {
	flag := initCmd.Flags().Lookup("ignored-paths")
	if flag == nil {
		t.Fatal("expected --ignored-paths flag on init")
	}
	if flag.DefValue != "" {
		t.Fatalf("expected empty default, got %q", flag.DefValue)
	}
	usage := initCmd.UsageString()
	for _, want := range []string{"--ignored-paths", "globs are not supported", "workspace root"} {
		if !strings.Contains(usage, want) {
			t.Fatalf("expected init help to mention %q:\n%s", want, usage)
		}
	}
}
