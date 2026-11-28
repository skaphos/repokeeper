// SPDX-License-Identifier: MIT
package repokeeper

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skaphos/repokeeper/v2/internal/config"
	"github.com/skaphos/repokeeper/v2/internal/model"
	"github.com/skaphos/repokeeper/v2/internal/registry"
	"github.com/skaphos/repokeeper/v2/internal/repometa"
)

func TestFormatAssignmentDefaultsSortsKeys(t *testing.T) {
	t.Parallel()

	got := formatAssignmentDefaults(map[string]string{"zeta": "last", "alpha": "first"})
	if got != "alpha=first,zeta=last" {
		t.Fatalf("expected sorted assignments, got %q", got)
	}
}

func TestParseIndexAssignments(t *testing.T) {
	t.Parallel()

	got, err := parseIndexAssignments("zeta=last, alpha=first")
	if err != nil {
		t.Fatalf("parse assignments: %v", err)
	}
	if got["alpha"] != "first" || got["zeta"] != "last" {
		t.Fatalf("unexpected assignments: %#v", got)
	}

	empty, err := parseIndexAssignments(" , ")
	if err != nil {
		t.Fatalf("parse empty assignments: %v", err)
	}
	if empty != nil {
		t.Fatalf("expected nil assignments for empty input, got %#v", empty)
	}

	if _, err := parseIndexAssignments("missing-value"); err == nil {
		t.Fatal("expected malformed assignments to fail")
	}
}

func TestParseIndexListSortsAndTrims(t *testing.T) {
	t.Parallel()

	got := parseIndexList(" zeta , alpha ,, beta ")
	want := []string{"alpha", "beta", "zeta"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("expected sorted list %v, got %v", want, got)
	}
}

func TestFormatRelatedRepoDefaultsSortsValues(t *testing.T) {
	t.Parallel()

	got := formatRelatedRepoDefaults([]model.RepoMetadataRelatedRepo{{RepoID: "z/repo", Relationship: "depends-on"}, {RepoID: "a/repo"}})
	if got != "a/repo,z/repo:depends-on" {
		t.Fatalf("expected sorted related repos, got %q", got)
	}
}

func TestIndexQuestionerUsesDefaultsAndParsers(t *testing.T) {
	t.Parallel()

	defaults := map[string]string{"team": "platform"}
	defaultList := []string{"docs/", "src/"}
	defaultRelated := []model.RepoMetadataRelatedRepo{{RepoID: "acme/docs", Relationship: "documents"}}

	var prompts bytes.Buffer
	q := newIndexQuestioner(strings.NewReader("\n\n\n"), &prompts)

	assignments, err := q.askAssignments("Labels", defaults)
	if err != nil {
		t.Fatalf("ask assignments with defaults: %v", err)
	}
	assignments["team"] = "changed"
	if defaults["team"] != "platform" {
		t.Fatalf("expected assignments defaults to be cloned, got %#v", defaults)
	}

	list, err := q.askList("Authoritative", defaultList)
	if err != nil {
		t.Fatalf("ask list with defaults: %v", err)
	}
	list[0] = "changed"
	if defaultList[0] != "docs/" {
		t.Fatalf("expected list defaults to be copied, got %v", defaultList)
	}

	related, err := q.askRelatedRepos("Related", defaultRelated)
	if err != nil {
		t.Fatalf("ask related repos with defaults: %v", err)
	}
	related[0].RepoID = "changed"
	if defaultRelated[0].RepoID != "acme/docs" {
		t.Fatalf("expected related defaults to be copied, got %#v", defaultRelated)
	}

	out := prompts.String()
	for _, want := range []string{
		"Labels [team=platform]: ",
		"Authoritative [docs/,src/]: ",
		"Related [acme/docs:documents]: ",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected prompt %q in %q", want, out)
		}
	}

	q = newIndexQuestioner(strings.NewReader("zeta=last, alpha=first\n zeta , alpha \nz/repo:depends-on, a/repo\n"), &bytes.Buffer{})
	assignments, err = q.askAssignments("Labels", nil)
	if err != nil {
		t.Fatalf("ask assignments parse: %v", err)
	}
	if assignments["alpha"] != "first" || assignments["zeta"] != "last" {
		t.Fatalf("unexpected parsed assignments: %#v", assignments)
	}

	list, err = q.askList("Authoritative", nil)
	if err != nil {
		t.Fatalf("ask list parse: %v", err)
	}
	if strings.Join(list, ",") != "alpha,zeta" {
		t.Fatalf("unexpected parsed list: %v", list)
	}

	related, err = q.askRelatedRepos("Related", nil)
	if err != nil {
		t.Fatalf("ask related parse: %v", err)
	}
	if len(related) != 2 || related[0].RepoID != "a/repo" || related[1].Relationship != "depends-on" {
		t.Fatalf("unexpected parsed related repos: %#v", related)
	}
}

func TestGuessRepoMetadataDefaultsDetectsRepoStructure(t *testing.T) {
	t.Parallel()

	repoPath := filepath.Join(t.TempDir(), "repo-name_here")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatalf("mkdir repo root: %v", err)
	}
	for _, dir := range []string{"docs", "src", "generated", "vendor"} {
		if err := os.MkdirAll(filepath.Join(repoPath, dir), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(repoPath, "README.md"), []byte("# repo\n"), 0o644); err != nil {
		t.Fatalf("write readme: %v", err)
	}

	got := guessRepoMetadataDefaults(registry.Entry{RepoID: "github.com/acme/repo-name", Path: repoPath}, nil)
	if got.Name != "Repo Name Here" {
		t.Fatalf("expected guessed name, got %#v", got)
	}
	if got.RepoID != "github.com/acme/repo-name" {
		t.Fatalf("expected repo id to carry through, got %#v", got)
	}
	if got.Entrypoints["readme"] != "README.md" {
		t.Fatalf("expected readme entrypoint, got %#v", got.Entrypoints)
	}
	if strings.Join(got.Paths.Authoritative, ",") != "docs/,src/" {
		t.Fatalf("expected authoritative defaults, got %v", got.Paths.Authoritative)
	}
	if strings.Join(got.Paths.LowValue, ",") != "generated/,vendor/" {
		t.Fatalf("expected low-value defaults, got %v", got.Paths.LowValue)
	}
	if fallbackMetadataPath(repoPath, "") != filepath.Join(repoPath, repometa.PreferredFilename) {
		t.Fatalf("expected preferred fallback path, got %q", fallbackMetadataPath(repoPath, ""))
	}
	if humanizeRepoName("repo-name_here") != "Repo Name Here" {
		t.Fatalf("expected humanized repo name, got %q", humanizeRepoName("repo-name_here"))
	}
}

func TestGuessRepoMetadataDefaultsClonesExistingMetadata(t *testing.T) {
	t.Parallel()

	existing := &model.RepoMetadata{
		Name:        "Existing",
		RepoID:      "github.com/acme/repo",
		Labels:      map[string]string{"team": "platform"},
		Entrypoints: map[string]string{"readme": "README.md"},
		Paths: model.RepoMetadataPaths{
			Authoritative: []string{"docs/"},
			LowValue:      []string{"generated/"},
		},
		Provides:     []string{"api"},
		RelatedRepos: []model.RepoMetadataRelatedRepo{{RepoID: "acme/docs", Relationship: "documents"}},
	}

	got := guessRepoMetadataDefaults(registry.Entry{RepoID: existing.RepoID, Path: t.TempDir()}, existing)
	got.Labels["team"] = "changed"
	got.Entrypoints["readme"] = "HACKED.md"
	got.Paths.Authoritative[0] = "src/"
	got.Paths.LowValue[0] = "dist/"
	got.Provides[0] = "worker"
	got.RelatedRepos[0].RepoID = "acme/other"

	if existing.Labels["team"] != "platform" {
		t.Fatalf("expected labels clone, got %#v", existing.Labels)
	}
	if existing.Entrypoints["readme"] != "README.md" {
		t.Fatalf("expected entrypoints clone, got %#v", existing.Entrypoints)
	}
	if existing.Paths.Authoritative[0] != "docs/" || existing.Paths.LowValue[0] != "generated/" {
		t.Fatalf("expected paths clone, got %#v", existing.Paths)
	}
	if existing.Provides[0] != "api" {
		t.Fatalf("expected provides clone, got %#v", existing.Provides)
	}
	if existing.RelatedRepos[0].RepoID != "acme/docs" {
		t.Fatalf("expected related repos slice clone, got %#v", existing.RelatedRepos)
	}
}

func TestUnifiedDiffEmptyWhenIdentical(t *testing.T) {
	t.Parallel()
	content := []byte("name: Repo\nrepoID: acme/repo\n")
	got, err := unifiedDiff(content, content, "/repo/.repokeeper-repo.yaml")
	if err != nil {
		t.Fatalf("unified diff: %v", err)
	}
	if got != "" {
		t.Fatalf("expected empty diff for identical content, got %q", got)
	}
}

func TestUnifiedDiffReportsChanges(t *testing.T) {
	t.Parallel()
	current := []byte("name: Old Name\nrepoID: acme/repo\n")
	proposed := []byte("name: New Name\nrepoID: acme/repo\n")
	got, err := unifiedDiff(current, proposed, "/repo/.repokeeper-repo.yaml")
	if err != nil {
		t.Fatalf("unified diff: %v", err)
	}
	for _, want := range []string{"(current)", "(proposed)", "-name: Old Name", "+name: New Name"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected diff to contain %q, got:\n%s", want, got)
		}
	}
}

func TestWriteMetadataPreviewNewFile(t *testing.T) {
	t.Parallel()
	proposed, err := repometa.Render(&model.RepoMetadata{Name: "Repo", RepoID: "acme/repo"})
	if err != nil {
		t.Fatalf("render proposal: %v", err)
	}
	var out bytes.Buffer
	target := filepath.Join(t.TempDir(), repometa.PreferredFilename)
	if err := writeMetadataPreview(&out, target, proposed, repometa.ErrNotFound); err != nil {
		t.Fatalf("write preview: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "# Repo metadata preview") {
		t.Fatalf("expected full preview header, got:\n%s", got)
	}
	if !strings.Contains(got, string(proposed)) {
		t.Fatalf("expected full proposed file in preview, got:\n%s", got)
	}
}

func TestWriteMetadataPreviewUnchanged(t *testing.T) {
	t.Parallel()
	proposed, err := repometa.Render(&model.RepoMetadata{Name: "Repo", RepoID: "acme/repo"})
	if err != nil {
		t.Fatalf("render proposal: %v", err)
	}
	target := filepath.Join(t.TempDir(), repometa.PreferredFilename)
	if err := os.WriteFile(target, proposed, 0o644); err != nil {
		t.Fatalf("seed existing file: %v", err)
	}
	var out bytes.Buffer
	if err := writeMetadataPreview(&out, target, proposed, nil); err != nil {
		t.Fatalf("write preview: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "# Repo metadata unchanged") {
		t.Fatalf("expected unchanged note, got:\n%s", got)
	}
	if strings.Contains(got, "@@") {
		t.Fatalf("did not expect a diff body for unchanged content, got:\n%s", got)
	}
}

func TestWriteMetadataPreviewShowsDiff(t *testing.T) {
	t.Parallel()
	current, err := repometa.Render(&model.RepoMetadata{Name: "Old Name", RepoID: "acme/repo"})
	if err != nil {
		t.Fatalf("render current: %v", err)
	}
	proposed, err := repometa.Render(&model.RepoMetadata{Name: "New Name", RepoID: "acme/repo"})
	if err != nil {
		t.Fatalf("render proposal: %v", err)
	}
	target := filepath.Join(t.TempDir(), repometa.PreferredFilename)
	if err := os.WriteFile(target, current, 0o644); err != nil {
		t.Fatalf("seed existing file: %v", err)
	}
	var out bytes.Buffer
	if err := writeMetadataPreview(&out, target, proposed, nil); err != nil {
		t.Fatalf("write preview: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "# Repo metadata diff") {
		t.Fatalf("expected diff header, got:\n%s", got)
	}
	for _, want := range []string{"-name: Old Name", "+name: New Name"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected diff to contain %q, got:\n%s", want, got)
		}
	}
}

func TestWriteMetadataPreviewDiffsUnparseableExisting(t *testing.T) {
	t.Parallel()
	proposed, err := repometa.Render(&model.RepoMetadata{Name: "Repo", RepoID: "acme/repo"})
	if err != nil {
		t.Fatalf("render proposal: %v", err)
	}
	target := filepath.Join(t.TempDir(), repometa.PreferredFilename)
	// Existing on-disk file that is present but not valid metadata.
	if err := os.WriteFile(target, []byte("name: [unterminated\n"), 0o644); err != nil {
		t.Fatalf("seed existing file: %v", err)
	}
	var out bytes.Buffer
	loadErr := errors.New("parse .repokeeper-repo.yaml: yaml: bad indentation")
	if err := writeMetadataPreview(&out, target, proposed, loadErr); err != nil {
		t.Fatalf("write preview: %v", err)
	}
	got := out.String()
	for _, want := range []string{"# Repo metadata diff", "could not be parsed", "+name: Repo"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected diff of unparseable existing file to contain %q, got:\n%s", want, got)
		}
	}
}

func TestRegistryRepoIDResolver(t *testing.T) {
	t.Parallel()
	if registryRepoIDResolver(nil) != nil {
		t.Fatal("expected a nil registry to yield a nil resolver so the check is skipped")
	}
	resolve := registryRepoIDResolver(&registry.Registry{Entries: []registry.Entry{
		{RepoID: "github.com/org/present", Status: registry.StatusPresent},
		{RepoID: "github.com/org/gone", Status: registry.StatusMissing},
	}})
	for id, want := range map[string]bool{
		"github.com/org/present": true,
		"github.com/org/gone":    true, // a missing checkout is still a known repo
		"github.com/Org/present": false,
		"github.com/org/absent":  false,
	} {
		if got := resolve(id); got != want {
			t.Fatalf("resolve(%q) = %v, want %v", id, got, want)
		}
	}
}

const (
	indexFixtureRepoID  = "github.com/org/repo-index"
	indexKnownRelated   = "github.com/org/known"
	indexDanglingRelate = "github.com/org/typo"
	indexDanglingNotice = `warning: related_repos: repo_id "github.com/org/typo" is not in the local registry`
)

// setupIndexRelatedReposFixture tracks a repo whose existing metadata lists one
// related repo that is in the registry and one that is not.
func setupIndexRelatedReposFixture(t *testing.T) (repoPath string, cleanup func()) {
	t.Helper()
	tmp := t.TempDir()
	repoPath = filepath.Join(tmp, "repo-index")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	if _, err := repometa.Save(repoPath, &model.RepoMetadata{
		Name:   "Repo Index",
		RepoID: indexFixtureRepoID,
		RelatedRepos: []model.RepoMetadataRelatedRepo{
			{RepoID: indexKnownRelated, Relationship: "depends-on"},
			{RepoID: indexDanglingRelate, Relationship: "documents"},
		},
	}, false); err != nil {
		t.Fatalf("seed repo metadata: %v", err)
	}
	cfgPath := filepath.Join(tmp, ".repokeeper.yaml")
	cfg := config.DefaultConfig()
	cfg.Registry = &registry.Registry{Entries: []registry.Entry{
		{RepoID: indexFixtureRepoID, Path: repoPath, Status: registry.StatusPresent, LastSeen: time.Now(), Labels: map[string]string{"team": "platform"}},
		{RepoID: indexKnownRelated, Path: filepath.Join(tmp, "known"), Status: registry.StatusMissing, LastSeen: time.Now()},
	}}
	if err := config.Save(&cfg, cfgPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	cfgCleanup := withTestConfig(t, cfgPath)
	yesCleanup := withAssumeYes(t, true)
	return repoPath, func() {
		yesCleanup()
		cfgCleanup()
	}
}

// runIndexForTest runs `index <repo>` with the given flags and returns stdout,
// stderr, the run error and the resulting exit code. It holds the shared
// command-state lock because it toggles the root --quiet flag.
func runIndexForTest(t *testing.T, write, force, quiet bool, stdin string) (stdout, stderr string, exitCode int, err error) {
	t.Helper()
	commandTestStateMu.Lock()
	defer commandTestStateMu.Unlock()

	prevQuiet, _ := rootCmd.PersistentFlags().GetBool("quiet")
	defer func() {
		_ = rootCmd.PersistentFlags().Set("quiet", boolToFlag(prevQuiet))
		_ = indexCmd.Flags().Set("write", "false")
		_ = indexCmd.Flags().Set("force", "false")
		indexCmd.SetOut(os.Stdout)
		indexCmd.SetErr(os.Stderr)
		indexCmd.SetIn(os.Stdin)
	}()
	_ = rootCmd.PersistentFlags().Set("quiet", boolToFlag(quiet))
	_ = indexCmd.Flags().Set("write", boolToFlag(write))
	_ = indexCmd.Flags().Set("force", boolToFlag(force))
	// Another index test may leave this set; promoted labels would change the
	// proposal away from the fixture's existing metadata.
	_ = indexCmd.Flags().Set("promote-local-labels", "false")

	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}
	indexCmd.SetOut(out)
	indexCmd.SetErr(errOut)
	indexCmd.SetIn(strings.NewReader(stdin))
	state := runtimeStateFor(indexCmd)
	state.exitCode = 0

	err = indexCmd.RunE(indexCmd, []string{indexFixtureRepoID})
	return out.String(), errOut.String(), state.exitCode, err
}

func TestIndexRunEPreviewWarnsOnDanglingRelatedRepo(t *testing.T) {
	_, cleanup := setupIndexRelatedReposFixture(t)
	defer cleanup()

	stdout, stderr, exitCode, err := runIndexForTest(t, false, false, false, "")
	if err != nil {
		t.Fatalf("a dangling related repo must not fail the preview: %v", err)
	}
	if !strings.Contains(stderr, indexDanglingNotice) {
		t.Fatalf("expected dangling repo_id warning on stderr, got %q", stderr)
	}
	if strings.Contains(stderr, indexKnownRelated) {
		t.Fatalf("did not expect a warning for a related repo in the registry, got %q", stderr)
	}
	if strings.Contains(stdout, "warning:") {
		t.Fatalf("warnings must not reach stdout, got %q", stdout)
	}
	if !strings.Contains(stdout, "# Repo metadata unchanged") {
		t.Fatalf("expected the preview on stdout, got %q", stdout)
	}
	if exitCode != 0 {
		t.Fatalf("expected a dangling related repo not to raise the exit code, got %d", exitCode)
	}
}

func TestIndexRunEWriteDoesNotBlockOnDanglingRelatedRepo(t *testing.T) {
	repoPath, cleanup := setupIndexRelatedReposFixture(t)
	defer cleanup()

	stdout, stderr, exitCode, err := runIndexForTest(t, true, true, false, "")
	if err != nil {
		t.Fatalf("a dangling related repo must not block --write: %v", err)
	}
	if !strings.Contains(stderr, indexDanglingNotice) {
		t.Fatalf("expected dangling repo_id warning on stderr, got %q", stderr)
	}
	if !strings.Contains(stdout, "wrote repo metadata for "+indexFixtureRepoID) {
		t.Fatalf("expected write confirmation on stdout, got %q", stdout)
	}
	if exitCode != 0 {
		t.Fatalf("expected a successful write to exit 0, got %d", exitCode)
	}
	_, written, err := repometa.Load(repoPath)
	if err != nil {
		t.Fatalf("load written metadata: %v", err)
	}
	if len(written.RelatedRepos) != 2 {
		t.Fatalf("expected the dangling related repo to be kept, got %#v", written.RelatedRepos)
	}
}

func TestIndexRunEQuietSuppressesRelatedRepoWarnings(t *testing.T) {
	_, cleanup := setupIndexRelatedReposFixture(t)
	defer cleanup()

	_, stderr, _, err := runIndexForTest(t, false, false, true, "")
	if err != nil {
		t.Fatalf("quiet preview failed: %v", err)
	}
	if strings.Contains(stderr, "warning:") {
		t.Fatalf("expected --quiet to suppress warnings, got %q", stderr)
	}
}

func TestIndexRunERejectsInvalidProposalBeforeConfirming(t *testing.T) {
	_, cleanup := setupIndexRelatedReposFixture(t)
	defer cleanup()
	yesCleanup := withAssumeYes(t, false)
	defer yesCleanup()

	// Accept every default except entrypoints, which escape the repo root; the
	// trailing "y" would confirm the write if validation let it get that far.
	stdin := "\n\n\nreadme=../README.md\n\n\n\n\ny\n"
	stdout, stderr, _, err := runIndexForTest(t, true, true, false, stdin)
	if err == nil || !strings.Contains(err.Error(), "invalid repo metadata proposal") || !strings.Contains(err.Error(), "must stay within the repository root") {
		t.Fatalf("expected the invalid proposal to be rejected, got %v", err)
	}
	if !strings.Contains(stdout, "# Repo metadata diff") {
		t.Fatalf("expected the preview to be shown before the error, got %q", stdout)
	}
	if strings.Contains(stderr, "Write repo metadata") {
		t.Fatalf("expected no write confirmation prompt for an invalid proposal, got %q", stderr)
	}
}

func TestIndexReposRunELabelsRelatedRepoWarningsByRepo(t *testing.T) {
	_, cleanup := setupIndexRelatedReposFixture(t)
	defer cleanup()

	commandTestStateMu.Lock()
	defer commandTestStateMu.Unlock()
	prevPromote, _ := indexReposCmd.Flags().GetBool("promote-local-labels")
	prevLocalSelector, _ := indexReposCmd.Flags().GetString("local-selector")
	prevCtx := indexReposCmd.Context()
	defer func() {
		_ = indexReposCmd.Flags().Set("promote-local-labels", boolToFlag(prevPromote))
		_ = indexReposCmd.Flags().Set("local-selector", prevLocalSelector)
		indexReposCmd.SetOut(os.Stdout)
		indexReposCmd.SetErr(os.Stderr)
		indexReposCmd.SetContext(prevCtx)
	}()
	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}
	indexReposCmd.SetOut(out)
	indexReposCmd.SetErr(errOut)
	indexReposCmd.SetContext(context.Background())
	_ = indexReposCmd.Flags().Set("write", "false")
	_ = indexReposCmd.Flags().Set("promote-local-labels", "true")
	_ = indexReposCmd.Flags().Set("local-selector", "team=platform")

	if err := indexReposCmd.RunE(indexReposCmd, nil); err != nil {
		t.Fatalf("bulk index preview failed: %v", err)
	}
	want := `warning: ` + indexFixtureRepoID + `: related_repos: repo_id "github.com/org/typo" is not in the local registry`
	if !strings.Contains(errOut.String(), want) {
		t.Fatalf("expected %q on stderr, got %q", want, errOut.String())
	}
	if strings.Contains(out.String(), "warning:") {
		t.Fatalf("warnings must not reach stdout, got %q", out.String())
	}
}
