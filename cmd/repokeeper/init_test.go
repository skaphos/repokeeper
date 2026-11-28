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
	for _, name := range repos {
		repoPath := filepath.Join(tmp, name)
		mustRunGit(t, tmp, "init", repoPath)
		mustRunGit(t, repoPath, "commit", "--allow-empty", "-m", "init")
	}
	return tmp, cfgPath, runInitWithConfig(t, cfgPath, ignoredPaths, force)
}

// runInitWithConfig runs init for an explicit config path and restores the
// shared command flag state afterwards. Callers hold commandTestStateMu.
func runInitWithConfig(t *testing.T, cfgPath, ignoredPaths string, force bool) error {
	t.Helper()
	prevConfig, _ := rootCmd.PersistentFlags().GetString("config")
	_ = rootCmd.PersistentFlags().Set("config", cfgPath)
	defer func() { _ = rootCmd.PersistentFlags().Set("config", prevConfig) }()
	origWD, _ := os.Getwd()
	_ = os.Chdir(filepath.Dir(cfgPath))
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
	err = runInitWithConfig(t, cfgPath, "**/vendor/**", true)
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
