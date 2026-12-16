// SPDX-License-Identifier: MIT
package registry_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/skaphos/repokeeper/v2/internal/model"
	"github.com/skaphos/repokeeper/v2/internal/registry"
)

var _ = Describe("Registry", func() {
	It("saves and loads registry", func() {
		dir := GinkgoT().TempDir()
		path := filepath.Join(dir, "registry.yaml")
		reg := &registry.Registry{
			UpdatedAt: time.Now(),
			Entries: []registry.Entry{
				{RepoID: "repo1", Path: filepath.Join(dir, "repo1"), LastSeen: time.Now(), Status: registry.StatusPresent},
			},
		}
		Expect(registry.Save(reg, path)).To(Succeed())
		loaded, err := registry.Load(path)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Entries).To(HaveLen(1))
	})

	It("saves and loads repo metadata snapshot cache fields", func() {
		dir := GinkgoT().TempDir()
		path := filepath.Join(dir, "registry.yaml")
		reg := &registry.Registry{Entries: []registry.Entry{{
			RepoID:                  "repo1",
			Path:                    filepath.Join(dir, "repo1"),
			Status:                  registry.StatusPresent,
			RepoMetadataFile:        filepath.Join(dir, "repo1", ".repokeeper-repo.yaml"),
			RepoMetadataFingerprint: "file:/repo:1:2",
			RepoMetadataError:       "",
			RepoMetadata:            &model.RepoMetadata{Name: "Repo One", Labels: map[string]string{"team": "platform"}},
		}}}
		Expect(registry.Save(reg, path)).To(Succeed())
		loaded, err := registry.Load(path)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Entries).To(HaveLen(1))
		Expect(loaded.Entries[0].RepoMetadataFile).To(Equal(reg.Entries[0].RepoMetadataFile))
		Expect(loaded.Entries[0].RepoMetadataFingerprint).To(Equal("file:/repo:1:2"))
		Expect(loaded.Entries[0].RepoMetadata).NotTo(BeNil())
		Expect(loaded.Entries[0].RepoMetadata.Name).To(Equal("Repo One"))
		Expect(loaded.Entries[0].RepoMetadata.Labels).To(HaveKeyWithValue("team", "platform"))
	})

	It("upserts entries for the same checkout identity", func() {
		reg := &registry.Registry{}
		reg.Upsert(registry.Entry{RepoID: "repo1", Path: "/worktrees/primary", Status: registry.StatusPresent})
		reg.Upsert(registry.Entry{RepoID: "repo1", CheckoutID: "primary", Path: "/alternate/primary", Status: registry.StatusPresent})
		Expect(reg.Entries).To(HaveLen(1))
		Expect(reg.Entries[0].CheckoutID).To(Equal("primary"))
		Expect(reg.Entries[0].Path).To(Equal("/alternate/primary"))
	})

	It("preserves type and branch when not provided on upsert", func() {
		reg := &registry.Registry{}
		reg.Upsert(registry.Entry{
			RepoID: "repo1",
			Path:   "/a",
			Type:   "mirror",
			Branch: "main",
			Status: registry.StatusPresent,
		})
		reg.Upsert(registry.Entry{
			RepoID: "repo1",
			Path:   "/a",
			Status: registry.StatusPresent,
		})
		Expect(reg.Entries).To(HaveLen(1))
		Expect(reg.Entries[0].Type).To(Equal("mirror"))
		Expect(reg.Entries[0].Branch).To(Equal("main"))
	})

	It("preserves labels and annotations when not provided on upsert", func() {
		reg := &registry.Registry{}
		reg.Upsert(registry.Entry{
			RepoID:      "repo1",
			Path:        "/a",
			Labels:      map[string]string{"team": "platform"},
			Annotations: map[string]string{"owner": "sre"},
			Status:      registry.StatusPresent,
		})
		reg.Upsert(registry.Entry{
			RepoID: "repo1",
			Path:   "/a",
			Status: registry.StatusPresent,
		})
		Expect(reg.Entries).To(HaveLen(1))
		Expect(reg.Entries[0].Labels).To(HaveKeyWithValue("team", "platform"))
		Expect(reg.Entries[0].Annotations).To(HaveKeyWithValue("owner", "sre"))
	})

	It("validates paths and marks missing", func() {
		dir := GinkgoT().TempDir()
		existing := filepath.Join(dir, "exists")
		Expect(os.MkdirAll(existing, 0o755)).To(Succeed())
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "repo1", Path: existing},
				{RepoID: "repo2", Path: filepath.Join(dir, "missing")},
			},
		}
		Expect(reg.ValidatePaths()).To(Succeed())
		Expect(reg.Entries[0].Status).To(Equal(registry.StatusPresent))
		Expect(reg.Entries[1].Status).To(Equal(registry.StatusMissing))
	})

	It("prunes stale missing entries", func() {
		old := time.Now().Add(-48 * time.Hour)
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "old", Status: registry.StatusMissing, LastSeen: old},
				{RepoID: "new", Status: registry.StatusMissing, LastSeen: time.Now()},
			},
		}
		pruned := reg.PruneStale(24 * time.Hour)
		Expect(pruned).To(Equal(1))
		Expect(reg.Entries).To(HaveLen(1))
		Expect(reg.Entries[0].RepoID).To(Equal("new"))
	})

	It("finds entries by repo ID", func() {
		reg := &registry.Registry{Entries: []registry.Entry{{RepoID: "repo1"}}}
		entry := reg.FindByRepoID("repo1")
		Expect(entry).NotTo(BeNil())
		Expect(entry.RepoID).To(Equal("repo1"))
	})

	It("returns nil when repo ID not found", func() {
		reg := &registry.Registry{Entries: []registry.Entry{{RepoID: "repo1"}}}
		entry := reg.FindByRepoID("nonexistent")
		Expect(entry).To(BeNil())
	})

	It("finds entry by exact path and repo ID match", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "repo1", Path: "/path/a"},
				{RepoID: "repo1", Path: "/path/b"},
			},
		}
		entry := reg.FindEntry("repo1", "/path/b")
		Expect(entry).NotTo(BeNil())
		Expect(entry.Path).To(Equal("/path/b"))
	})

	It("falls back to repoID-only match when path doesn't match", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "repo1", Path: "/path/a"},
			},
		}
		entry := reg.FindEntry("repo1", "/path/nonexistent")
		Expect(entry).NotTo(BeNil())
		Expect(entry.Path).To(Equal("/path/a"))
	})

	It("returns nil when entry not found by FindEntry", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "repo1", Path: "/path/a"},
			},
		}
		entry := reg.FindEntry("nonexistent", "/path/elsewhere")
		Expect(entry).To(BeNil())
	})

	It("returns correct index for exact path and repo ID match", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "repo1", Path: "/path/a"},
				{RepoID: "repo1", Path: "/path/b"},
				{RepoID: "repo2", Path: "/path/c"},
			},
		}
		idx := reg.FindEntryIndex("repo1", "/path/b")
		Expect(idx).To(Equal(1))
	})

	It("falls back to repoID-only match when path doesn't match in FindEntryIndex", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "repo1", Path: "/path/a"},
				{RepoID: "repo2", Path: "/path/b"},
			},
		}
		idx := reg.FindEntryIndex("repo1", "/path/nonexistent")
		Expect(idx).To(Equal(0))
	})

	It("binds a checkout to its same-path entry when the repo ID changed", func() {
		// A remote URL change alters the live repo ID; the path still
		// identifies the checkout (#361).
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "host/old", Path: "/path/a"},
			},
		}
		Expect(reg.FindEntryIndex("host/new", "/path/a")).To(Equal(0))
	})

	It("prefers a same-path entry over a repoID-only match elsewhere", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "host/new", Path: "/path/other"},
				{RepoID: "host/old", Path: "/path/a"},
			},
		}
		Expect(reg.FindEntryIndex("host/new", "/path/a")).To(Equal(1))
	})

	It("prefers an exact repo ID and path match over a path-only match", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "host/old", Path: "/path/a"},
				{RepoID: "host/new", Path: "/path/a"},
			},
		}
		Expect(reg.FindEntryIndex("host/new", "/path/a")).To(Equal(1))
	})

	It("matches paths the way Upsert does", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "host/old", Path: "/path/a/"},
			},
		}
		Expect(reg.FindEntryIndex("host/new", "/path/a")).To(Equal(0))
	})

	It("finds a checkout by path but never by repo ID alone", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "repo1", Path: "/path/dev"},
				{RepoID: "host/old", Path: "/path/a/"},
			},
		}
		Expect(reg.FindCheckout("repo1", "/path/prod")).To(BeNil())
		Expect(reg.FindCheckout("repo1", "/path/dev")).To(BeIdenticalTo(&reg.Entries[0]))
		Expect(reg.FindCheckout("host/new", "/path/a")).To(BeIdenticalTo(&reg.Entries[1]))

		var nilReg *registry.Registry
		Expect(nilReg.FindCheckout("repo1", "/path/dev")).To(BeNil())
	})

	It("rebinds a repo ID and keeps a checkout ID that stays unique", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "host/old", CheckoutID: "repo", Path: "/a/repo"},
			},
		}
		Expect(reg.RebindRepoID(0, "host/new")).To(BeTrue())
		Expect(reg.Entries[0].RepoID).To(Equal("host/new"))
		Expect(reg.Entries[0].CheckoutID).To(Equal("repo"))
	})

	It("reallocates a checkout ID that would collide under the new repo ID", func() {
		// Two same-basename checkouts of different repos both hold "repo";
		// pointing one at the other's remote must not merge their identities.
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "host/new", CheckoutID: "repo", Path: "/a/repo"},
				{RepoID: "host/old", CheckoutID: "repo", Path: "/b/repo"},
			},
		}
		Expect(reg.RebindRepoID(1, "host/new")).To(BeTrue())
		Expect(reg.Entries[1].RepoID).To(Equal("host/new"))
		Expect(reg.Entries[1].CheckoutID).NotTo(Equal("repo"))
		Expect(reg.Entries[1].CheckoutID).To(HavePrefix("repo-"))
		Expect(reg.Entries[0].CheckoutID).To(Equal("repo"))

		// A later scan of each checkout must update its own entry only.
		reg.Upsert(registry.Entry{RepoID: "host/new", Path: "/a/repo", RemoteURL: "a"})
		reg.Upsert(registry.Entry{RepoID: "host/new", Path: "/b/repo", RemoteURL: "b"})
		Expect(reg.Entries).To(HaveLen(2))
		Expect(reg.Entries[0].Path).To(Equal("/a/repo"))
		Expect(reg.Entries[0].RemoteURL).To(Equal("a"))
		Expect(reg.Entries[1].Path).To(Equal("/b/repo"))
		Expect(reg.Entries[1].RemoteURL).To(Equal("b"))
	})

	// An inline config registry is unmarshalled without Load's normalization,
	// so its checkout IDs may be padded or absent.
	It("detects a rebind collision with a padded checkout ID", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "host/new", CheckoutID: " repo ", Path: "/a/repo"},
				{RepoID: "host/old", CheckoutID: "repo", Path: "/b/repo"},
			},
		}
		Expect(reg.RebindRepoID(1, "host/new")).To(BeTrue())
		Expect(strings.TrimSpace(reg.Entries[0].CheckoutID)).To(Equal("repo"))
		Expect(reg.Entries[1].CheckoutID).NotTo(Equal("repo"))
	})

	It("detects a rebind collision with legacy entries that have no checkout ID", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "host/new", Path: "/a/repo"},
				{RepoID: "host/old", Path: "/b/repo"},
			},
		}
		Expect(reg.RebindRepoID(1, "host/new")).To(BeTrue())
		Expect(reg.Entries[0].CheckoutID).NotTo(BeEmpty())
		Expect(reg.Entries[1].CheckoutID).NotTo(BeEmpty())
		Expect(reg.Entries[1].CheckoutID).NotTo(Equal(reg.Entries[0].CheckoutID))
	})

	It("ignores a rebind with an invalid index or empty repo ID", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{{RepoID: "host/old", CheckoutID: "repo", Path: "/a/repo"}},
		}
		Expect(reg.RebindRepoID(5, "host/new")).To(BeFalse())
		Expect(reg.RebindRepoID(0, "  ")).To(BeFalse())
		Expect(reg.Entries[0].RepoID).To(Equal("host/old"))
	})

	It("returns -1 when entry not found by FindEntryIndex", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "repo1", Path: "/path/a"},
			},
		}
		idx := reg.FindEntryIndex("nonexistent", "/path/elsewhere")
		Expect(idx).To(Equal(-1))
	})

	It("returns error when saving nil registry", func() {
		dir := GinkgoT().TempDir()
		path := filepath.Join(dir, "registry.yaml")
		err := registry.Save(nil, path)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("registry is nil"))
	})

	It("returns 0 when pruning with zero duration", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "old", Status: registry.StatusMissing, LastSeen: time.Now().Add(-48 * time.Hour)},
			},
		}
		pruned := reg.PruneStale(0)
		Expect(pruned).To(Equal(0))
		Expect(reg.Entries).To(HaveLen(1))
	})

	It("returns 0 when pruning with negative duration", func() {
		reg := &registry.Registry{
			Entries: []registry.Entry{
				{RepoID: "old", Status: registry.StatusMissing, LastSeen: time.Now().Add(-48 * time.Hour)},
			},
		}
		pruned := reg.PruneStale(-1 * time.Hour)
		Expect(pruned).To(Equal(0))
		Expect(reg.Entries).To(HaveLen(1))
	})
})

func TestFindEntriesByRepoID(t *testing.T) {
	g := NewWithT(t)
	reg := &registry.Registry{}

	reg.Upsert(registry.Entry{RepoID: "github.com/acme/repo", Path: "/worktrees/primary", Status: registry.StatusPresent})
	reg.Upsert(registry.Entry{RepoID: "github.com/acme/repo", CheckoutID: "primary", Path: "/another-root/primary", Status: registry.StatusPresent})

	g.Expect(reg.Entries).To(HaveLen(1), "same checkout identity should update the existing entry")
	g.Expect(reg.Entries[0].CheckoutID).To(Equal("primary"), "default checkout identity should be derived from path basename")
	g.Expect(reg.Entries[0].Path).To(Equal("/another-root/primary"), "same checkout updates keep the latest path")
	g.Expect(reg.FindByRepoID("github.com/acme/repo")).NotTo(BeNil())
	g.Expect(reg.FindByRepoID("github.com/acme/repo").Path).To(Equal("/another-root/primary"), "repo_id lookup should still return the updated entry")
	g.Expect(reg.FindEntry("github.com/acme/repo", "/worktrees/primary")).NotTo(BeNil())
	g.Expect(reg.FindEntry("github.com/acme/repo", "/worktrees/primary").Path).To(Equal("/another-root/primary"), "path miss should continue to fall back to repo_id when only one checkout exists")
}

func TestUpsertAllowsDuplicateRepoIDWithDistinctCheckoutID(t *testing.T) {
	g := NewWithT(t)
	reg := &registry.Registry{}

	reg.Upsert(registry.Entry{RepoID: "github.com/acme/repo", Path: "/worktrees/primary", Status: registry.StatusPresent})
	reg.Upsert(registry.Entry{RepoID: "github.com/acme/repo", Path: "/worktrees/secondary", Status: registry.StatusPresent})

	g.Expect(reg.Entries).To(HaveLen(2), "future checkout-aware upsert should keep both entries when checkout_id differs even if repo_id matches")
	g.Expect(reg.Entries).To(ContainElements(
		SatisfyAll(
			HaveField("Path", "/worktrees/primary"),
			HaveField("CheckoutID", "primary"),
		),
		SatisfyAll(
			HaveField("Path", "/worktrees/secondary"),
			HaveField("CheckoutID", "secondary"),
		),
	), "distinct checkout_id values should prevent repo_id-only collapse")
}

func TestUpsertCollapsesDuplicatePathAcrossRepoIDs(t *testing.T) {
	g := NewWithT(t)
	reg := &registry.Registry{}

	reg.Upsert(registry.Entry{
		RepoID:      "github.com/acme/old-repo",
		Path:        "/worktrees/shared",
		Status:      registry.StatusPresent,
		Labels:      map[string]string{"team": "platform"},
		Annotations: map[string]string{"owner": "sre"},
		RepoMetadata: &model.RepoMetadata{
			Name:   "Shared Repo",
			Labels: map[string]string{"scope": "shared"},
		},
	})
	reg.Upsert(registry.Entry{
		RepoID:    "github.com/acme/new-repo",
		Path:      "/worktrees/shared",
		RemoteURL: "git@github.com:acme/new-repo.git",
		Status:    registry.StatusPresent,
	})

	g.Expect(reg.Entries).To(HaveLen(1))
	g.Expect(reg.Entries[0].RepoID).To(Equal("github.com/acme/new-repo"))
	g.Expect(reg.Entries[0].Path).To(Equal("/worktrees/shared"))
	g.Expect(reg.Entries[0].Labels).To(HaveKeyWithValue("team", "platform"))
	g.Expect(reg.Entries[0].Annotations).To(HaveKeyWithValue("owner", "sre"))
	g.Expect(reg.Entries[0].RepoMetadata).NotTo(BeNil())
	g.Expect(reg.Entries[0].RepoMetadata.Name).To(Equal("Shared Repo"))
}

func TestUpsertRemovesLegacyDuplicatePathEntries(t *testing.T) {
	g := NewWithT(t)
	reg := &registry.Registry{
		Entries: []registry.Entry{
			{RepoID: "github.com/acme/one", Path: "/worktrees/shared", Status: registry.StatusPresent},
			{RepoID: "github.com/acme/two", Path: "/worktrees/shared", Status: registry.StatusPresent, Labels: map[string]string{"team": "platform"}},
		},
	}

	reg.Upsert(registry.Entry{RepoID: "github.com/acme/canonical", Path: "/worktrees/shared", Status: registry.StatusPresent})

	g.Expect(reg.Entries).To(HaveLen(1))
	g.Expect(reg.Entries[0].RepoID).To(Equal("github.com/acme/canonical"))
	g.Expect(reg.Entries[0].Labels).To(HaveKeyWithValue("team", "platform"))
}

func TestLegacyEntryBackfillsCheckoutID(t *testing.T) {
	g := NewWithT(t)
	reg := &registry.Registry{
		Entries: []registry.Entry{
			{RepoID: "github.com/acme/repo", Path: "/worktrees/legacy-one", Status: registry.StatusPresent},
			{RepoID: "github.com/acme/repo", Path: "/worktrees/legacy-two", Status: registry.StatusPresent},
		},
	}

	reg.Upsert(registry.Entry{RepoID: "github.com/acme/repo", Path: "/worktrees/legacy-two", Status: registry.StatusPresent})

	g.Expect(reg.Entries).To(HaveLen(2), "legacy entries without checkout_id should be backfilled during migration so existing duplicate checkouts remain distinct")
	g.Expect(reg.FindEntry("github.com/acme/repo", "/worktrees/legacy-one")).NotTo(BeNil())
	g.Expect(reg.FindEntry("github.com/acme/repo", "/worktrees/legacy-one").Path).To(Equal("/worktrees/legacy-one"), "after checkout_id backfill, path-specific lookup should not fall back across legacy entries")
}

func TestLegacySameBasenameCheckoutsKeepTheirMetadata(t *testing.T) {
	t.Parallel()
	for _, loadFirst := range []bool{false, true} {
		for _, reservedID := range []string{"", "proj", "custom-checkout", " proj ", " custom-checkout "} {
			name := "upsert/" + reservedID
			if loadFirst {
				name = "load/" + reservedID
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				g := NewWithT(t)
				root := t.TempDir()
				reg := &registry.Registry{Entries: []registry.Entry{
					{RepoID: "repo", CheckoutID: "   ", Path: filepath.Join(root, "missing", "proj"), Status: registry.StatusMissing,
						Labels: map[string]string{"env": "prod"}, Annotations: map[string]string{"owner": "primary"}},
					{RepoID: "repo", Path: filepath.Join(root, "present", "proj"), Status: registry.StatusPresent,
						Labels: map[string]string{"env": "dev"}, Annotations: map[string]string{"owner": "secondary"}},
				}}
				if reservedID != "" {
					// A later explicit entry must reserve its ID before any legacy
					// entries are assigned IDs, regardless of registry ordering.
					reg.Entries = append(reg.Entries, registry.Entry{
						RepoID: "repo", CheckoutID: reservedID, Path: filepath.Join(root, "reserved", "proj"),
						Status: registry.StatusMissing, Labels: map[string]string{"env": "reserved"},
					})
				}
				original := append([]registry.Entry(nil), reg.Entries...)
				reload := func() {
					t.Helper()
					path := filepath.Join(root, "registry.yaml")
					g.Expect(registry.Save(reg, path)).To(Succeed())
					var err error
					reg, err = registry.Load(path)
					g.Expect(err).NotTo(HaveOccurred())
				}
				if loadFirst {
					reload()
				}
				idsByPath := make(map[string]string)
				for range 2 {
					reg.Upsert(registry.Entry{RepoID: "repo", Path: original[1].Path, Status: registry.StatusPresent})
					g.Expect(reg.Entries).To(HaveLen(len(original)))
					used := make(map[string]bool)
					for _, want := range original {
						entry := reg.FindEntry("repo", want.Path)
						g.Expect(entry).NotTo(BeNil())
						g.Expect(entry.CheckoutID).NotTo(BeEmpty())
						g.Expect(entry.CheckoutID).To(Equal(strings.TrimSpace(entry.CheckoutID)))
						g.Expect(used[entry.CheckoutID]).To(BeFalse(), "checkout IDs must be unique within a repo")
						used[entry.CheckoutID] = true
						if id, ok := idsByPath[want.Path]; ok {
							g.Expect(entry.CheckoutID).To(Equal(id), "save/load and rescanning must preserve assigned IDs")
						}
						idsByPath[want.Path] = entry.CheckoutID
						want.CheckoutID = strings.TrimSpace(want.CheckoutID)
						if want.CheckoutID == "" {
							want.CheckoutID = entry.CheckoutID
						}
						g.Expect(*entry).To(Equal(want), "migration may only trim or fill missing checkout IDs")
					}
					reload()
				}
			})
		}
	}
}

func TestFindEntriesByRepoIDReturnsAllCheckoutMatches(t *testing.T) {
	g := NewWithT(t)
	reg := &registry.Registry{}

	reg.Upsert(registry.Entry{RepoID: "github.com/acme/repo", Path: "/worktrees/primary", Status: registry.StatusPresent})
	reg.Upsert(registry.Entry{RepoID: "github.com/acme/repo", Path: "/worktrees/secondary", Status: registry.StatusPresent})
	reg.Upsert(registry.Entry{RepoID: "github.com/acme/other", Path: "/worktrees/other", Status: registry.StatusPresent})

	entries := reg.FindEntriesByRepoID("github.com/acme/repo")
	g.Expect(entries).To(HaveLen(2))
	g.Expect(entries).To(ContainElements(
		SatisfyAll(
			HaveField("Path", "/worktrees/primary"),
			HaveField("CheckoutID", "primary"),
		),
		SatisfyAll(
			HaveField("Path", "/worktrees/secondary"),
			HaveField("CheckoutID", "secondary"),
		),
	))
	g.Expect(reg.FindEntriesByRepoID("github.com/acme/missing")).To(BeNil())
}

func TestFindByRepoIDAndCheckoutIDBackfillsLegacyEntries(t *testing.T) {
	g := NewWithT(t)
	// A legacy registry on disk omits checkout_id entirely. Loading it must
	// backfill checkout_id eagerly so subsequent lookups stay read-only.
	dir := t.TempDir()
	path := filepath.Join(dir, "registry.yaml")
	legacy := "repos:\n" +
		"  - repo_id: github.com/acme/repo\n" +
		"    path: /worktrees/primary\n" +
		"    status: present\n" +
		"  - repo_id: github.com/acme/repo\n" +
		"    path: /worktrees/secondary\n" +
		"    status: present\n"
	g.Expect(os.WriteFile(path, []byte(legacy), 0o644)).To(Succeed())

	reg, err := registry.Load(path)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(reg.Entries).To(HaveLen(2))
	g.Expect(reg.Entries[0].CheckoutID).To(Equal("primary"), "load should backfill checkout_id")
	g.Expect(reg.Entries[1].CheckoutID).To(Equal("secondary"))

	primary := reg.FindByRepoIDAndCheckoutID("github.com/acme/repo", "primary")
	g.Expect(primary).NotTo(BeNil())
	g.Expect(primary.Path).To(Equal("/worktrees/primary"))
	g.Expect(primary.CheckoutID).To(Equal("primary"))

	secondary := reg.FindByRepoIDAndCheckoutID("github.com/acme/repo", "secondary")
	g.Expect(secondary).NotTo(BeNil())
	g.Expect(secondary.Path).To(Equal("/worktrees/secondary"))
	g.Expect(secondary.CheckoutID).To(Equal("secondary"))

	g.Expect(reg.FindByRepoIDAndCheckoutID("github.com/acme/repo", "missing")).To(BeNil())
}

// TestUpsertKeepsCoexistingSameBasenameCheckouts covers the collision bug: two
// live checkouts of one repo whose directories share a basename (e.g.
// work/proj and scratch/proj) must not overwrite each other.
func TestUpsertKeepsCoexistingSameBasenameCheckouts(t *testing.T) {
	g := NewWithT(t)
	root := t.TempDir()
	workProj := filepath.Join(root, "work", "proj")
	scratchProj := filepath.Join(root, "scratch", "proj")
	g.Expect(os.MkdirAll(workProj, 0o755)).To(Succeed())
	g.Expect(os.MkdirAll(scratchProj, 0o755)).To(Succeed())

	reg := &registry.Registry{}
	reg.Upsert(registry.Entry{RepoID: "github.com/acme/proj", Path: workProj, Status: registry.StatusPresent})
	reg.Upsert(registry.Entry{RepoID: "github.com/acme/proj", Path: scratchProj, Status: registry.StatusPresent})

	g.Expect(reg.Entries).To(HaveLen(2), "coexisting same-basename checkouts must both survive")

	work := reg.FindEntry("github.com/acme/proj", workProj)
	g.Expect(work).NotTo(BeNil())
	g.Expect(work.Path).To(Equal(workProj))
	g.Expect(work.Status).NotTo(Equal(registry.StatusMoved), "a coexisting checkout must not be mis-marked as moved")

	scratch := reg.FindEntry("github.com/acme/proj", scratchProj)
	g.Expect(scratch).NotTo(BeNil())
	g.Expect(scratch.Path).To(Equal(scratchProj))

	// The two entries must carry distinct checkout identities.
	g.Expect(work.CheckoutID).NotTo(Equal(scratch.CheckoutID))
}

// An explicit identity can carry a checkout across a move; path absence alone
// must never transfer its identity or metadata to another checkout.
func TestUpsertReHomesMovedCheckout(t *testing.T) {
	g := NewWithT(t)
	root := t.TempDir()
	newPath := filepath.Join(root, "moved", "proj")
	g.Expect(os.MkdirAll(newPath, 0o755)).To(Succeed())
	oldPath := filepath.Join(root, "gone", "proj") // never created on disk

	reg := &registry.Registry{}
	reg.Upsert(registry.Entry{RepoID: "github.com/acme/proj", Path: oldPath, Status: registry.StatusPresent})
	reg.Upsert(registry.Entry{RepoID: "github.com/acme/proj", CheckoutID: "proj", Path: newPath, Status: registry.StatusPresent})

	g.Expect(reg.Entries).To(HaveLen(1), "a move must re-home the single entry")
	g.Expect(reg.Entries[0].Path).To(Equal(newPath))
	g.Expect(reg.Entries[0].Status).To(Equal(registry.StatusMoved))
}

func TestUpsertMatchesPaddedStoredCheckoutIDForMove(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	root := t.TempDir()
	oldPath := filepath.Join(root, "old", "proj")
	newPath := filepath.Join(root, "new", "proj")
	reg := &registry.Registry{Entries: []registry.Entry{{
		RepoID: "repo", CheckoutID: " \tcustom-checkout\n", Path: oldPath, Status: registry.StatusMissing,
		Labels: map[string]string{"env": "prod"}, Annotations: map[string]string{"owner": "primary"},
	}}}
	want := reg.Entries[0]
	want.CheckoutID = "custom-checkout"
	want.Path = newPath
	want.Status = registry.StatusMoved
	reg.Upsert(registry.Entry{RepoID: "repo", CheckoutID: "custom-checkout", Path: newPath})
	g.Expect(reg.Entries).To(Equal([]registry.Entry{want}))
}

func TestUpsertReservesMissingCheckoutIdentity(t *testing.T) {
	t.Parallel()
	for _, incomingExists := range []bool{false, true} {
		name := "missing incoming path"
		if incomingExists {
			name = "present incoming path"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			root := t.TempDir()
			oldPath := filepath.Join(root, "absent", "proj")
			newPath := filepath.Join(root, "new", "proj")
			if incomingExists {
				g.Expect(os.MkdirAll(newPath, 0o755)).To(Succeed())
			}
			reg := &registry.Registry{Entries: []registry.Entry{{
				RepoID: "repo", CheckoutID: "proj", Path: oldPath, Status: registry.StatusMissing,
				Labels:       map[string]string{"env": "prod"},
				Annotations:  map[string]string{"owner": "primary"},
				RepoMetadata: &model.RepoMetadata{Name: "Primary"},
			}}}
			original := reg.Entries[0]
			reg.Upsert(registry.Entry{RepoID: "repo", Path: newPath})
			g.Expect(reg.Entries).To(HaveLen(2))
			g.Expect(*reg.FindEntry("repo", oldPath)).To(Equal(original))
			added := reg.FindEntry("repo", newPath)
			g.Expect(added).NotTo(BeNil())
			g.Expect(added.CheckoutID).NotTo(Equal(original.CheckoutID))
			g.Expect(added.Labels).To(BeEmpty())
			g.Expect(added.Annotations).To(BeEmpty())
			g.Expect(added.RepoMetadata).To(BeNil())
		})
	}
}

func TestUpsertPreservesKnownPathIdentity(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	root := t.TempDir()
	knownPath := filepath.Join(root, "scratch", "proj")
	g.Expect(os.MkdirAll(knownPath, 0o755)).To(Succeed())
	reg := &registry.Registry{Entries: []registry.Entry{
		{RepoID: "repo", CheckoutID: "proj", Path: filepath.Join(root, "absent", "proj"), Status: registry.StatusMissing},
		{RepoID: "repo", CheckoutID: "custom-checkout", Path: knownPath, Labels: map[string]string{"env": "dev"}},
	}}
	reg.Upsert(registry.Entry{RepoID: "repo", Path: knownPath})
	g.Expect(reg.Entries).To(HaveLen(2))
	known := reg.FindEntry("repo", knownPath)
	g.Expect(known).NotTo(BeNil())
	g.Expect(known.CheckoutID).To(Equal("custom-checkout"))
	g.Expect(known.Labels).To(Equal(map[string]string{"env": "dev"}))
	g.Expect(known.Status).To(Equal(registry.StatusPresent))
}

func TestUpsertAvoidsReservedPathHashIdentity(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	root := t.TempDir()
	newPath := filepath.Join(root, "new", "proj")
	reg := &registry.Registry{Entries: []registry.Entry{{
		RepoID: "repo", CheckoutID: "proj", Path: filepath.Join(root, "old", "proj"),
	}}}
	reg.Upsert(registry.Entry{RepoID: "repo", Path: newPath})
	hashedID := reg.FindEntry("repo", newPath).CheckoutID
	// Simulate an explicit ID occupying the generated hash at another path.
	reg.Entries[1].Path = filepath.Join(root, "reserved", "proj")
	reg.Entries[1].Labels = map[string]string{"env": "prod"}
	reserved := reg.Entries[1]
	reg.Upsert(registry.Entry{RepoID: "repo", Path: newPath})
	g.Expect(reg.Entries).To(HaveLen(3))
	g.Expect(*reg.FindEntry("repo", reserved.Path)).To(Equal(reserved))
	added := reg.FindEntry("repo", newPath)
	g.Expect(added.CheckoutID).NotTo(BeElementOf("proj", hashedID))
	g.Expect(added.Labels).To(BeEmpty())
	newID := added.CheckoutID
	reg.Upsert(registry.Entry{RepoID: "repo", Path: newPath})
	g.Expect(reg.Entries).To(HaveLen(3))
	g.Expect(reg.FindEntry("repo", newPath).CheckoutID).To(Equal(newID))
}

// TestLookupsDoNotMutateEntries guards finding #1: lookups must be read-only so
// they are safe to call concurrently. Legacy entries (empty checkout_id) that
// are read via a lookup must not have their stored field rewritten.
func TestLookupsDoNotMutateEntries(t *testing.T) {
	g := NewWithT(t)
	reg := &registry.Registry{
		Entries: []registry.Entry{
			{RepoID: "github.com/acme/repo", Path: "/worktrees/primary", Status: registry.StatusPresent},
		},
	}

	_ = reg.FindEntry("github.com/acme/repo", "/worktrees/primary")
	_ = reg.FindEntryIndex("github.com/acme/repo", "/worktrees/primary")
	_ = reg.FindByRepoID("github.com/acme/repo")
	_ = reg.FindByRepoIDAndCheckoutID("github.com/acme/repo", "primary")
	_ = reg.FindEntriesByRepoID("github.com/acme/repo")

	g.Expect(reg.Entries[0].CheckoutID).To(BeEmpty(), "read-only lookups must not mutate the stored entry")
}

func metadataSnapshotEntry(checkoutID, path string) registry.Entry {
	return registry.Entry{
		RepoID:                  "github.com/acme/repo",
		CheckoutID:              checkoutID,
		Path:                    path,
		Type:                    "mirror",
		Branch:                  "release",
		Status:                  registry.StatusPresent,
		Labels:                  map[string]string{"env": "prod"},
		Annotations:             map[string]string{"owner": "sre"},
		RepoMetadataFile:        path + "/.repokeeper-repo.yaml",
		RepoMetadataFingerprint: "saved-fingerprint",
		RepoMetadata:            &model.RepoMetadata{Name: "Saved"},
	}
}

func TestUpsertWithoutMetadataKeepsSavedSnapshot(t *testing.T) {
	t.Parallel()
	valid := metadataSnapshotEntry("custom", "/worktrees/repo")
	invalid := metadataSnapshotEntry("custom", "/worktrees/repo")
	invalid.RepoMetadata = nil
	invalid.RepoMetadataError = "invalid metadata"

	for name, saved := range map[string]registry.Entry{"valid": valid, "invalid": invalid} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			reg := &registry.Registry{Entries: []registry.Entry{saved}}

			// The shape `add` and CloneAndRegister build: metadata not inspected.
			reg.Upsert(registry.Entry{
				RepoID:    saved.RepoID,
				Path:      saved.Path,
				RemoteURL: "git@github.com:acme/repo.git",
				Status:    registry.StatusPresent,
			})

			want := saved
			want.RemoteURL = "git@github.com:acme/repo.git"
			g.Expect(reg.Entries).To(Equal([]registry.Entry{want}))
		})
	}
}

func TestUpsertNeverMixesMetadataSnapshots(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	saved := metadataSnapshotEntry("custom", "/worktrees/repo")
	reg := &registry.Registry{Entries: []registry.Entry{saved}}

	reg.Upsert(registry.Entry{
		RepoID:                  saved.RepoID,
		Path:                    saved.Path,
		RepoMetadataFile:        saved.RepoMetadataFile,
		RepoMetadataFingerprint: "new-fingerprint",
		RepoMetadataError:       "invalid metadata",
	})

	g.Expect(reg.Entries).To(HaveLen(1))
	g.Expect(reg.Entries[0].RepoMetadata).To(BeNil(), "old contents must not be paired with a new fingerprint")
	g.Expect(reg.Entries[0].RepoMetadataFingerprint).To(Equal("new-fingerprint"))
}

func TestUpsertWithRepoMetadataReplacesSnapshotAsUnit(t *testing.T) {
	t.Parallel()
	path := "/worktrees/repo"
	duplicate := metadataSnapshotEntry("other", path)
	duplicate.RepoID = "github.com/acme/renamed"
	sibling := metadataSnapshotEntry("sibling", "/worktrees/sibling")

	for name, incoming := range map[string]registry.Entry{
		"absent": {},
		"invalid": {
			RepoMetadataFile:        path + "/.repokeeper-repo.yaml",
			RepoMetadataFingerprint: "new-fingerprint",
			RepoMetadataError:       "invalid metadata",
		},
		"valid": {
			RepoMetadataFile:        path + "/.repokeeper-repo.yaml",
			RepoMetadataFingerprint: "new-fingerprint",
			RepoMetadata:            &model.RepoMetadata{Name: "Fresh"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			saved := metadataSnapshotEntry("custom", path)
			saved.RepoMetadataError = "saved error"
			// The duplicate shares the path, so collapsing it must not bring
			// its snapshot back either.
			reg := &registry.Registry{Entries: []registry.Entry{saved, duplicate, sibling}}

			entry := incoming
			entry.RepoID = saved.RepoID
			entry.Path = path
			entry.Status = registry.StatusPresent
			reg.UpsertWithRepoMetadata(entry)

			want := entry
			want.CheckoutID = saved.CheckoutID
			want.Type = saved.Type
			want.Branch = saved.Branch
			want.Labels = saved.Labels
			want.Annotations = saved.Annotations
			g.Expect(reg.Entries).To(ConsistOf(want, sibling))
		})
	}

	t.Run("new entry", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		reg := &registry.Registry{Entries: []registry.Entry{sibling}}
		fresh := metadataSnapshotEntry("custom", path)
		reg.UpsertWithRepoMetadata(fresh)
		g.Expect(reg.Entries).To(Equal([]registry.Entry{sibling, fresh}))
	})
}
