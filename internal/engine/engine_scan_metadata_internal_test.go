// SPDX-License-Identifier: MIT
package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/skaphos/repokeeper/v2/internal/config"
	"github.com/skaphos/repokeeper/v2/internal/model"
	"github.com/skaphos/repokeeper/v2/internal/registry"
	"github.com/skaphos/repokeeper/v2/internal/repometa"
	"github.com/skaphos/repokeeper/v2/internal/vcs"
)

const (
	scanMetadataValid     = "apiVersion: repokeeper/v1\nkind: RepoMetadata\nname: First\nlabels:\n  role: tooling\n"
	scanMetadataRewritten = "apiVersion: repokeeper/v1\nkind: RepoMetadata\nname: Rewritten\nlabels:\n  role: service\n"
	scanMetadataInvalid   = "apiVersion: repokeeper/v1\nkind: RepoMetadata\nentrypoints:\n  readme: ../README.md\n"

	scanMetadataInvalidError = "must stay within the repository root"
)

// scanMetadataFixture scans a real checkout repeatedly. The registry is saved
// and reloaded around every scan, so assertions see what the next command
// would load rather than only in-memory state.
type scanMetadataFixture struct {
	t            *testing.T
	root         string
	repo         string
	registryPath string
}

func newScanMetadataFixture(t *testing.T) *scanMetadataFixture {
	t.Helper()
	dir := t.TempDir()
	f := &scanMetadataFixture{
		t:            t,
		root:         filepath.Join(dir, "workspace"),
		registryPath: filepath.Join(dir, "registry.yaml"),
	}
	f.repo = f.initRepo("repo")
	if err := registry.Save(&registry.Registry{}, f.registryPath); err != nil {
		t.Fatalf("save registry: %v", err)
	}
	return f
}

func (f *scanMetadataFixture) initRepo(name string) string {
	f.t.Helper()
	repo := filepath.Join(f.root, name)
	for _, args := range [][]string{
		{"init", repo},
		{"-C", repo, "remote", "add", "origin", "git@github.com:example/repo.git"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			f.t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return repo
}

func (f *scanMetadataFixture) metadataPath() string {
	return filepath.Join(f.repo, repometa.PreferredFilename)
}

func (f *scanMetadataFixture) writeMetadata(content string) {
	f.t.Helper()
	if err := os.WriteFile(f.metadataPath(), []byte(content), 0o644); err != nil {
		f.t.Fatalf("write repo metadata: %v", err)
	}
}

func (f *scanMetadataFixture) removeMetadata() {
	f.t.Helper()
	if err := os.Remove(f.metadataPath()); err != nil {
		f.t.Fatalf("remove repo metadata: %v", err)
	}
}

func (f *scanMetadataFixture) load() *registry.Registry {
	f.t.Helper()
	reg, err := registry.Load(f.registryPath)
	if err != nil {
		f.t.Fatalf("load registry: %v", err)
	}
	return reg
}

// edit applies a change to the saved entry of the fixture's checkout.
func (f *scanMetadataFixture) edit(change func(*registry.Entry)) {
	f.t.Helper()
	reg := f.load()
	entry := reg.FindCheckout("github.com/example/repo", f.repo)
	if entry == nil {
		f.t.Fatalf("no registry entry for %s: %+v", f.repo, reg.Entries)
	}
	change(entry)
	if err := registry.Save(reg, f.registryPath); err != nil {
		f.t.Fatalf("save registry: %v", err)
	}
}

func (f *scanMetadataFixture) scan() registry.Entry {
	f.t.Helper()
	return f.scanWith(vcs.NewGitAdapter(nil))
}

// scanWith scans the workspace and returns the saved entry of the fixture's
// checkout.
func (f *scanMetadataFixture) scanWith(adapter vcs.Adapter) registry.Entry {
	f.t.Helper()
	reg := f.load()
	eng := New(&config.Config{}, reg, adapter, nil, nil, nil)
	if _, err := eng.Scan(context.Background(), ScanOptions{Roots: []string{f.root}}); err != nil {
		f.t.Fatalf("scan: %v", err)
	}
	if err := registry.Save(reg, f.registryPath); err != nil {
		f.t.Fatalf("save registry: %v", err)
	}
	return f.savedEntry(f.repo)
}

func (f *scanMetadataFixture) savedEntry(path string) registry.Entry {
	f.t.Helper()
	reg := f.load()
	entry := reg.FindCheckout("github.com/example/repo", path)
	if entry == nil {
		f.t.Fatalf("no registry entry for %s: %+v", path, reg.Entries)
	}
	return *entry
}

func assertScanMetadataAbsent(t *testing.T, entry registry.Entry) {
	t.Helper()
	if entry.RepoMetadataFile != "" || entry.RepoMetadataError != "" || entry.RepoMetadataFingerprint != "" || entry.RepoMetadata != nil {
		t.Fatalf("expected no saved metadata, got file=%q error=%q fingerprint=%q metadata=%+v",
			entry.RepoMetadataFile, entry.RepoMetadataError, entry.RepoMetadataFingerprint, entry.RepoMetadata)
	}
}

func assertScanMetadataValid(t *testing.T, entry registry.Entry, path, name string) {
	t.Helper()
	if entry.RepoMetadataError != "" {
		t.Fatalf("expected no saved metadata error, got %q", entry.RepoMetadataError)
	}
	if entry.RepoMetadata == nil || entry.RepoMetadata.Name != name {
		t.Fatalf("expected saved metadata named %q, got %+v", name, entry.RepoMetadata)
	}
	if entry.RepoMetadataFile != path || entry.RepoMetadataFingerprint == "" {
		t.Fatalf("expected saved file %q with a fingerprint, got file=%q fingerprint=%q", path, entry.RepoMetadataFile, entry.RepoMetadataFingerprint)
	}
}

func assertScanMetadataInvalid(t *testing.T, entry registry.Entry, path string) {
	t.Helper()
	if !strings.Contains(entry.RepoMetadataError, scanMetadataInvalidError) {
		t.Fatalf("expected saved validation error, got %q", entry.RepoMetadataError)
	}
	if entry.RepoMetadata != nil {
		t.Fatalf("expected no saved metadata contents for an invalid file, got %+v", entry.RepoMetadata)
	}
	if entry.RepoMetadataFile != path || entry.RepoMetadataFingerprint == "" {
		t.Fatalf("expected saved file %q with a fingerprint, got file=%q fingerprint=%q", path, entry.RepoMetadataFile, entry.RepoMetadataFingerprint)
	}
}

func TestScanReplacesSavedRepoMetadata(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		before string
		// after is the new file content; empty deletes the file.
		after  string
		assert func(t *testing.T, entry registry.Entry, path string)
	}{
		{name: "invalid to valid", before: scanMetadataInvalid, after: scanMetadataRewritten, assert: func(t *testing.T, entry registry.Entry, path string) {
			assertScanMetadataValid(t, entry, path, "Rewritten")
		}},
		{name: "valid to invalid", before: scanMetadataValid, after: scanMetadataInvalid, assert: assertScanMetadataInvalid},
		{name: "valid to rewritten", before: scanMetadataValid, after: scanMetadataRewritten, assert: func(t *testing.T, entry registry.Entry, path string) {
			assertScanMetadataValid(t, entry, path, "Rewritten")
		}},
		{name: "valid to deleted", before: scanMetadataValid, assert: func(t *testing.T, entry registry.Entry, _ string) {
			assertScanMetadataAbsent(t, entry)
		}},
		{name: "invalid to deleted", before: scanMetadataInvalid, assert: func(t *testing.T, entry registry.Entry, _ string) {
			assertScanMetadataAbsent(t, entry)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newScanMetadataFixture(t)
			f.writeMetadata(tt.before)
			f.scan()
			labels := map[string]string{"env": "prod"}
			annotations := map[string]string{"owner": "sre"}
			f.edit(func(entry *registry.Entry) {
				entry.CheckoutID = "custom-checkout"
				entry.Type = "checkout"
				entry.Branch = "release"
				entry.Labels = labels
				entry.Annotations = annotations
			})

			if tt.after == "" {
				f.removeMetadata()
			} else {
				f.writeMetadata(tt.after)
			}

			// The second pass starts from the state the first one saved, so a
			// stale cached field cannot come back on a later scan.
			for pass := 1; pass <= 2; pass++ {
				entry := f.scan()
				tt.assert(t, entry, f.metadataPath())
				if entry.CheckoutID != "custom-checkout" || entry.Type != "checkout" || entry.Branch != "release" {
					t.Fatalf("pass %d: expected checkout id, type and branch preserved, got %+v", pass, entry)
				}
				if !reflect.DeepEqual(entry.Labels, labels) || !reflect.DeepEqual(entry.Annotations, annotations) {
					t.Fatalf("pass %d: expected labels and annotations preserved, got %+v", pass, entry)
				}
			}
		})
	}
}

// Registries written before scan replaced the snapshot as a unit can pair the
// old contents with the new file's error and fingerprint. The fingerprint
// matches, so the old contents must not be trusted as a cached valid result.
func TestScanRepairsHalfMergedRepoMetadata(t *testing.T) {
	t.Parallel()
	f := newScanMetadataFixture(t)
	f.writeMetadata(scanMetadataInvalid)
	f.scan()
	f.edit(func(entry *registry.Entry) {
		entry.RepoMetadata = &model.RepoMetadata{Name: "First"}
	})

	assertScanMetadataInvalid(t, f.scan(), f.metadataPath())
}

func TestScanReplacesMetadataOnlyForItsOwnCheckout(t *testing.T) {
	t.Parallel()
	f := newScanMetadataFixture(t)
	sibling := f.initRepo("sibling")
	f.writeMetadata(scanMetadataValid)
	siblingMetadata := filepath.Join(sibling, repometa.PreferredFilename)
	if err := os.WriteFile(siblingMetadata, []byte(scanMetadataRewritten), 0o644); err != nil {
		t.Fatalf("write sibling metadata: %v", err)
	}
	f.scan()
	f.removeMetadata()

	assertScanMetadataAbsent(t, f.scan())
	assertScanMetadataValid(t, f.savedEntry(sibling), siblingMetadata, "Rewritten")
}

func TestScanKeepsMetadataOfMissingCheckout(t *testing.T) {
	t.Parallel()
	f := newScanMetadataFixture(t)
	f.writeMetadata(scanMetadataValid)
	f.scan()
	away := filepath.Join(t.TempDir(), "away")
	if err := os.Rename(f.repo, away); err != nil {
		t.Fatalf("move checkout away: %v", err)
	}

	entry := f.scan()
	if entry.Status != registry.StatusMissing {
		t.Fatalf("expected missing checkout, got %q", entry.Status)
	}
	assertScanMetadataValid(t, entry, f.metadataPath(), "First")
}

// vanishingAdapter runs onNormalize during discovery, after the checkout was
// recognized but before scan reads its metadata.
type vanishingAdapter struct {
	vcs.Adapter
	onNormalize func()
}

func (a vanishingAdapter) NormalizeURL(raw string) string {
	a.onNormalize()
	return a.Adapter.NormalizeURL(raw)
}

func TestScanKeepsMetadataWhenCheckoutVanishesMidScan(t *testing.T) {
	t.Parallel()
	f := newScanMetadataFixture(t)
	f.writeMetadata(scanMetadataValid)
	f.scan()
	away := filepath.Join(t.TempDir(), "away")

	entry := f.scanWith(vanishingAdapter{Adapter: vcs.NewGitAdapter(nil), onNormalize: func() {
		if err := os.Rename(f.repo, away); err != nil {
			t.Errorf("move checkout away: %v", err)
		}
	}})
	assertScanMetadataValid(t, entry, f.metadataPath(), "First")
}

func makeUnreadable(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("file modes do not deny reads on Windows")
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if file, err := os.Open(path); err == nil {
		_ = file.Close()
		t.Skip("running with privileges that ignore file modes")
	}
}

func TestScanKeepsSavedMetadataWhenFileIsUnreadable(t *testing.T) {
	t.Parallel()
	f := newScanMetadataFixture(t)
	f.writeMetadata(scanMetadataValid)
	f.scan()
	// Change the content first so the fingerprint cannot hide the failed read.
	f.writeMetadata(scanMetadataRewritten)
	makeUnreadable(t, f.metadataPath())

	assertScanMetadataValid(t, f.scan(), f.metadataPath(), "First")

	if err := os.Chmod(f.metadataPath(), 0o644); err != nil {
		t.Fatalf("restore mode: %v", err)
	}
	assertScanMetadataValid(t, f.scan(), f.metadataPath(), "Rewritten")
}

func TestScanClearsReadErrorOnceFileIsReadable(t *testing.T) {
	t.Parallel()
	f := newScanMetadataFixture(t)
	f.writeMetadata(scanMetadataValid)
	makeUnreadable(t, f.metadataPath())

	if entry := f.scan(); !strings.Contains(entry.RepoMetadataError, "permission denied") {
		t.Fatalf("expected the read error to be saved when nothing else is known, got %q", entry.RepoMetadataError)
	}

	// Restoring the mode changes neither size nor mtime.
	if err := os.Chmod(f.metadataPath(), 0o644); err != nil {
		t.Fatalf("restore mode: %v", err)
	}
	assertScanMetadataValid(t, f.scan(), f.metadataPath(), "First")
}
