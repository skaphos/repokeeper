// SPDX-License-Identifier: MIT
// Package registry handles persistence and staleness detection for the
// per-machine repo registry.
package registry

import (
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/skaphos/repokeeper/v2/internal/model"
	"github.com/skaphos/repokeeper/v2/internal/pathutil"
	"go.yaml.in/yaml/v3"
)

// EntryStatus represents whether a registry entry's path is still valid.
type EntryStatus string

const (
	StatusPresent EntryStatus = "present"
	StatusMissing EntryStatus = "missing"
	StatusMoved   EntryStatus = "moved"
)

// Entry is a single repo entry in the registry.
type Entry struct {
	RepoID                  string              `yaml:"repo_id"`
	CheckoutID              string              `yaml:"checkout_id,omitempty"`
	Path                    string              `yaml:"path"`
	RemoteURL               string              `yaml:"remote_url"`
	Type                    string              `yaml:"type,omitempty"` // checkout | mirror
	Branch                  string              `yaml:"branch,omitempty"`
	Labels                  map[string]string   `yaml:"labels,omitempty"`
	Annotations             map[string]string   `yaml:"annotations,omitempty"`
	RepoMetadataFile        string              `yaml:"repo_metadata_file,omitempty"`
	RepoMetadataError       string              `yaml:"repo_metadata_error,omitempty"`
	RepoMetadataFingerprint string              `yaml:"repo_metadata_fingerprint,omitempty"`
	RepoMetadata            *model.RepoMetadata `yaml:"repo_metadata,omitempty"`
	LastSeen                time.Time           `yaml:"last_seen,omitempty"`
	Status                  EntryStatus         `yaml:"status"`
}

// Registry is the per-machine mapping of repo identities to local paths.
type Registry struct {
	UpdatedAt time.Time `yaml:"updated_at,omitempty"`
	Entries   []Entry   `yaml:"repos"`
}

// Load reads a registry file from the given path.
func Load(path string) (*Registry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var reg Registry
	if err := yaml.Unmarshal(data, &reg); err != nil {
		return nil, err
	}
	// Assign checkout_id eagerly at load time so lookups stay read-only and
	// therefore safe to call concurrently.
	reg.ensureCheckoutIDs()
	return &reg, nil
}

// Save writes the registry to the given path.
func Save(reg *Registry, path string) error {
	if reg == nil {
		return errors.New("registry is nil")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := yaml.Marshal(reg)
	if err != nil {
		return err
	}
	// Atomic write so a crash mid-write cannot destroy the sole-copy registry.
	return pathutil.WriteFileAtomic(path, data, 0o644)
}

// Upsert adds or updates an entry in the registry by repo_id + checkout_id.
// If the repo_id + checkout_id already exists, it updates path, last_seen, and status.
// If new, it appends the entry.
//
// Optional fields left empty keep their saved values. That includes the repo
// metadata snapshot, so a caller that did not inspect metadata cannot erase it.
// Use UpsertWithRepoMetadata to save the result of an inspection.
func (r *Registry) Upsert(entry Entry) {
	r.upsert(entry)
}

// UpsertWithRepoMetadata is Upsert for an entry whose repo metadata fields hold
// a fresh inspection result. They replace the saved snapshot as a unit, so
// empty fields clear it: no file, or no error, is a result too.
func (r *Registry) UpsertWithRepoMetadata(entry Entry) {
	// Keep these as two statements: upsert can replace r.Entries, and Go does
	// not specify whether r.Entries[r.upsert(entry)] reads the slice before or
	// after the call.
	i := r.upsert(entry)
	setRepoMetadataSnapshot(&r.Entries[i], entry)
}

// upsert implements Upsert and returns the index of the resulting entry.
func (r *Registry) upsert(entry Entry) int {
	// Backfill any legacy entries first so the loops below can compare
	// checkout_id fields directly without mutating during iteration.
	r.ensureCheckoutIDs()
	entry.CheckoutID = r.resolveCheckoutID(entry)

	for i := range r.Entries {
		if r.Entries[i].RepoID == entry.RepoID && r.Entries[i].CheckoutID == entry.CheckoutID {
			merged := mergeRegistryEntry(r.Entries[i], entry)
			if !sameRegistryPath(r.Entries[i].Path, entry.Path) {
				merged.Status = StatusMoved
			}
			r.Entries[i] = merged
			return r.collapseDuplicatePaths(i)
		}
	}

	for i := range r.Entries {
		if sameRegistryPath(r.Entries[i].Path, entry.Path) {
			r.Entries[i] = mergeRegistryEntry(r.Entries[i], entry)
			return r.collapseDuplicatePaths(i)
		}
	}
	if entry.Status == "" {
		entry.Status = StatusPresent
	}
	r.Entries = append(r.Entries, entry)
	return len(r.Entries) - 1
}

// ensureCheckoutIDs trims stored IDs and assigns an unused checkout_id to any
// entry that lacks one.
// It is called at load and upsert time so that read-only lookups never have to
// mutate the entry slice (which previously caused a data race when lookups ran
// concurrently from status-worker goroutines).
func (r *Registry) ensureCheckoutIDs() {
	if r == nil {
		return
	}
	// Normalize every reservation before allocating IDs so a padded explicit
	// ID later in the registry cannot collide with an earlier derived ID.
	for i := range r.Entries {
		r.Entries[i].CheckoutID = strings.TrimSpace(r.Entries[i].CheckoutID)
	}
	for i := range r.Entries {
		if r.Entries[i].CheckoutID == "" {
			// Use the same allocator as discovery so legacy same-basename
			// checkouts cannot acquire a shared identity during migration.
			r.Entries[i].CheckoutID = r.resolveCheckoutID(r.Entries[i])
		}
	}
}

// NormalizeCheckoutIDs gives every entry a stored checkout_id, exactly as Load
// does for a registry file: stored IDs are trimmed, and each legacy entry gets
// an unused ID from the same allocator, so two checkouts with the same
// directory name stay distinct. Call it on a registry decoded any other way,
// such as one embedded in the config file, before the registry is shared: it
// mutates entries so that later lookups can stay read-only.
func (r *Registry) NormalizeCheckoutIDs() {
	r.ensureCheckoutIDs()
}

// resolveCheckoutID determines the checkout_id for an incoming entry.
//
// An explicit checkout_id always wins and is stable across moves (this is what
// keeps genuine move-detection working for imported/cloned checkouts).
//
// Otherwise, a known path retains its identity. New paths get an unused ID:
// a missing checkout still owns its ID because an unavailable path is not
// evidence of a move. This also prevents metadata from migrating between
// checkouts when one volume is temporarily absent.
func (r *Registry) resolveCheckoutID(entry Entry) string {
	if id := strings.TrimSpace(entry.CheckoutID); id != "" {
		return id
	}
	base := defaultCheckoutIDFromPath(entry.Path)
	if base == "" {
		return ""
	}
	if r == nil {
		return base
	}
	used := make(map[string]bool)
	for i := range r.Entries {
		if r.Entries[i].RepoID != entry.RepoID {
			continue
		}
		if r.Entries[i].CheckoutID != "" && sameRegistryPath(r.Entries[i].Path, entry.Path) {
			return r.Entries[i].CheckoutID
		}
		used[r.Entries[i].CheckoutID] = true
	}
	if !used[base] {
		return base
	}
	// A path hash can collide with another hash or an explicitly assigned ID.
	// Keep all reserved identities intact in either case.
	prefix := base + "-" + shortPathHash(entry.Path)
	candidate := prefix
	for suffix := 2; used[candidate]; suffix++ {
		candidate = fmt.Sprintf("%s-%d", prefix, suffix)
	}
	return candidate
}

// EffectiveCheckoutID is the checkout_id lookups treat this entry as having:
// the stored ID, or for a legacy entry that never went through Load, Upsert or
// NormalizeCheckoutIDs the ID derived from its path. Registries from Load and
// config.Load (including one embedded in the config file) are normalized, so
// for them this is always the stored ID; the fallback covers registries built
// in code. It does not mutate the entry, so read paths stay race-free.
// Anything that advertises a checkout_id and anything that resolves one must
// both use it, or a reported ID may not resolve.
func (e Entry) EffectiveCheckoutID() string {
	return checkoutIDFromEntry(e)
}

func checkoutIDFromEntry(entry Entry) string {
	if entry.CheckoutID != "" {
		return entry.CheckoutID
	}
	return defaultCheckoutIDFromPath(entry.Path)
}

func defaultCheckoutIDFromPath(path string) string {
	if path == "" {
		return ""
	}
	base := filepath.Base(filepath.Clean(path))
	if base == "." || base == string(filepath.Separator) {
		return ""
	}
	return base
}

// shortPathHash returns a short, stable hex digest of a checkout path, used to
// disambiguate coexisting checkouts that share a directory basename.
func shortPathHash(path string) string {
	key := filepath.Clean(strings.TrimSpace(path))
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return fmt.Sprintf("%08x", h.Sum32())
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func mergeRegistryEntry(existing, incoming Entry) Entry {
	merged := incoming
	merged.CheckoutID = checkoutIDFromEntry(merged)
	if merged.Status == "" {
		merged.Status = StatusPresent
	}
	if merged.Type == "" {
		merged.Type = existing.Type
	}
	if merged.Branch == "" {
		merged.Branch = existing.Branch
	}
	if merged.Labels == nil && len(existing.Labels) > 0 {
		merged.Labels = cloneStringMap(existing.Labels)
	}
	if merged.Annotations == nil && len(existing.Annotations) > 0 {
		merged.Annotations = cloneStringMap(existing.Annotations)
	}
	// The four metadata fields describe one observation of one file. Keep or
	// replace them together: mixing two observations can pair old contents with
	// a new fingerprint, which later reads would trust as a valid cache hit.
	if !merged.HasRepoMetadataSnapshot() {
		setRepoMetadataSnapshot(&merged, existing)
	}
	return merged
}

// HasRepoMetadataSnapshot reports whether the entry holds any saved repo
// metadata state, valid or not.
func (e Entry) HasRepoMetadataSnapshot() bool {
	return e.RepoMetadataFile != "" || e.RepoMetadataError != "" || e.RepoMetadataFingerprint != "" || e.RepoMetadata != nil
}

// setRepoMetadataSnapshot replaces dst's repo metadata fields with src's.
func setRepoMetadataSnapshot(dst *Entry, src Entry) {
	dst.RepoMetadataFile = src.RepoMetadataFile
	dst.RepoMetadataError = src.RepoMetadataError
	dst.RepoMetadataFingerprint = src.RepoMetadataFingerprint
	dst.RepoMetadata = cloneRepoMetadata(src.RepoMetadata)
}

func sameRegistryPath(a, b string) bool {
	left, ok := canonicalRegistryPath(a)
	if !ok {
		return false
	}
	right, ok := canonicalRegistryPath(b)
	if !ok {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

func canonicalRegistryPath(path string) (string, bool) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", false
	}
	return filepath.Clean(trimmed), true
}

// collapseDuplicatePaths merges every other entry at the same path into the one
// at keepIndex and returns the index that entry ends up at.
func (r *Registry) collapseDuplicatePaths(keepIndex int) int {
	keep := r.Entries[keepIndex]
	collapsed := make([]Entry, 0, len(r.Entries))
	for i := range r.Entries {
		if i == keepIndex {
			continue
		}
		if sameRegistryPath(r.Entries[i].Path, keep.Path) {
			keep = mergeRegistryEntry(r.Entries[i], keep)
			continue
		}
		collapsed = append(collapsed, r.Entries[i])
	}
	collapsed = append(collapsed, keep)
	r.Entries = collapsed
	return len(r.Entries) - 1
}

func SeedRepoMetadataStatus(entry Entry, status *model.RepoStatus) {
	if status == nil {
		return
	}
	status.RepoMetadataFile = entry.RepoMetadataFile
	status.RepoMetadataError = entry.RepoMetadataError
	status.RepoMetadataFingerprint = entry.RepoMetadataFingerprint
	status.RepoMetadata = cloneRepoMetadata(entry.RepoMetadata)
}

func StoreRepoMetadataStatus(entry *Entry, status model.RepoStatus) {
	if entry == nil {
		return
	}
	entry.RepoMetadataFile = status.RepoMetadataFile
	entry.RepoMetadataError = status.RepoMetadataError
	entry.RepoMetadataFingerprint = status.RepoMetadataFingerprint
	entry.RepoMetadata = cloneRepoMetadata(status.RepoMetadata)
}

func cloneRepoMetadata(in *model.RepoMetadata) *model.RepoMetadata {
	if in == nil {
		return nil
	}
	out := *in
	out.Labels = cloneStringMap(in.Labels)
	out.Entrypoints = cloneStringMap(in.Entrypoints)
	out.Paths.Authoritative = cloneStringSlice(in.Paths.Authoritative)
	out.Paths.LowValue = cloneStringSlice(in.Paths.LowValue)
	out.Provides = cloneStringSlice(in.Provides)
	if len(in.RelatedRepos) > 0 {
		out.RelatedRepos = make([]model.RepoMetadataRelatedRepo, len(in.RelatedRepos))
		copy(out.RelatedRepos, in.RelatedRepos)
	} else {
		out.RelatedRepos = nil
	}
	return &out
}

func cloneStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

// ValidatePaths checks all entries against the filesystem and marks
// entries as missing or moved as appropriate.
func (r *Registry) ValidatePaths() error {
	for i := range r.Entries {
		_, err := os.Stat(r.Entries[i].Path)
		if err != nil {
			if os.IsNotExist(err) {
				r.Entries[i].Status = StatusMissing
				continue
			}
			return err
		}
		r.Entries[i].Status = StatusPresent
	}
	return nil
}

// PruneStale removes entries marked as missing that are older than
// the given threshold.
func (r *Registry) PruneStale(olderThan time.Duration) int {
	if olderThan <= 0 {
		return 0
	}
	now := time.Now()
	var kept []Entry
	pruned := 0
	for _, entry := range r.Entries {
		if entry.Status == StatusMissing && entry.LastSeen.Before(now.Add(-olderThan)) {
			pruned++
			continue
		}
		kept = append(kept, entry)
	}
	r.Entries = kept
	return pruned
}

// FindByRepoID returns the entry matching the given repo_id, or nil.
func (r *Registry) FindByRepoID(repoID string) *Entry {
	for i := range r.Entries {
		if r.Entries[i].RepoID == repoID {
			return &r.Entries[i]
		}
	}
	return nil
}

// FindEntriesByRepoID returns all entries matching the given repo_id.
func (r *Registry) FindEntriesByRepoID(repoID string) []Entry {
	if r == nil {
		return nil
	}
	entries := make([]Entry, 0)
	for i := range r.Entries {
		if r.Entries[i].RepoID == repoID {
			// Return a copy with a derived checkout_id so callers see a stable
			// identity even for legacy entries, without mutating the registry.
			match := r.Entries[i]
			match.CheckoutID = checkoutIDFromEntry(match)
			entries = append(entries, match)
		}
	}
	if len(entries) == 0 {
		return nil
	}
	return entries
}

// FindByRepoIDAndCheckoutID returns the entry matching repoID and checkoutID,
// or nil if not found.
func (r *Registry) FindByRepoIDAndCheckoutID(repoID, checkoutID string) *Entry {
	for i := range r.Entries {
		if r.Entries[i].RepoID == repoID && checkoutIDFromEntry(r.Entries[i]) == checkoutID {
			return &r.Entries[i]
		}
	}
	return nil
}

// RebindRepoID moves the entry at index to repoID, e.g. after its remote URL
// changed. The checkout ID is kept while it stays unique under repoID, so
// explicit IDs and their move detection survive. If another entry already
// holds it under repoID, a fresh ID is allocated as discovery would; sharing
// a (repo_id, checkout_id) key would let a later Upsert merge the wrong
// checkout. It reports whether the entry changed identity.
func (r *Registry) RebindRepoID(index int, repoID string) bool {
	repoID = strings.TrimSpace(repoID)
	if r == nil || repoID == "" || index < 0 || index >= len(r.Entries) {
		return false
	}
	if r.Entries[index].RepoID == repoID {
		return false
	}
	// An inline config registry skips Load's normalization, so trim and
	// assign checkout IDs first; otherwise a padded or missing ID on another
	// entry hides a collision from the comparison and from the allocator.
	r.ensureCheckoutIDs()
	entry := r.Entries[index]
	checkoutID := entry.CheckoutID
	for i := range r.Entries {
		if i != index && r.Entries[i].RepoID == repoID && r.Entries[i].CheckoutID == checkoutID {
			// resolveCheckoutID skips entries under other repo IDs, so the
			// entry being rebound cannot reserve its own old ID here.
			checkoutID = r.resolveCheckoutID(Entry{RepoID: repoID, Path: entry.Path})
			break
		}
	}
	r.Entries[index].RepoID = repoID
	r.Entries[index].CheckoutID = checkoutID
	return true
}

// FindEntry returns the entry for the checkout at path with identity repoID,
// using the same precedence as FindEntryIndex, or nil if not found.
func (r *Registry) FindEntry(repoID, path string) *Entry {
	idx := r.FindEntryIndex(repoID, path)
	if idx < 0 {
		return nil
	}
	return &r.Entries[idx]
}

// FindCheckout returns the entry for the checkout at path, preferring one with
// identity repoID, or nil. Unlike FindEntry it never falls back to a
// repoID-only match: a repository can have several checkouts, and per-checkout
// data such as labels must not leak from one sibling to another.
func (r *Registry) FindCheckout(repoID, path string) *Entry {
	if r == nil {
		return nil
	}
	idx := r.findCheckoutIndex(repoID, path)
	if idx < 0 {
		return nil
	}
	return &r.Entries[idx]
}

// findCheckoutIndex implements the path-bound steps (1 and 2) of
// FindEntryIndex.
func (r *Registry) findCheckoutIndex(repoID, path string) int {
	for i := range r.Entries {
		if r.Entries[i].RepoID == repoID && sameRegistryPath(r.Entries[i].Path, path) {
			return i
		}
	}
	for i := range r.Entries {
		if sameRegistryPath(r.Entries[i].Path, path) {
			return i
		}
	}
	return -1
}

// FindEntryIndex returns the index of the entry for the checkout at path with
// identity repoID, or -1 if not found. Precedence:
//
//  1. repoID and path both match;
//  2. path alone matches: the path identifies the checkout, and a remote URL
//     change alters the live repoID, so the old entry must still bind to it;
//  3. repoID alone matches (the checkout moved).
//
// Paths compare as Upsert compares them, which keeps one entry per path.
func (r *Registry) FindEntryIndex(repoID, path string) int {
	if idx := r.findCheckoutIndex(repoID, path); idx >= 0 {
		return idx
	}
	for i := range r.Entries {
		if r.Entries[i].RepoID == repoID {
			return i
		}
	}
	return -1
}
