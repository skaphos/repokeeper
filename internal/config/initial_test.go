// SPDX-License-Identifier: MIT
package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/skaphos/repokeeper/v2/internal/registry"
)

func TestParseIgnoredPaths(t *testing.T) {
	root := t.TempDir()
	abs := filepath.Join(t.TempDir(), "elsewhere")

	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "empty", raw: "", want: nil},
		{name: "only separators and blanks", raw: " , ,, ", want: nil},
		{name: "relative resolves against root", raw: "team/old", want: []string{filepath.Join(root, "team", "old")}},
		{name: "trims whitespace", raw: "  a ,\tb  ", want: []string{filepath.Join(root, "a"), filepath.Join(root, "b")}},
		{name: "absolute kept and cleaned", raw: abs + string(filepath.Separator) + "." + string(filepath.Separator), want: []string{abs}},
		{name: "dot-dot collapsed", raw: strings.Join([]string{"a", "..", "b"}, string(filepath.Separator)), want: []string{filepath.Join(root, "b")}},
		{name: "duplicates removed keeping first order", raw: "b,a,b," + filepath.Join(root, "a"), want: []string{filepath.Join(root, "b"), filepath.Join(root, "a")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseIgnoredPaths(tc.raw, root)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("ParseIgnoredPaths(%q) = %#v, want %#v", tc.raw, got, tc.want)
			}
		})
	}
}

// Scan matches ignored paths case-sensitively (CleanNormalize) on every OS, so
// dedupe must not fold case: on Windows folding "Repo,repo" would keep only
// "Repo" and lose the spelling discovery reports for a directory named "repo".
func TestParseIgnoredPathsKeepsCaseVariants(t *testing.T) {
	root := t.TempDir()
	got, err := ParseIgnoredPaths("Repo,repo,Repo", root)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{filepath.Join(root, "Repo"), filepath.Join(root, "repo")}
	if !slices.Equal(got, want) {
		t.Fatalf("ParseIgnoredPaths = %#v, want %#v", got, want)
	}
}

// A relative root (init with a relative --config resolves the root to ".")
// must still produce absolute entries, because discovery reports absolute
// paths built from filepath.Abs of the scan root.
func TestParseIgnoredPathsRelativeRootIsMadeAbsolute(t *testing.T) {
	t.Chdir(t.TempDir())
	cwd, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseIgnoredPaths("old", ".")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{filepath.Join(cwd, "old")}
	if !slices.Equal(got, want) || !filepath.IsAbs(got[0]) {
		t.Fatalf("ParseIgnoredPaths = %#v, want %#v", got, want)
	}
}

// symlinkedRoot returns (link, real) where link is a symlink to the real
// directory, skipping the test where symlinks cannot be created (for example
// unprivileged Windows).
func symlinkedRoot(t *testing.T) (string, string) {
	t.Helper()
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	return link, resolved
}

// When the root's final component is a symlink, discovery walks the resolved
// target, so entries under the link must be written under the target.
func TestParseIgnoredPathsSymlinkedRootUsesWalkedTarget(t *testing.T) {
	link, resolved := symlinkedRoot(t)
	outside := filepath.Join(t.TempDir(), "other")
	got, err := ParseIgnoredPaths("repo,"+filepath.Join(link, "abs-repo")+","+outside, link)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{filepath.Join(resolved, "repo"), filepath.Join(resolved, "abs-repo"), outside}
	if !slices.Equal(got, want) {
		t.Fatalf("ParseIgnoredPaths = %#v, want %#v", got, want)
	}
}

func TestSaveInitialExampleUsesWalkedRoot(t *testing.T) {
	link, resolved := symlinkedRoot(t)
	cfg := initialTestConfig()
	cfgPath := filepath.Join(link, LocalConfigFilename)
	if err := SaveInitial(&cfg, cfgPath); err != nil {
		t.Fatalf("save initial: %v", err)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "#     - "+filepath.Join(resolved, "archived-repo")+"\n") {
		t.Fatalf("expected example under the walked root %q:\n%s", resolved, data)
	}
}

func TestParseIgnoredPathsRejectsGlobs(t *testing.T) {
	_, err := ParseIgnoredPaths("ok,**/vendor/**", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "use exclude") {
		t.Fatalf("expected glob rejection, got %v", err)
	}
}

// stripComments drops full-line YAML comments so annotated output can be
// compared with the plain marshaled document.
func stripComments(data []byte) string {
	var kept []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

func initialTestConfig() Config {
	cfg := DefaultConfig()
	cfg.Registry = &registry.Registry{Entries: []registry.Entry{{RepoID: "github.com/org/a", Path: "/work/a", Status: registry.StatusPresent}}}
	return cfg
}

func TestSaveInitialWithoutIgnoredPathsAddsCommentedExample(t *testing.T) {
	dir := t.TempDir()
	plainPath := filepath.Join(dir, "plain.yaml")
	initialPath := filepath.Join(dir, LocalConfigFilename)
	cfg := initialTestConfig()
	if err := Save(&cfg, plainPath); err != nil {
		t.Fatalf("save plain: %v", err)
	}
	if err := SaveInitial(&cfg, initialPath); err != nil {
		t.Fatalf("save initial: %v", err)
	}
	plain, err := os.ReadFile(plainPath)
	if err != nil {
		t.Fatal(err)
	}
	annotated, err := os.ReadFile(initialPath)
	if err != nil {
		t.Fatal(err)
	}

	text := string(annotated)
	for _, want := range []string{
		"# ignored_paths:\n",
		"#     - " + filepath.Join(dir, "archived-repo") + "\n",
		"**/vendor/**",
		"**/node_modules/**",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected annotated config to contain %q:\n%s", want, text)
		}
	}
	// The guide sits right after the exclude list, where ignored_paths belongs.
	if strings.Index(text, "# ignored_paths:") < strings.Index(text, "exclude:") ||
		strings.Index(text, "# ignored_paths:") > strings.Index(text, "registry:") {
		t.Fatalf("expected guide between exclude and registry:\n%s", text)
	}
	if got := stripComments(annotated); got != string(plain) {
		t.Fatalf("annotation changed non-comment content:\n--- plain\n%s\n--- annotated\n%s", plain, got)
	}

	loaded, err := Load(initialPath)
	if err != nil {
		t.Fatalf("load annotated config: %v", err)
	}
	if len(loaded.IgnoredPaths) != 0 {
		t.Fatalf("expected no ignored paths, got %#v", loaded.IgnoredPaths)
	}
	if len(loaded.Registry.Entries) != 1 || loaded.Exclude[0] != "**/node_modules/**" {
		t.Fatalf("annotated config did not round-trip: %#v", loaded)
	}
}

func TestSaveInitialWithIgnoredPathsRoundTrips(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, LocalConfigFilename)
	cfg := initialTestConfig()
	cfg.IgnoredPaths = []string{filepath.Join(dir, "old"), filepath.Join(dir, "archive", "legacy")}
	if err := SaveInitial(&cfg, cfgPath); err != nil {
		t.Fatalf("save initial: %v", err)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	guide := strings.Index(text, "# ignored_paths: repositories")
	key := strings.Index(text, "\nignored_paths:\n")
	if guide < 0 || key < 0 || guide > key {
		t.Fatalf("expected guide comment directly above ignored_paths:\n%s", text)
	}
	if strings.Contains(text, "# Example:") {
		t.Fatalf("expected no commented example when paths are set:\n%s", text)
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !slices.Equal(loaded.IgnoredPaths, cfg.IgnoredPaths) {
		t.Fatalf("ignored paths = %#v, want %#v", loaded.IgnoredPaths, cfg.IgnoredPaths)
	}
}

func TestAnnotateIgnoredPathsFallbacks(t *testing.T) {
	if _, err := annotateIgnoredPaths([]byte("- a\n"), t.TempDir()); err == nil {
		t.Fatal("expected error for non-mapping document")
	}
	if _, err := annotateIgnoredPaths([]byte("a: [\n"), t.TempDir()); err == nil {
		t.Fatal("expected error for invalid YAML")
	}
	out, err := annotateIgnoredPaths([]byte("kind: x\n"), t.TempDir())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(string(out), "# ignored_paths:") {
		t.Fatalf("expected guide as a foot comment when exclude is absent:\n%s", out)
	}
}
