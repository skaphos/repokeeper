// SPDX-License-Identifier: MIT
package repometa

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/skaphos/repokeeper/v2/internal/model"
	"github.com/skaphos/repokeeper/v2/internal/pathutil"
	"go.yaml.in/yaml/v3"
)

const (
	PreferredFilename = ".repokeeper-repo.yaml"
	LegacyFilename    = "repokeeper.yaml"
	APIVersion        = "repokeeper/v1"
	Kind              = "RepoMetadata"

	// maxMetadataFileSize caps how much of a repo metadata file we will read.
	// These files are tiny by design; the cap protects against a hostile repo
	// shipping a huge file to exhaust memory.
	maxMetadataFileSize = 1 << 20 // 1 MiB
)

var ErrNotFound = errors.New("repo metadata file not found")

func Load(repoRoot string) (string, *model.RepoMetadata, error) {
	path, err := discoverPath(repoRoot)
	if err != nil {
		return "", nil, err
	}
	data, err := readMetadataFile(path)
	if err != nil {
		return path, nil, err
	}
	var metadata model.RepoMetadata
	if err := yaml.Unmarshal(data, &metadata); err != nil {
		return path, nil, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	metadata = normalize(metadata)
	if err := validate(&metadata); err != nil {
		return path, nil, err
	}
	return path, &metadata, nil
}

// readMetadataFile reads a repo metadata file safely. It refuses to follow a
// symlink (which a hostile repo could use to leak an arbitrary user-readable
// file into status/registry, or to redirect writes) and caps the read size to
// guard against memory exhaustion.
func readMetadataFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to read symlinked repo metadata file %q", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("repo metadata file %q is not a regular file", path)
	}
	if info.Size() > maxMetadataFileSize {
		return nil, fmt.Errorf("repo metadata file %q is too large (%d bytes, limit %d)", path, info.Size(), maxMetadataFileSize)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxMetadataFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxMetadataFileSize {
		return nil, fmt.Errorf("repo metadata file %q is too large (limit %d bytes)", path, maxMetadataFileSize)
	}
	return data, nil
}

// canonicalize returns the normalized metadata with apiVersion/kind defaults
// applied — the exact form Save persists. Shared by Save and Render so that a
// previewed diff reflects the bytes that will actually be written.
func canonicalize(metadata model.RepoMetadata) model.RepoMetadata {
	normalized := normalize(metadata)
	if normalized.APIVersion == "" {
		normalized.APIVersion = APIVersion
	}
	if normalized.Kind == "" {
		normalized.Kind = Kind
	}
	return normalized
}

// Render returns the canonical YAML bytes that Save would write for metadata,
// without validating or touching the filesystem. It is used to preview a
// proposal and to diff it against an existing repo metadata file.
func Render(metadata *model.RepoMetadata) ([]byte, error) {
	if metadata == nil {
		return nil, fmt.Errorf("repo metadata is required")
	}
	canonical := canonicalize(*metadata)
	return yaml.Marshal(&canonical)
}

func Save(repoRoot string, metadata *model.RepoMetadata, force bool) (string, error) {
	if metadata == nil {
		return "", fmt.Errorf("repo metadata is required")
	}
	normalized := canonicalize(*metadata)
	if err := validate(&normalized); err != nil {
		return "", err
	}
	target, cleanupPaths, err := savePath(repoRoot, force)
	if err != nil {
		return "", err
	}
	if !force {
		if _, err := os.Stat(target); err == nil {
			return "", fmt.Errorf("repo metadata already exists at %q (use --force to overwrite)", target)
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	data, err := yaml.Marshal(&normalized)
	if err != nil {
		return "", err
	}
	// Atomic write so a crash mid-write cannot destroy the file, and so an
	// existing symlink at target is replaced rather than written through.
	if err := pathutil.WriteFileAtomic(target, data, 0o644); err != nil {
		return "", err
	}
	for _, cleanupPath := range cleanupPaths {
		if cleanupPath == target {
			continue
		}
		if err := os.Remove(cleanupPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return target, nil
}

// Apply refreshes the repo metadata fields of status from disk, reusing the
// snapshot already in status while the file's fingerprint is unchanged.
//
// It reports whether the checkout's metadata state was observed: no file, a
// valid file, or an invalid one. It returns false when the checkout or the
// file could not be read. The fields then describe that failure, not the
// metadata, so a caller must not let them replace a saved snapshot.
func Apply(status *model.RepoStatus) bool {
	if status == nil || strings.TrimSpace(status.Path) == "" {
		return false
	}
	state := discoverMetadataState(status.Path)
	if state.err != nil {
		if errors.Is(state.err, ErrNotFound) {
			status.RepoMetadataFile = ""
			status.RepoMetadata = nil
			status.RepoMetadataError = ""
			status.RepoMetadataFingerprint = ""
			// A checkout that is gone also has no metadata file, which says
			// nothing about the metadata it will have when it returns.
			return isDir(status.Path)
		}
		status.RepoMetadataFile = ""
		status.RepoMetadata = nil
		status.RepoMetadataError = state.err.Error()
		status.RepoMetadataFingerprint = state.fingerprint
		return !isReadFailure(state.err)
	}

	fingerprintMatches := status.RepoMetadataFingerprint != "" && status.RepoMetadataFingerprint == state.fingerprint
	if fingerprintMatches && status.RepoMetadataFile == state.path {
		if status.RepoMetadata != nil {
			// An identity mismatch is the only error valid contents can carry.
			// Any other pairing was half-merged by an older scan: the contents
			// may predate the fingerprint, so read the file again.
			mismatch := repoIDMismatchError(status.RepoMetadata, status.RepoID)
			if status.RepoMetadataError == "" || status.RepoMetadataError == mismatch {
				status.RepoMetadataError = mismatch
				return true
			}
		} else if strings.TrimSpace(status.RepoMetadataError) != "" {
			return true
		}
	}

	path, metadata, err := Load(status.Path)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			status.RepoMetadataFile = ""
			status.RepoMetadata = nil
			status.RepoMetadataError = ""
			status.RepoMetadataFingerprint = ""
			return isDir(status.Path)
		}
		if path == "" {
			path = state.path
		}
		status.RepoMetadataFile = path
		status.RepoMetadataError = err.Error()
		status.RepoMetadata = nil
		status.RepoMetadataFingerprint = state.fingerprint
		if isReadFailure(err) {
			// The fingerprint covers size and mtime, which fixing permissions
			// does not change. Caching this error would make it permanent.
			status.RepoMetadataFingerprint = ""
			return false
		}
		return true
	}
	status.RepoMetadataFile = path
	status.RepoMetadataFingerprint = state.fingerprint
	status.RepoMetadataError = repoIDMismatchError(metadata, status.RepoID)
	status.RepoMetadata = metadata
	return true
}

// repoIDMismatchError returns the error text for metadata that names a
// repository other than the discovered one, or "" when they agree or either
// side is unknown.
func repoIDMismatchError(metadata *model.RepoMetadata, repoID string) string {
	if metadata == nil || strings.TrimSpace(metadata.RepoID) == "" || strings.TrimSpace(repoID) == "" || metadata.RepoID == repoID {
		return ""
	}
	return fmt.Sprintf("repo metadata repo_id %q does not match discovered repo_id %q", metadata.RepoID, repoID)
}

// isReadFailure reports whether err came from the filesystem rather than from
// the file's contents. Parse and validation errors never wrap a PathError.
func isReadFailure(err error) bool {
	var pathErr *fs.PathError
	return errors.As(err, &pathErr)
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

type metadataState struct {
	path        string
	fingerprint string
	err         error
}

func discoverMetadataState(repoRoot string) metadataState {
	root := strings.TrimSpace(repoRoot)
	if root == "" {
		return metadataState{err: ErrNotFound}
	}

	preferred := filepath.Join(root, PreferredFilename)
	legacy := filepath.Join(root, LegacyFilename)
	preferredExists, err := fileExists(preferred)
	if err != nil {
		return metadataState{err: err}
	}
	legacyExists, err := fileExists(legacy)
	if err != nil {
		return metadataState{err: err}
	}

	if preferredExists && legacyExists {
		fingerprint, statErr := metadataConflictFingerprint(preferred, legacy)
		if statErr != nil {
			return metadataState{err: statErr}
		}
		return metadataState{
			fingerprint: fingerprint,
			err:         fmt.Errorf("multiple repo metadata files found: %q and %q", preferred, legacy),
		}
	}

	selectedPath := ""
	if preferredExists {
		selectedPath = preferred
	} else if legacyExists {
		selectedPath = legacy
	} else {
		return metadataState{err: ErrNotFound}
	}

	fingerprint, err := metadataFileFingerprint(selectedPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return metadataState{err: ErrNotFound}
		}
		return metadataState{err: err}
	}

	return metadataState{path: selectedPath, fingerprint: fingerprint}
}

func metadataFileFingerprint(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("file:%s:%d:%d", path, info.Size(), info.ModTime().UnixNano()), nil
}

func metadataConflictFingerprint(preferredPath string, legacyPath string) (string, error) {
	preferredFingerprint, err := metadataFileFingerprint(preferredPath)
	if err != nil {
		return "", err
	}
	legacyFingerprint, err := metadataFileFingerprint(legacyPath)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("conflict:%s|%s", preferredFingerprint, legacyFingerprint), nil
}

func discoverPath(repoRoot string) (string, error) {
	root := strings.TrimSpace(repoRoot)
	if root == "" {
		return "", ErrNotFound
	}
	preferred := filepath.Join(root, PreferredFilename)
	legacy := filepath.Join(root, LegacyFilename)
	preferredExists, err := fileExists(preferred)
	if err != nil {
		return "", err
	}
	legacyExists, err := fileExists(legacy)
	if err != nil {
		return "", err
	}
	switch {
	case preferredExists && legacyExists:
		return "", fmt.Errorf("multiple repo metadata files found: %q and %q", preferred, legacy)
	case preferredExists:
		return preferred, nil
	case legacyExists:
		return legacy, nil
	default:
		return "", ErrNotFound
	}
}

func savePath(repoRoot string, force bool) (string, []string, error) {
	root := strings.TrimSpace(repoRoot)
	if root == "" {
		return "", nil, fmt.Errorf("repo root is required")
	}
	preferred := filepath.Join(root, PreferredFilename)
	legacy := filepath.Join(root, LegacyFilename)
	preferredExists, err := fileExists(preferred)
	if err != nil {
		return "", nil, err
	}
	legacyExists, err := fileExists(legacy)
	if err != nil {
		return "", nil, err
	}
	if preferredExists && legacyExists {
		if !force {
			return "", nil, fmt.Errorf("multiple repo metadata files found: %q and %q", preferred, legacy)
		}
		return preferred, []string{legacy}, nil
	}
	if preferredExists {
		return preferred, nil, nil
	}
	if legacyExists {
		return legacy, nil, nil
	}
	return preferred, nil, nil
}

func fileExists(path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// RepoIDResolver reports whether repoID names a repository known to the
// caller's registry. It is a plain function so that repometa stays free of any
// dependency on the registry or engine packages; callers adapt whatever lookup
// they already have.
type RepoIDResolver func(repoID string) bool

// Warning is a non-fatal validation finding. Unlike a validation error it does
// not make the metadata unloadable or unsavable; it flags content that is
// structurally valid but probably not what the author intended.
type Warning struct {
	// Field names the metadata field the warning concerns, in YAML form.
	Field string
	// Message describes the finding.
	Message string
}

func (w Warning) String() string {
	return w.Field + ": " + w.Message
}

// Validate checks metadata exactly as Save would, after applying the same
// canonicalization, and returns the first structural error. When resolve is
// non-nil it also checks every related_repos repo_id against it and returns a
// warning for each distinct ID that does not resolve. A nil resolve means no
// registry is available and the cross-reference check is skipped entirely.
//
// Unresolved related repos are warnings rather than errors because the related
// repository may simply not be cloned on this machine. Warnings are returned
// even when err is non-nil so a caller can report every finding at once.
func Validate(metadata *model.RepoMetadata, resolve RepoIDResolver) ([]Warning, error) {
	if metadata == nil {
		return nil, validate(nil)
	}
	canonical := canonicalize(*metadata)
	return relatedRepoWarnings(canonical.RelatedRepos, resolve), validate(&canonical)
}

// relatedRepoWarnings expects related to be normalized (trimmed and sorted), so
// the warnings come out in a stable order and repeated IDs, which normalize
// keeps adjacent, are reported once.
func relatedRepoWarnings(related []model.RepoMetadataRelatedRepo, resolve RepoIDResolver) []Warning {
	if resolve == nil {
		return nil
	}
	var warnings []Warning
	previous := ""
	for _, item := range related {
		// An empty repo_id is a structural error reported by validate; a
		// warning on top of it would only be noise.
		if item.RepoID == "" || item.RepoID == previous {
			continue
		}
		previous = item.RepoID
		if resolve(item.RepoID) {
			continue
		}
		warnings = append(warnings, Warning{
			Field:   "related_repos",
			Message: fmt.Sprintf("repo_id %q is not in the local registry", item.RepoID),
		})
	}
	return warnings
}

func validate(metadata *model.RepoMetadata) error {
	if metadata == nil {
		return fmt.Errorf("repo metadata is required")
	}
	if metadata.APIVersion != "" && metadata.APIVersion != APIVersion {
		return fmt.Errorf("unsupported repo metadata apiVersion %q", metadata.APIVersion)
	}
	if metadata.Kind != "" && metadata.Kind != Kind {
		return fmt.Errorf("unsupported repo metadata kind %q", metadata.Kind)
	}
	if strings.TrimSpace(metadata.RepoID) == "" && strings.TrimSpace(metadata.Name) == "" && len(metadata.Labels) == 0 && len(metadata.Entrypoints) == 0 && len(metadata.Paths.Authoritative) == 0 && len(metadata.Paths.LowValue) == 0 && len(metadata.Provides) == 0 && len(metadata.RelatedRepos) == 0 {
		return fmt.Errorf("repo metadata must declare at least one non-empty field")
	}
	for key := range metadata.Labels {
		if err := validateMetadataKey(key); err != nil {
			return err
		}
	}
	for key, value := range metadata.Entrypoints {
		if err := validateMetadataKey(key); err != nil {
			return fmt.Errorf("invalid entrypoint key: %w", err)
		}
		if err := validateRelativePath(value, "entrypoint"); err != nil {
			return err
		}
	}
	for _, path := range metadata.Paths.Authoritative {
		if err := validateRelativePath(path, "authoritative path"); err != nil {
			return err
		}
	}
	for _, path := range metadata.Paths.LowValue {
		if err := validateRelativePath(path, "low-value path"); err != nil {
			return err
		}
	}
	for _, value := range metadata.Provides {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("provides entries cannot be empty")
		}
	}
	for _, related := range metadata.RelatedRepos {
		if strings.TrimSpace(related.RepoID) == "" {
			return fmt.Errorf("related_repos entries require repo_id")
		}
	}
	return nil
}

func normalize(metadata model.RepoMetadata) model.RepoMetadata {
	metadata.RepoID = strings.TrimSpace(metadata.RepoID)
	metadata.Name = strings.TrimSpace(metadata.Name)
	metadata.APIVersion = strings.TrimSpace(metadata.APIVersion)
	metadata.Kind = strings.TrimSpace(metadata.Kind)
	metadata.Labels = normalizeMap(metadata.Labels)
	metadata.Entrypoints = normalizeRelativePathMap(metadata.Entrypoints)
	metadata.Paths.Authoritative = normalizeRelativePathSlice(metadata.Paths.Authoritative)
	metadata.Paths.LowValue = normalizeRelativePathSlice(metadata.Paths.LowValue)
	metadata.Provides = normalizeSlice(metadata.Provides)
	if len(metadata.RelatedRepos) > 0 {
		related := make([]model.RepoMetadataRelatedRepo, 0, len(metadata.RelatedRepos))
		for _, item := range metadata.RelatedRepos {
			repoID := strings.TrimSpace(item.RepoID)
			relationship := strings.TrimSpace(item.Relationship)
			if repoID == "" && relationship == "" {
				continue
			}
			related = append(related, model.RepoMetadataRelatedRepo{RepoID: repoID, Relationship: relationship})
		}
		sort.SliceStable(related, func(i, j int) bool {
			if related[i].RepoID == related[j].RepoID {
				return related[i].Relationship < related[j].Relationship
			}
			return related[i].RepoID < related[j].RepoID
		})
		metadata.RelatedRepos = related
	} else {
		metadata.RelatedRepos = nil
	}
	return metadata
}

func normalizeMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		trimmedKey := strings.TrimSpace(key)
		trimmedValue := strings.TrimSpace(value)
		if trimmedKey == "" || trimmedValue == "" {
			continue
		}
		out[trimmedKey] = trimmedValue
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, value := range in {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return out
}

func normalizeRelativePathMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		trimmedKey := strings.TrimSpace(key)
		trimmedValue := strings.TrimSpace(value)
		if trimmedKey == "" || trimmedValue == "" {
			continue
		}
		out[trimmedKey] = filepath.ToSlash(trimmedValue)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeRelativePathSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, value := range in {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		out = append(out, filepath.ToSlash(trimmed))
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return out
}

func validateMetadataKey(key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return fmt.Errorf("key cannot be empty")
	}
	if strings.ContainsAny(trimmed, " \t\r\n=") {
		return fmt.Errorf("key %q cannot contain whitespace or '='", key)
	}
	return nil
}

func validateRelativePath(path string, label string) error {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return fmt.Errorf("%s cannot be empty", label)
	}
	if filepath.IsAbs(trimmed) {
		return fmt.Errorf("%s %q must be relative", label, path)
	}
	cleaned := filepath.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s %q must stay within the repository root", label, path)
	}
	return nil
}
