// SPDX-License-Identifier: MIT
package repokeeper

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
	"github.com/skaphos/repokeeper/v2/internal/config"
	"github.com/skaphos/repokeeper/v2/internal/model"
	"github.com/skaphos/repokeeper/v2/internal/registry"
	"github.com/skaphos/repokeeper/v2/internal/repometa"
	"github.com/skaphos/repokeeper/v2/internal/selector"
	"github.com/spf13/cobra"
)

var indexCmd = &cobra.Command{
	Use:   "index <selector>",
	Short: "Interactively propose repo-local metadata for a tracked repository",
	Long: `Interactively propose repo-local metadata for a tracked repository.

By default the command previews the proposed .repokeeper-repo.yaml without
writing it. When the repository already has a metadata file, the preview is
rendered as a unified diff of the current file against the proposed content
(or a note that it is unchanged); otherwise the full proposed file is shown.

Pass --write to save the proposal. Overwriting an existing file requires
--force, and the diff is shown before the write is confirmed.` + "\n\n" + repoSelectorUsage,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		cfgPath, err := config.ResolveConfigPath(configOverride(cmd), cwd)
		if err != nil {
			return err
		}
		cfg, err := config.Load(cfgPath)
		if err != nil {
			return err
		}
		cfgRoot := config.EffectiveRoot(cfgPath)
		if cfg.Registry == nil {
			return fmt.Errorf("registry not found in %q (run repokeeper scan first)", cfgPath)
		}

		entry, err := selectRegistryEntryForDescribe(cfg.Registry.Entries, args[0], cwd, []string{cfgRoot})
		if err != nil {
			return err
		}
		writeFile, _ := cmd.Flags().GetBool("write")
		force, _ := cmd.Flags().GetBool("force")
		promoteLocalLabels, _ := cmd.Flags().GetBool("promote-local-labels")
		yes := assumeYes(cmd)

		existingPath, existing, existingErr := repometa.Load(entry.Path)
		switch {
		case existingErr == nil:
		case errors.Is(existingErr, repometa.ErrNotFound):
			existingPath = filepath.Join(entry.Path, repometa.PreferredFilename)
		case force:
			existingPath = fallbackMetadataPath(entry.Path, existingPath)
		default:
			return fmt.Errorf("load existing repo metadata: %w (use --force to replace)", existingErr)
		}

		// The questionnaire and the final confirmation must share one buffered
		// reader: a separate reader per prompt can read ahead past its own
		// answers, so piped or pasted input would lose the confirmation.
		in := bufio.NewReader(cmd.InOrStdin())
		proposal, err := buildIndexProposal(entry, existing, yes, promoteLocalLabels, in, cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		proposed, err := repometa.Render(proposal)
		if err != nil {
			return err
		}
		if err := writeMetadataPreview(cmd.OutOrStdout(), existingPath, proposed, existingErr); err != nil {
			return err
		}
		if err := validateIndexProposal(cmd, proposal, cfg.Registry, ""); err != nil {
			return fmt.Errorf("invalid repo metadata proposal: %w", err)
		}
		if !writeFile {
			infof(cmd, "preview only; rerun with --write to save repo metadata")
			return nil
		}
		// The diff/preview above is always shown first; only then enforce that
		// overwriting an existing, loadable file requires --force.
		if existingErr == nil && !force {
			return fmt.Errorf("repo metadata already exists at %s (use --force to overwrite)", existingPath)
		}
		if !yes {
			confirmed, err := confirmWithPromptFrom(cmd, in, fmt.Sprintf("Write repo metadata to %s? [y/N]: ", existingPath))
			if err != nil {
				return err
			}
			if !confirmed {
				infof(cmd, "index cancelled")
				return nil
			}
		}
		writtenPath, err := repometa.Save(entry.Path, proposal, force)
		if err != nil {
			return err
		}
		entryIndex := cfg.Registry.FindEntryIndex(entry.RepoID, entry.Path)
		if entryIndex < 0 {
			return fmt.Errorf("registry entry not found for %s", entry.RepoID)
		}
		refreshed := model.RepoStatus{RepoID: entry.RepoID, Path: entry.Path}
		registry.SeedRepoMetadataStatus(cfg.Registry.Entries[entryIndex], &refreshed)
		repometa.Apply(&refreshed)
		updatedEntry := cfg.Registry.Entries[entryIndex]
		registry.StoreRepoMetadataStatus(&updatedEntry, refreshed)
		cfg.Registry.Entries[entryIndex] = updatedEntry
		if err := config.Save(cfg, cfgPath); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "wrote repo metadata for %s to %s\n", entry.RepoID, writtenPath); err != nil {
			return err
		}
		return nil
	},
}

var indexReposCmd = &cobra.Command{
	Use:   "repos",
	Short: "Preview or write repo-local metadata for selected repositories",
	Long: `Preview or write repo-local metadata for selected repositories.

Each selected repository is previewed in turn. When a repository already has a
.repokeeper-repo.yaml, its preview is rendered as a unified diff of the current
file against the proposed content (or a note that it is unchanged); otherwise
the full proposed file is shown.

Pass --write to save the proposals. Overwriting existing files requires
--force, and the diffs are shown before the write is confirmed.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		cfgPath, err := config.ResolveConfigPath(configOverride(cmd), cwd)
		if err != nil {
			return err
		}
		cfg, err := config.Load(cfgPath)
		if err != nil {
			return err
		}
		if cfg.Registry == nil {
			return fmt.Errorf("registry not found in %q (run repokeeper scan first)", cfgPath)
		}

		promoteLocalLabels, _ := cmd.Flags().GetBool("promote-local-labels")
		if !promoteLocalLabels {
			return fmt.Errorf("bulk index requires --promote-local-labels")
		}
		writeFile, _ := cmd.Flags().GetBool("write")
		force, _ := cmd.Flags().GetBool("force")
		yes := assumeYes(cmd)
		labelSelectorRaw, _ := cmd.Flags().GetString("selector")
		localLabelSelectorRaw, _ := cmd.Flags().GetString("local-selector")
		labelSelector, err := selector.ParseLabelSelector(labelSelectorRaw)
		if err != nil {
			return err
		}
		localLabelSelector, err := selector.ParseLabelSelectorForFlag(localLabelSelectorRaw, "--local-selector")
		if err != nil {
			return err
		}
		if len(labelSelector) == 0 && len(localLabelSelector) == 0 {
			return fmt.Errorf("bulk index requires --selector and/or --local-selector")
		}

		selected, err := selectIndexBulkEntries(cmd, cfg)
		if err != nil {
			return err
		}
		selected = filterBulkIndexEntriesByLabels(selected, labelSelector, localLabelSelector)
		if len(selected) == 0 {
			return fmt.Errorf("no repositories matched the supplied selectors")
		}

		type bulkProposal struct {
			entry       registry.Entry
			target      string
			proposal    *model.RepoMetadata
			existingErr error
		}
		proposals := make([]bulkProposal, 0, len(selected))
		for _, entry := range selected {
			existingPath, existing, existingErr := repometa.Load(entry.Path)
			switch {
			case existingErr == nil:
			case errors.Is(existingErr, repometa.ErrNotFound):
				existingPath = filepath.Join(entry.Path, repometa.PreferredFilename)
			case force:
				existingPath = fallbackMetadataPath(entry.Path, existingPath)
			default:
				return fmt.Errorf("load existing repo metadata for %s: %w (use --force to replace)", entry.RepoID, existingErr)
			}
			proposal := guessRepoMetadataDefaults(entry, existing)
			proposal.Labels = mergePromotedLabels(proposal.Labels, entry.Labels)
			proposals = append(proposals, bulkProposal{entry: entry, target: existingPath, proposal: proposal, existingErr: existingErr})
		}

		for _, proposal := range proposals {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "# Repo: %s\n", proposal.entry.RepoID); err != nil {
				return err
			}
			proposed, err := repometa.Render(proposal.proposal)
			if err != nil {
				return err
			}
			if err := writeMetadataPreview(cmd.OutOrStdout(), proposal.target, proposed, proposal.existingErr); err != nil {
				return err
			}
			if err := validateIndexProposal(cmd, proposal.proposal, cfg.Registry, proposal.entry.RepoID+": "); err != nil {
				return fmt.Errorf("invalid repo metadata proposal for %s: %w", proposal.entry.RepoID, err)
			}
		}
		if !writeFile {
			infof(cmd, "preview only; rerun with --write to save repo metadata")
			return nil
		}
		// Previews/diffs for every repo are shown above; only then enforce that
		// overwriting an existing, loadable file requires --force.
		if !force {
			for _, proposal := range proposals {
				if proposal.existingErr == nil {
					return fmt.Errorf("repo metadata already exists at %s for %s (use --force to overwrite)", proposal.target, proposal.entry.RepoID)
				}
			}
		}
		if !yes {
			confirmed, err := confirmWithPrompt(cmd, fmt.Sprintf("Write repo metadata for %d repositories? [y/N]: ", len(proposals)))
			if err != nil {
				return err
			}
			if !confirmed {
				infof(cmd, "bulk index cancelled")
				return nil
			}
		}
		for _, proposal := range proposals {
			_, err := repometa.Save(proposal.entry.Path, proposal.proposal, force)
			if err != nil {
				return fmt.Errorf("write repo metadata for %s: %w", proposal.entry.RepoID, err)
			}
			entryIndex := cfg.Registry.FindEntryIndex(proposal.entry.RepoID, proposal.entry.Path)
			if entryIndex < 0 {
				return fmt.Errorf("registry entry not found for %s", proposal.entry.RepoID)
			}
			refreshed := model.RepoStatus{RepoID: proposal.entry.RepoID, Path: proposal.entry.Path}
			registry.SeedRepoMetadataStatus(cfg.Registry.Entries[entryIndex], &refreshed)
			repometa.Apply(&refreshed)
			updatedEntry := cfg.Registry.Entries[entryIndex]
			registry.StoreRepoMetadataStatus(&updatedEntry, refreshed)
			cfg.Registry.Entries[entryIndex] = updatedEntry
		}
		if err := config.Save(cfg, cfgPath); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "wrote repo metadata for %d repositories\n", len(proposals)); err != nil {
			return err
		}
		return nil
	},
}

func init() {
	indexCmd.Flags().Bool("write", false, "write repo metadata to the repository root after preview")
	indexCmd.Flags().Bool("force", false, "overwrite or replace an existing repo metadata file")
	indexCmd.Flags().Bool("promote-local-labels", false, "seed shared repo metadata labels from machine-local labels")
	indexReposCmd.Flags().Bool("write", false, "write repo metadata to each selected repository after preview")
	indexReposCmd.Flags().Bool("force", false, "overwrite or replace existing repo metadata files")
	indexReposCmd.Flags().Bool("promote-local-labels", false, "seed shared repo metadata labels from machine-local labels")
	indexReposCmd.Flags().String("selector", "", "filter repos by shared repo metadata labels (key or key=value, comma-separated)")
	indexReposCmd.Flags().String("local-selector", "", "filter repos by machine-local labels (key or key=value, comma-separated)")
	indexCmd.AddCommand(indexReposCmd)
	rootCmd.AddCommand(indexCmd)
}

func selectIndexBulkEntries(cmd *cobra.Command, cfg *config.Config) ([]registry.Entry, error) {
	reg := cfg.Registry
	entries := make([]registry.Entry, 0, len(reg.Entries))
	for _, entry := range reg.Entries {
		if entry.Status != registry.StatusPresent {
			continue
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func filterBulkIndexEntriesByLabels(entries []registry.Entry, sharedReqs, localReqs []selector.LabelRequirement) []registry.Entry {
	if len(sharedReqs) == 0 && len(localReqs) == 0 {
		return entries
	}
	filtered := make([]registry.Entry, 0, len(entries))
	for _, entry := range entries {
		sharedLabels := map[string]string(nil)
		if entry.RepoMetadata != nil {
			sharedLabels = entry.RepoMetadata.Labels
		}
		if !selector.LabelsMatchSelector(sharedLabels, sharedReqs) {
			continue
		}
		if !selector.LabelsMatchSelector(entry.Labels, localReqs) {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

func buildIndexProposal(entry registry.Entry, existing *model.RepoMetadata, yes bool, promoteLocalLabels bool, in io.Reader, out io.Writer) (*model.RepoMetadata, error) {
	defaults := guessRepoMetadataDefaults(entry, existing)
	if promoteLocalLabels {
		defaults.Labels = mergePromotedLabels(defaults.Labels, entry.Labels)
	}
	if yes {
		return defaults, nil
	}
	q := newIndexQuestioner(in, out)
	name, err := q.askString("Repository name", defaults.Name)
	if err != nil {
		return nil, err
	}
	repoID, err := q.askString("Repo ID assertion", defaults.RepoID)
	if err != nil {
		return nil, err
	}
	labels, err := q.askAssignments("Labels (key=value,key=value)", defaults.Labels)
	if err != nil {
		return nil, err
	}
	entrypoints, err := q.askAssignments("Entrypoints (key=path,key=path)", defaults.Entrypoints)
	if err != nil {
		return nil, err
	}
	authoritative, err := q.askList("Authoritative paths (comma-separated)", defaults.Paths.Authoritative)
	if err != nil {
		return nil, err
	}
	lowValue, err := q.askList("Low-value paths (comma-separated)", defaults.Paths.LowValue)
	if err != nil {
		return nil, err
	}
	provides, err := q.askList("Provides (comma-separated)", defaults.Provides)
	if err != nil {
		return nil, err
	}
	related, err := q.askRelatedRepos("Related repos (repo_id[:relationship],...)", defaults.RelatedRepos)
	if err != nil {
		return nil, err
	}
	proposal := &model.RepoMetadata{
		Name:        strings.TrimSpace(name),
		RepoID:      strings.TrimSpace(repoID),
		Labels:      normalizeMetadataMap(labels),
		Entrypoints: normalizeMetadataMap(entrypoints),
		Paths: model.RepoMetadataPaths{
			Authoritative: authoritative,
			LowValue:      lowValue,
		},
		Provides:     provides,
		RelatedRepos: related,
	}
	if proposal.RepoID != "" && proposal.RepoID != entry.RepoID {
		return nil, fmt.Errorf("repo metadata repo_id %q must match tracked repo_id %q", proposal.RepoID, entry.RepoID)
	}
	return proposal, nil
}

type indexQuestioner struct {
	reader *bufio.Reader
	out    io.Writer
}

// newIndexQuestioner reuses in when it is a *bufio.Reader with at least bufio's
// default buffer size, allowing callers to share buffered input with later prompts.
func newIndexQuestioner(in io.Reader, out io.Writer) *indexQuestioner {
	return &indexQuestioner{reader: bufio.NewReader(in), out: out}
}

func (q *indexQuestioner) askString(label, defaultValue string) (string, error) {
	response, err := q.readLine(label, defaultValue)
	if err != nil {
		return "", err
	}
	if response == "" {
		return defaultValue, nil
	}
	return response, nil
}

func (q *indexQuestioner) askAssignments(label string, defaults map[string]string) (map[string]string, error) {
	response, err := q.readLine(label, formatAssignmentDefaults(defaults))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(response) == "" {
		return cloneMetadataMap(defaults), nil
	}
	assignments, err := parseIndexAssignments(response)
	if err != nil {
		return nil, err
	}
	return assignments, nil
}

func (q *indexQuestioner) askList(label string, defaults []string) ([]string, error) {
	response, err := q.readLine(label, strings.Join(defaults, ","))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(response) == "" {
		return append([]string(nil), defaults...), nil
	}
	return parseIndexList(response), nil
}

func (q *indexQuestioner) askRelatedRepos(label string, defaults []model.RepoMetadataRelatedRepo) ([]model.RepoMetadataRelatedRepo, error) {
	response, err := q.readLine(label, formatRelatedRepoDefaults(defaults))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(response) == "" {
		return append([]model.RepoMetadataRelatedRepo(nil), defaults...), nil
	}
	return parseRelatedRepos(response)
}

func (q *indexQuestioner) readLine(label, defaultValue string) (string, error) {
	prompt := label + ": "
	if strings.TrimSpace(defaultValue) != "" {
		prompt = fmt.Sprintf("%s [%s]: ", label, defaultValue)
	}
	if _, err := fmt.Fprint(q.out, prompt); err != nil {
		return "", err
	}
	line, err := q.reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func guessRepoMetadataDefaults(entry registry.Entry, existing *model.RepoMetadata) *model.RepoMetadata {
	if existing != nil {
		copy := *existing
		copy.Labels = cloneMetadataMap(existing.Labels)
		copy.Entrypoints = cloneMetadataMap(existing.Entrypoints)
		copy.Paths.Authoritative = append([]string(nil), existing.Paths.Authoritative...)
		copy.Paths.LowValue = append([]string(nil), existing.Paths.LowValue...)
		copy.Provides = append([]string(nil), existing.Provides...)
		copy.RelatedRepos = append([]model.RepoMetadataRelatedRepo(nil), existing.RelatedRepos...)
		return &copy
	}
	metadata := &model.RepoMetadata{RepoID: entry.RepoID}
	if base := filepath.Base(entry.Path); base != "" && base != "." {
		metadata.Name = humanizeRepoName(base)
	}
	metadata.Entrypoints = make(map[string]string)
	if readme := detectReadmeEntrypoint(entry.Path); readme != "" {
		metadata.Entrypoints["readme"] = readme
	}
	metadata.Paths.Authoritative = detectAuthoritativePaths(entry.Path)
	metadata.Paths.LowValue = detectLowValuePaths(entry.Path)
	return metadata
}

// validateIndexProposal validates a proposal the way repometa.Save will, so a
// proposal that cannot be written fails before the write is confirmed rather
// than after. It runs after the preview so the user still sees what was
// proposed.
//
// related_repos IDs missing from the registry are reported as warnings on
// stderr (suppressed by --quiet) and never fail the command: the related
// repository may simply not be cloned on this machine. For the same reason they
// do not raise the exit code, so `index --write` that saved the file exits 0.
// prefix labels each warning with its repository in multi-repo output.
func validateIndexProposal(cmd *cobra.Command, proposal *model.RepoMetadata, reg *registry.Registry, prefix string) error {
	warnings, err := repometa.Validate(proposal, registryRepoIDResolver(reg))
	for _, warning := range warnings {
		infof(cmd, "warning: %s%s", prefix, warning)
	}
	return err
}

// registryRepoIDResolver adapts the loaded registry to repometa's resolver. It
// matches repo_id exactly through Registry.FindByRepoID, the same lookup
// get_related_repositories uses to attach a path, so a related repo warned
// about here is exactly one that tool would return without a path. Every
// registry entry counts, whatever its status: a repo marked missing is still
// known. A nil registry yields a nil resolver, which skips the check.
func registryRepoIDResolver(reg *registry.Registry) repometa.RepoIDResolver {
	if reg == nil {
		return nil
	}
	return func(repoID string) bool { return reg.FindByRepoID(repoID) != nil }
}

func fallbackMetadataPath(repoRoot, current string) string {
	if strings.TrimSpace(current) != "" {
		return current
	}
	return filepath.Join(repoRoot, repometa.PreferredFilename)
}

// writeMetadataPreview renders an index proposal for the user. Whenever a file
// already exists at existingPath it shows a unified diff of that file's raw
// bytes against the proposed content (or a note when nothing would change) —
// even if the file could not be parsed/loaded, so a --force replace still shows
// what would change. When no file exists it prints the full proposed file.
// loadErr is the error from loading the existing metadata (if any) and is used
// only to annotate the diff when the on-disk file could not be parsed. proposed
// must be the canonical bytes Save would write (see repometa.Render).
func writeMetadataPreview(out io.Writer, existingPath string, proposed []byte, loadErr error) error {
	current, readErr := os.ReadFile(existingPath)
	if readErr != nil {
		// No existing file on disk (or it can't be read): show the full proposal.
		_, err := fmt.Fprintf(out, "# Repo metadata preview\n# Target: %s\n%s", existingPath, string(proposed))
		return err
	}
	note := ""
	if loadErr != nil && !errors.Is(loadErr, repometa.ErrNotFound) {
		note = fmt.Sprintf("# note: existing file could not be parsed (%v); diffing raw contents\n", loadErr)
	}
	diff, err := unifiedDiff(current, proposed, existingPath)
	if err != nil {
		return err
	}
	if diff == "" {
		_, err := fmt.Fprintf(out, "# Repo metadata unchanged\n# Target: %s\n%s", existingPath, note)
		return err
	}
	_, err = fmt.Fprintf(out, "# Repo metadata diff\n# Target: %s\n%s%s", existingPath, note, diff)
	return err
}

// unifiedDiff returns a unified diff describing the change from current to
// proposed for the file at path, with three lines of context. It returns an
// empty string when the two are identical.
func unifiedDiff(current, proposed []byte, path string) (string, error) {
	if bytes.Equal(current, proposed) {
		return "", nil
	}
	return difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:        difflib.SplitLines(string(current)),
		B:        difflib.SplitLines(string(proposed)),
		FromFile: path + " (current)",
		ToFile:   path + " (proposed)",
		Context:  3,
	})
}

func detectReadmeEntrypoint(repoRoot string) string {
	for _, candidate := range []string{"README.md", "README.rst", "README.txt", "README"} {
		if _, err := os.Stat(filepath.Join(repoRoot, candidate)); err == nil {
			return candidate
		}
	}
	return ""
}

func detectAuthoritativePaths(repoRoot string) []string {
	entries, err := os.ReadDir(repoRoot)
	if err != nil {
		return nil
	}
	preferred := []string{"docs", "src", "cmd", "internal", "pkg", "app", "lib", "templates", "scripts", "examples"}
	available := make(map[string]bool, len(entries))
	for _, entry := range entries {
		available[entry.Name()] = true
	}
	out := make([]string, 0, len(preferred))
	for _, name := range preferred {
		if available[name] {
			out = append(out, name+"/")
		}
	}
	return out
}

func detectLowValuePaths(repoRoot string) []string {
	entries, err := os.ReadDir(repoRoot)
	if err != nil {
		return nil
	}
	preferred := []string{"generated", "dist", "build", "archive", ".github", "vendor", "node_modules"}
	available := make(map[string]bool, len(entries))
	for _, entry := range entries {
		available[entry.Name()] = true
	}
	out := make([]string, 0, len(preferred))
	for _, name := range preferred {
		if available[name] {
			out = append(out, name+"/")
		}
	}
	return out
}

func humanizeRepoName(name string) string {
	replacer := strings.NewReplacer("-", " ", "_", " ")
	parts := strings.Fields(replacer.Replace(name))
	for i, part := range parts {
		parts[i] = strings.ToUpper(part[:1]) + strings.ToLower(part[1:])
	}
	return strings.Join(parts, " ")
}

func formatAssignmentDefaults(values map[string]string) string {
	if len(values) == 0 {
		return ""
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", key, values[key]))
	}
	return strings.Join(parts, ",")
}

func parseIndexAssignments(raw string) (map[string]string, error) {
	parts := splitCSV(raw)
	if len(parts) == 0 {
		return nil, nil
	}
	return parseMetadataAssignments(parts, "repo metadata")
}

func parseIndexList(raw string) []string {
	return splitCSV(raw)
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		out = append(out, trimmed)
	}
	sort.Strings(out)
	return out
}

func formatRelatedRepoDefaults(values []model.RepoMetadataRelatedRepo) string {
	if len(values) == 0 {
		return ""
	}
	parts := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value.Relationship) == "" {
			parts = append(parts, value.RepoID)
			continue
		}
		parts = append(parts, fmt.Sprintf("%s:%s", value.RepoID, value.Relationship))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func parseRelatedRepos(raw string) ([]model.RepoMetadataRelatedRepo, error) {
	parts := splitCSV(raw)
	out := make([]model.RepoMetadataRelatedRepo, 0, len(parts))
	for _, part := range parts {
		repoID, relationship, _ := strings.Cut(part, ":")
		repoID = strings.TrimSpace(repoID)
		relationship = strings.TrimSpace(relationship)
		if repoID == "" {
			return nil, fmt.Errorf("related repos entries require repo_id")
		}
		out = append(out, model.RepoMetadataRelatedRepo{RepoID: repoID, Relationship: relationship})
	}
	return out, nil
}
