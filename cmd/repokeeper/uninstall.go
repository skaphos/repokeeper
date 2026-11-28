// SPDX-License-Identifier: MIT
package repokeeper

import (
	"errors"
	"fmt"

	"github.com/skaphos/repokeeper/v2/internal/mcpinstall"
	"github.com/spf13/cobra"
)

var uninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Remove RepoKeeper MCP server entries from runtime configs",
	Long: "Removes the `repokeeper` MCP entry from each detected (or explicitly selected) runtime config at the chosen scope.\n\n" +
		"Prompts once before deleting unless --yes is set. Silently no-ops when no entries are present to remove.",
	RunE: runUninstall,
}

func init() {
	uninstallCmd.Flags().Bool("claude", false, "target Claude Code")
	uninstallCmd.Flags().Bool("codex", false, "target Codex")
	uninstallCmd.Flags().Bool("opencode", false, "target OpenCode")
	uninstallCmd.Flags().Bool("grok", false, "target Grok")
	uninstallCmd.Flags().String("scope", "user", "config scope (user|project)")
	rootCmd.AddCommand(uninstallCmd)
}

// uninstallTarget pairs a runtime adapter with the resolved config
// path its entry lives at. err is set when the runtime's config could
// not be resolved or read; path is then empty if it was never resolved.
type uninstallTarget struct {
	runtime mcpinstall.Runtime
	path    string
	err     error
}

func runUninstall(cmd *cobra.Command, _ []string) error {
	claude, _ := cmd.Flags().GetBool("claude")
	codex, _ := cmd.Flags().GetBool("codex")
	opencode, _ := cmd.Flags().GetBool("opencode")
	grok, _ := cmd.Flags().GetBool("grok")
	scopeStr, _ := cmd.Flags().GetString("scope")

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
	// A runtime whose config cannot be read is reported and skipped; the
	// others are still offered for removal (ADR-0008, #405).
	targets, failures := collectUninstallTargets(runtimes, scope)
	for _, f := range failures {
		reportRuntimeFailure(cmd, f.runtime.Name(), f.path, f.err)
	}
	if len(failures) > 0 {
		raiseExitCode(cmd, 1)
	}
	if len(targets) == 0 {
		return nil
	}

	if !assumeYes(cmd) {
		prompt := fmt.Sprintf("Remove repokeeper MCP entry from %d config(s)? [y/N]: ", len(targets))
		confirmed, err := confirmWithPrompt(cmd, prompt)
		if err != nil {
			return err
		}
		if !confirmed {
			infof(cmd, "uninstall cancelled")
			return nil
		}
	}

	for _, t := range targets {
		removed, err := t.runtime.RemoveEntry(t.path)
		if err != nil {
			reportRuntimeFailure(cmd, t.runtime.Name(), t.path, err)
			raiseExitCode(cmd, 1)
			continue
		}
		if removed {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "removed %s from %s\n", t.runtime.Name(), t.path); err != nil {
				return err
			}
		}
	}
	return nil
}

// collectUninstallTargets resolves the config path of each selected runtime
// and keeps those that actually hold our entry. A runtime without a config at
// scope is skipped (requireScopeSupport has already rejected explicit ones);
// one whose config cannot be resolved or read is returned as a failure, with
// err set, rather than stopping the others.
func collectUninstallTargets(runtimes []mcpinstall.Runtime, scope mcpinstall.Scope) (targets, failures []uninstallTarget) {
	for _, r := range runtimes {
		path, err := r.ConfigPath(scope)
		if errors.Is(err, mcpinstall.ErrScopeUnsupported) {
			continue
		}
		if err == nil {
			var present bool
			if _, present, err = r.ReadEntry(path); err == nil && !present {
				continue
			}
		}
		if err != nil {
			failures = append(failures, uninstallTarget{runtime: r, path: path, err: err})
			continue
		}
		targets = append(targets, uninstallTarget{runtime: r, path: path})
	}
	return targets, failures
}
