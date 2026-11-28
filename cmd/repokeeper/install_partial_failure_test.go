// SPDX-License-Identifier: MIT
package repokeeper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// resetExitCode clears the exit code shared through the root command's
// context, before the test and after it.
func resetExitCode(t *testing.T, cmd *cobra.Command) {
	t.Helper()
	runtimeStateFor(cmd).exitCode = 0
	t.Cleanup(func() { runtimeStateFor(cmd).exitCode = 0 })
}

// seedCommentedCodexConfig writes a Codex config the installer refuses to
// rewrite, because a TOML round trip would drop its comment.
func seedCommentedCodexConfig(t *testing.T, home, body string) string {
	t.Helper()
	path := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# keep this comment\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Issue #405: Claude was updated, the commented Codex config failed, and
// OpenCode was never attempted. Every runtime must be attempted and reported.
func TestInstallContinuesPastRuntimeFailure(t *testing.T) {
	home := withInstallEnv(t)
	resetExitCode(t, installCmd)
	codexPath := seedCommentedCodexConfig(t, home, "model = \"o3\"\n")

	stdout, stderr, err := runInstallWithFlags(t, map[string]string{
		"claude": "true", "codex": "true", "opencode": "true", "command": "/bin/repokeeper",
	})
	if err != nil {
		t.Fatalf("a per-runtime failure must not abort the command: %v", err)
	}
	if code := runtimeStateFor(installCmd).exitCode; code != 1 {
		t.Fatalf("exit code=%d, want 1 (a runtime failed, ADR-0008)", code)
	}

	claudePath := filepath.Join(home, ".claude.json")
	opencodePath := filepath.Join(home, ".config", "opencode", "opencode.json")
	for _, want := range []string{
		"registered claude at " + claudePath,
		"registered opencode at " + opencodePath,
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout missing %q:\n%s", want, stdout)
		}
	}
	if want := "failed codex at " + codexPath + ": refusing to rewrite"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr missing %q:\n%s", want, stderr)
	}
	for _, path := range []string{claudePath, opencodePath} {
		raw, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(raw), "/bin/repokeeper") {
			t.Errorf("%s not installed: err=%v\n%s", path, err, raw)
		}
	}
}

func TestInstallAllRuntimesSucceedingExitsZero(t *testing.T) {
	withInstallEnv(t)
	resetExitCode(t, installCmd)
	if _, _, err := runInstallWithFlags(t, map[string]string{
		"claude": "true", "opencode": "true", "command": "/bin/repokeeper",
	}); err != nil {
		t.Fatal(err)
	}
	if code := runtimeStateFor(installCmd).exitCode; code != 0 {
		t.Fatalf("exit code=%d, want 0", code)
	}
}

// An unsupported explicit scope is a usage error, caught before any runtime
// is touched, so it cannot leave the other selected runtimes changed.
func TestInstallUnsupportedExplicitScopeWritesNothing(t *testing.T) {
	withInstallEnv(t)
	resetExitCode(t, installCmd)
	project := t.TempDir()
	t.Chdir(project)

	_, _, err := runInstallWithFlags(t, map[string]string{
		"claude": "true", "codex": "true", "scope": "project", "command": "/bin/repokeeper",
	})
	if err == nil || !strings.Contains(err.Error(), "codex does not support --scope project") {
		t.Fatalf("expected a scope usage error, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(project, ".mcp.json")); statErr == nil {
		t.Fatal("claude's project config was written despite the usage error")
	}
}

func TestUninstallContinuesPastRuntimeFailure(t *testing.T) {
	home := withInstallEnv(t)
	resetExitCode(t, uninstallCmd)
	claudePath := seedClaudeEntry(t, home)
	codexPath := seedCommentedCodexConfig(t, home,
		"[mcp_servers.repokeeper]\ncommand = \"/fake/repokeeper\"\nargs = [\"mcp\"]\n")
	restore := withAssumeYes(t, true)
	defer restore()

	stdout, stderr, err := runUninstallWithFlags(t, nil, map[string]string{"claude": "true", "codex": "true"})
	if err != nil {
		t.Fatalf("a per-runtime failure must not abort the command: %v", err)
	}
	if code := runtimeStateFor(uninstallCmd).exitCode; code != 1 {
		t.Fatalf("exit code=%d, want 1", code)
	}
	if want := "removed claude from " + claudePath; !strings.Contains(stdout.String(), want) {
		t.Errorf("stdout missing %q:\n%s", want, stdout)
	}
	if want := "failed codex at " + codexPath + ": refusing to rewrite"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr missing %q:\n%s", want, stderr)
	}
	raw, _ := os.ReadFile(claudePath)
	if strings.Contains(string(raw), "repokeeper") {
		t.Errorf("claude entry still present: %s", raw)
	}
}

func TestUninstallReportsUnreadableConfigAndRemovesTheRest(t *testing.T) {
	home := withInstallEnv(t)
	resetExitCode(t, uninstallCmd)
	claudePath := seedClaudeEntry(t, home)
	codexPath := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(codexPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexPath, []byte("this is [[ not toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	restore := withAssumeYes(t, true)
	defer restore()

	stdout, stderr, err := runUninstallWithFlags(t, nil, map[string]string{"claude": "true", "codex": "true"})
	if err != nil {
		t.Fatalf("an unreadable config must not abort the command: %v", err)
	}
	if code := runtimeStateFor(uninstallCmd).exitCode; code != 1 {
		t.Fatalf("exit code=%d, want 1", code)
	}
	if !strings.Contains(stdout.String(), "removed claude from "+claudePath) {
		t.Errorf("claude not removed:\n%s", stdout)
	}
	if !strings.Contains(stderr.String(), "failed codex at "+codexPath+": parse") {
		t.Errorf("codex parse failure not reported:\n%s", stderr)
	}
}
