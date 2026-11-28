// SPDX-License-Identifier: MIT
package config

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/skaphos/repokeeper/v2/internal/pathutil"
	"go.yaml.in/yaml/v3"
)

const (
	ignoredPathsKey = "ignored_paths"
	excludeKey      = "exclude"
)

// ParseIgnoredPaths turns a comma-separated list of repository paths into
// ignored_paths entries.
//
// Scan compares ignored_paths entries for exact equality with the cleaned path
// of each discovered repository, and discovery reports absolute paths. Entries
// are therefore stored absolute and cleaned: relative entries resolve against
// root (the workspace root that init scans), and ".." segments are collapsed.
// Whitespace around entries is trimmed, empty entries are dropped, and
// duplicates (case-insensitive on Windows, matching how ignored paths are keyed
// elsewhere) are removed, keeping the first spelling and the input order.
//
// Entries containing "*" are rejected: ignored_paths has no glob support, so a
// pattern would silently never match. Glob patterns belong in exclude.
func ParseIgnoredPaths(raw, root string) ([]string, error) {
	var out []string
	seen := make(map[string]struct{})
	for _, part := range strings.Split(raw, ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "*") {
			return nil, fmt.Errorf("ignored path %q looks like a glob: ignored_paths matches exact repository paths; use exclude for glob patterns", entry)
		}
		if !filepath.IsAbs(entry) {
			entry = filepath.Join(root, entry)
		}
		entry = filepath.Clean(entry)
		key := pathutil.CanonicalNormalize(entry)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, entry)
	}
	return out, nil
}

// SaveInitial writes cfg like Save, and also annotates the document with a
// commented guide to ignored_paths so first-time users can discover it.
//
// The guide is attached as a YAML comment, so the document loads exactly as
// the output of Save does. Later Save calls re-serialize the config and drop
// the comment; it is a first-run hint, not persistent content.
func SaveInitial(cfg *Config, path string) error {
	root := ConfigRoot(path)
	return save(cfg, path, func(data []byte) ([]byte, error) {
		return annotateIgnoredPaths(data, root)
	})
}

// annotateIgnoredPaths adds the ignored_paths guide to a marshaled config.
// When ignored_paths is present, the guide sits above that key. When it is
// empty (and so omitted by omitempty), the guide, including a commented
// example, sits where the key would be: directly after exclude.
func annotateIgnoredPaths(data []byte, root string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("annotate config: expected a mapping document")
	}
	mapping := doc.Content[0]

	example := filepath.Join(root, "archived-repo")
	if idx := mappingKeyIndex(mapping, ignoredPathsKey); idx >= 0 {
		mapping.Content[idx].HeadComment = ignoredPathsGuide("")
	} else if idx := mappingKeyIndex(mapping, excludeKey); idx >= 0 && idx+2 < len(mapping.Content) {
		mapping.Content[idx+2].HeadComment = ignoredPathsGuide(example)
	} else {
		mapping.FootComment = ignoredPathsGuide(example)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ignoredPathsGuide returns the comment text describing ignored_paths. A
// non-empty example adds a commented sample entry.
func ignoredPathsGuide(example string) string {
	lines := []string{
		"# ignored_paths: repositories that scan never adds to the registry.",
		"# Each entry is the exact absolute path of a repository directory,",
		"# compared after path cleaning. Globs are not supported here: directories",
		"# such as vendor and node_modules are skipped by exclude globs like",
		"# \"**/vendor/**\" and \"**/node_modules/**\".",
	}
	if example != "" {
		lines = append(lines,
			"# Example:",
			"# ignored_paths:",
			"#     - "+example,
		)
	}
	return strings.Join(lines, "\n")
}

// mappingKeyIndex returns the index of key's key node in a mapping node's
// Content, or -1 when the key is absent.
func mappingKeyIndex(mapping *yaml.Node, key string) int {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return i
		}
	}
	return -1
}
