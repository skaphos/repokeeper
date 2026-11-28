// SPDX-License-Identifier: MIT
package mcpinstall

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// repokeeperKey is the MCP server name RepoKeeper registers under in
// every runtime's config file. Kept as a package-level constant so all
// adapters use the same name.
const repokeeperKey = "repokeeper"

// newConfigFileMode is the permission mode used when creating a config file
// that does not yet exist. These files can hold MCP server env/secrets, so
// they are created owner-only (0o600) rather than world-readable. Existing
// files keep their own mode — WriteAtomic preserves it.
const newConfigFileMode fs.FileMode = 0o600

type claudeAdapter struct{}

func init() {
	register(&claudeAdapter{})
}

func (a *claudeAdapter) Name() string { return "claude" }

func (a *claudeAdapter) Detect() (bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); err == nil {
		return true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		return true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return false, nil
}

func (a *claudeAdapter) ConfigPath(scope Scope) (string, error) {
	switch scope {
	case ScopeUser:
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".claude.json"), nil
	case ScopeProject:
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return filepath.Join(cwd, ".mcp.json"), nil
	default:
		return "", fmt.Errorf("unknown scope: %v", scope)
	}
}

// claudeServer is the typed JSON shape of an entry in the mcpServers
// object. Field order is the order a fresh entry is written in.
type claudeServer struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

// claudeEntryPath is the location of RepoKeeper's entry in a Claude config.
var claudeEntryPath = []string{"mcpServers", repokeeperKey}

func (a *claudeAdapter) ReadEntry(path string) (Entry, bool, error) {
	doc, err := loadJSONDoc(path)
	if err != nil {
		return Entry{}, false, err
	}
	m, ok, err := doc.lookup(claudeEntryPath...)
	if err != nil || !ok {
		return Entry{}, false, err
	}
	var srv claudeServer
	if err := doc.decodeMember(m, strings.Join(claudeEntryPath, "."), &srv); err != nil {
		return Entry{}, false, err
	}
	return Entry{
		Command: srv.Command,
		Args:    srv.Args,
		Enabled: true,
	}, true, nil
}

// WriteEntry registers e. ~/.claude.json belongs to Claude Code, so only the
// bytes of our entry change: when the entry already exists, only its command
// and args are rewritten, and keys the user added to it (env, type, timeout,
// ...) are kept.
func (a *claudeAdapter) WriteEntry(path string, e Entry) error {
	doc, err := loadJSONDoc(path)
	if err != nil {
		return err
	}
	if err := writeJSONEntry(doc, claudeEntryPath, []jsonField{
		{"command", e.Command},
		{"args", nilIfEmpty(e.Args)},
	}, claudeServer{Command: e.Command, Args: e.Args}); err != nil {
		return err
	}
	return doc.save(newConfigFileMode)
}

func (a *claudeAdapter) RemoveEntry(path string) (bool, error) {
	doc, err := loadJSONDoc(path)
	if err != nil {
		return false, err
	}
	removed, err := doc.remove(claudeEntryPath...)
	if err != nil || !removed {
		return false, err
	}
	return true, doc.save(newConfigFileMode)
}

// nilIfEmpty maps an empty argument list to nil, so writeJSONEntry deletes
// the args key instead of writing an empty array.
func nilIfEmpty(args []string) any {
	if len(args) == 0 {
		return nil
	}
	return args
}
