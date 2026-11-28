// SPDX-License-Identifier: MIT
package repokeeper

import (
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"

	"github.com/skaphos/repokeeper/v2/internal/mcpinstall"
	"github.com/skaphos/repokeeper/v2/internal/mcpserver"
	"github.com/spf13/cobra"
)

var installCmd = &cobra.Command{
	Use:   "install",
	Short: "Register RepoKeeper as an MCP server in your agent runtime",
	Long: "Writes a `repokeeper mcp` entry into the config file of each detected (or explicitly selected) runtime.\n\n" +
		"Auto-detects Claude Code, Codex, OpenCode, and Grok by default. Use --claude/--codex/--opencode/--grok to restrict the targets. " +
		"Use --scope project to write the current directory's project-scoped config instead of the user-scoped one. " +
		"Use --command to override the binary path written to config (defaults to the current executable).",
	RunE: runInstall,
}

func init() {
	installCmd.Flags().Bool("claude", false, "target Claude Code")
	installCmd.Flags().Bool("codex", false, "target Codex")
	installCmd.Flags().Bool("opencode", false, "target OpenCode")
	installCmd.Flags().Bool("grok", false, "target Grok")
	installCmd.Flags().String("scope", "user", "config scope (user|project)")
	installCmd.Flags().String("command", "", "binary path to write into config (default: os.Executable())")
	installCmd.Flags().String("manual", "", "print config snippet(s) to stdout instead of writing (value: all|claude|codex|opencode|grok)")
	installCmd.Flags().Lookup("manual").NoOptDefVal = "all"
	rootCmd.AddCommand(installCmd)
}

func runInstall(cmd *cobra.Command, _ []string) error {
	claude, _ := cmd.Flags().GetBool("claude")
	codex, _ := cmd.Flags().GetBool("codex")
	opencode, _ := cmd.Flags().GetBool("opencode")
	grok, _ := cmd.Flags().GetBool("grok")
	scopeStr, _ := cmd.Flags().GetString("scope")
	override, _ := cmd.Flags().GetString("command")

	if cmd.Flags().Changed("manual") {
		target, _ := cmd.Flags().GetString("manual")
		desired, err := desiredInstallEntry(override)
		if err != nil {
			return err
		}
		return printManualSnippets(cmd.OutOrStdout(), target, desired)
	}

	scope, err := parseInstallScope(scopeStr)
	if err != nil {
		return err
	}

	sel := mcpinstall.SelectionFromFlags(claude, codex, opencode, grok)
	explicit := len(sel.Explicit) > 0
	runtimes, err := sel.Resolve()
	if err != nil {
		return err
	}
	if len(runtimes) == 0 {
		return errors.New("no MCP-capable runtime detected; pass --claude, --codex, --opencode, or --grok explicitly")
	}

	if err := requireScopeSupport(runtimes, scope, explicit); err != nil {
		return err
	}
	desired, err := desiredInstallEntry(override)
	if err != nil {
		return err
	}

	// Every runtime is attempted: a failure in one is reported and the rest
	// still run, so runtimes are never left half-installed (ADR-0008, #405).
	failed := false
	for _, r := range runtimes {
		path, status, err := installRuntime(r, scope, desired)
		if errors.Is(err, mcpinstall.ErrScopeUnsupported) {
			// Auto-detected runtime without a config at this scope.
			continue
		}
		if err != nil {
			failed = true
			reportRuntimeFailure(cmd, r.Name(), path, err)
			continue
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s at %s\n", status, r.Name(), path); err != nil {
			return err
		}
	}
	if failed {
		raiseExitCode(cmd, 1)
	}
	return nil
}

// installRuntime registers desired in r's config at scope. It returns the
// config path (empty if it could not be resolved) and the outcome:
// registered, updated or unchanged.
func installRuntime(r mcpinstall.Runtime, scope mcpinstall.Scope, desired mcpinstall.Entry) (path, status string, err error) {
	path, err = r.ConfigPath(scope)
	if err != nil {
		return "", "", err
	}
	existing, present, err := r.ReadEntry(path)
	if err != nil {
		return path, "", err
	}
	if present && reflect.DeepEqual(existing, desired) {
		return path, "unchanged", nil
	}
	if err := r.WriteEntry(path, desired); err != nil {
		return path, "", err
	}
	if present {
		return path, "updated", nil
	}
	return path, "registered", nil
}

// requireScopeSupport rejects an explicitly selected runtime that has no
// config at scope. It runs before any runtime is touched, so a usage error
// never leaves the other selected runtimes changed. Auto-detected runtimes
// without the scope are skipped by the caller instead.
func requireScopeSupport(runtimes []mcpinstall.Runtime, scope mcpinstall.Scope, explicit bool) error {
	if !explicit {
		return nil
	}
	for _, r := range runtimes {
		if _, err := r.ConfigPath(scope); errors.Is(err, mcpinstall.ErrScopeUnsupported) {
			return fmt.Errorf("%s does not support --scope %s", r.Name(), scope)
		}
	}
	return nil
}

// reportRuntimeFailure prints one runtime's failure to stderr. It is not
// silenced by --quiet: the exit code alone would not say which runtime
// failed or why.
func reportRuntimeFailure(cmd *cobra.Command, name, path string, err error) {
	where := ""
	if path != "" {
		where = " at " + path
	}
	if _, writeErr := fmt.Fprintf(cmd.ErrOrStderr(), "failed %s%s: %v\n", name, where, err); writeErr != nil {
		_, _ = fmt.Fprintf(os.Stderr, "repokeeper: failed %s%s: %v\n", name, where, err)
	}
}

func parseInstallScope(s string) (mcpinstall.Scope, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "user":
		return mcpinstall.ScopeUser, nil
	case "project":
		return mcpinstall.ScopeProject, nil
	default:
		return 0, fmt.Errorf("invalid --scope %q (want user or project)", s)
	}
}

// manualTargets are the runtime names install --manual knows about,
// in the order `--manual=all` emits them.
var manualTargets = []string{"claude", "codex", "opencode", "grok"}

func printManualSnippets(w io.Writer, target string, desired mcpinstall.Entry) error {
	key := strings.ToLower(strings.TrimSpace(target))
	if key == "" {
		key = "all"
	}
	var names []string
	switch key {
	case "all":
		names = manualTargets
	case "claude", "codex", "opencode", "grok":
		names = []string{key}
	default:
		return fmt.Errorf("invalid --manual %q (want all|claude|codex|opencode|grok)", target)
	}
	for i, name := range names {
		snippet, err := mcpinstall.Snippet(name, desired)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "# %s\n%s", name, snippet); err != nil {
			return err
		}
		if name == "claude" {
			if err := printClaudePermissionsBlock(w); err != nil {
				return err
			}
		}
		if i < len(names)-1 {
			if _, err := fmt.Fprintln(w); err != nil {
				return err
			}
		}
	}
	return nil
}

// printClaudePermissionsBlock emits a commented, paste-ready
// permissions.allow snippet for ~/.claude/settings.json that auto-approves
// RepoKeeper's read-only tools. Mutation tools are deliberately excluded so
// they keep prompting (ADR-0001). The tool list is derived from the live MCP
// server annotations, so it cannot drift from what the server registers.
func printClaudePermissionsBlock(w io.Writer) error {
	permissions, err := mcpinstall.ClaudePermissionsSnippet(mcpserver.ReadOnlyToolNames())
	if err != nil {
		return err
	}
	if _, err := fmt.Fprint(w,
		"\n# claude — recommended ~/.claude/settings.json permissions\n"+
			"# Auto-approves RepoKeeper's read-only tools. Mutation tools (scan_workspace,\n"+
			"# execute_sync, set_labels, add_repository, remove_repository) are omitted on\n"+
			"# purpose so they keep prompting.\n",
	); err != nil {
		return err
	}
	_, err = fmt.Fprint(w, permissions)
	return err
}

func desiredInstallEntry(override string) (mcpinstall.Entry, error) {
	bin := strings.TrimSpace(override)
	if bin == "" {
		exe, err := os.Executable()
		if err != nil {
			return mcpinstall.Entry{}, fmt.Errorf("resolve binary path: %w", err)
		}
		bin = exe
	}
	return mcpinstall.Entry{Command: bin, Args: []string{"mcp"}, Enabled: true}, nil
}
