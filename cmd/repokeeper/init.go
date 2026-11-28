// SPDX-License-Identifier: MIT
package repokeeper

import (
	"fmt"
	"os"

	"github.com/skaphos/repokeeper/v2/internal/config"
	"github.com/skaphos/repokeeper/v2/internal/engine"
	"github.com/skaphos/repokeeper/v2/internal/registry"
	"github.com/skaphos/repokeeper/v2/internal/sortutil"
	"github.com/skaphos/repokeeper/v2/internal/vcs"
	"github.com/spf13/cobra"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Bootstrap a RepoKeeper configuration",
	Long: "Creates a RepoKeeper config file in the current directory by default, then scans the " +
		"directory containing it (the workspace root) and records the repositories it finds.\n\n" +
		"The generated file includes a commented guide to ignored_paths. Use --ignored-paths to " +
		"pre-populate it with repositories that scan should never register.",
	Example: "  repokeeper init\n" +
		"  repokeeper init --ignored-paths archive/old-service,/srv/mirrors/linux",
	RunE: func(cmd *cobra.Command, args []string) error {
		force, _ := cmd.Flags().GetBool("force")
		rawIgnored, _ := cmd.Flags().GetString("ignored-paths")

		cwd, err := os.Getwd()
		if err != nil {
			return err
		}

		cfgPath, err := config.InitConfigPath(configOverride(cmd), cwd)
		if err != nil {
			return err
		}
		// Parse before touching the filesystem so bad input never removes an
		// existing config under --force.
		ignoredPaths, err := config.ParseIgnoredPaths(rawIgnored, config.ConfigRoot(cfgPath))
		if err != nil {
			return fmt.Errorf("invalid --ignored-paths: %w", err)
		}
		if _, err := os.Stat(cfgPath); err == nil {
			if !force {
				return fmt.Errorf("config already exists at %q (use --force to overwrite)", cfgPath)
			}
			// Ensure forced init replaces the existing config file rather than
			// preserving any prior on-disk content.
			if err := os.Remove(cfgPath); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("remove existing config %q: %w", cfgPath, err)
			}
		}

		cfg := config.DefaultConfig()
		cfg.RegistryPath = ""
		cfg.Registry = &registry.Registry{}
		// Set before the scan below so ignored repositories never enter the
		// registry, even on the first run.
		cfg.IgnoredPaths = ignoredPaths

		if err := config.Save(&cfg, cfgPath); err != nil {
			return err
		}

		eng := engine.New(&cfg, cfg.Registry, vcs.NewGitAdapter(nil), vcs.NewGitErrorClassifier(), vcs.NewGitURLNormalizer(), nil)
		if _, err := eng.Scan(cmd.Context(), engine.ScanOptions{Roots: []string{config.ConfigRoot(cfgPath)}}); err != nil {
			return err
		}
		sortutil.SortRegistryEntries(cfg.Registry.Entries)
		if err := config.SaveInitial(&cfg, cfgPath); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Wrote config to %s\n", cfgPath); err != nil {
			return err
		}
		return nil
	},
}

func init() {
	initCmd.Flags().Bool("force", false, "overwrite existing config without prompting")
	initCmd.Flags().String("ignored-paths", "",
		"comma-separated repository paths to write to ignored_paths so scan never registers them; "+
			"each entry is an exact repository directory (globs are not supported; use exclude), "+
			"and relative entries resolve against the workspace root (the directory containing the config)")

	rootCmd.AddCommand(initCmd)
}
