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

type opencodeAdapter struct{}

func init() {
	register(&opencodeAdapter{})
}

func (a *opencodeAdapter) Name() string { return "opencode" }

// opencodeDir resolves OpenCode's user-scope config directory:
// OPENCODE_CONFIG_DIR overrides everything; otherwise XDG_CONFIG_HOME
// with an "opencode" suffix; otherwise ~/.config/opencode.
func opencodeDir() (string, error) {
	if v := os.Getenv("OPENCODE_CONFIG_DIR"); v != "" {
		return v, nil
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "opencode"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "opencode"), nil
}

func (a *opencodeAdapter) Detect() (bool, error) {
	if os.Getenv("OPENCODE_CONFIG_DIR") != "" {
		return true, nil
	}
	dir, err := opencodeDir()
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(dir); err == nil {
		return true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return false, nil
}

func (a *opencodeAdapter) ConfigPath(scope Scope) (string, error) {
	switch scope {
	case ScopeUser:
		dir, err := opencodeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "opencode.json"), nil
	case ScopeProject:
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return filepath.Join(cwd, "opencode.json"), nil
	default:
		return "", fmt.Errorf("unknown scope: %v", scope)
	}
}

// opencodeServer is the typed JSON shape of an entry in the mcp
// object. OpenCode's `command` is a single argv array, not a command
// string plus separate args list.
type opencodeServer struct {
	Type    string   `json:"type"`
	Command []string `json:"command"`
	Enabled bool     `json:"enabled"`
}

// checkJsonc refuses to act on .jsonc paths or paths whose .jsonc
// sibling exists. OpenCode accepts either extension; silently writing
// to .json when the user's real config is .jsonc would desync state.
func checkJsonc(path string) error {
	if strings.HasSuffix(path, ".jsonc") {
		return fmt.Errorf("refusing to operate on %q: .jsonc files are not supported; rename to .json or edit manually", path)
	}
	if !strings.HasSuffix(path, ".json") {
		return nil
	}
	sibling := strings.TrimSuffix(path, ".json") + ".jsonc"
	if _, err := os.Stat(sibling); err == nil {
		return fmt.Errorf("refusing to operate on %q: a .jsonc sibling exists at %q; rename to .json or edit manually", path, sibling)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// opencodeEntryPath is the location of RepoKeeper's entry in an OpenCode config.
var opencodeEntryPath = []string{"mcp", repokeeperKey}

func (a *opencodeAdapter) ReadEntry(path string) (Entry, bool, error) {
	if err := checkJsonc(path); err != nil {
		return Entry{}, false, err
	}
	doc, err := loadJSONDoc(path)
	if err != nil {
		return Entry{}, false, err
	}
	m, ok, err := doc.lookup(opencodeEntryPath...)
	if err != nil || !ok {
		return Entry{}, false, err
	}
	var srv opencodeServer
	if err := doc.decodeMember(m, strings.Join(opencodeEntryPath, "."), &srv); err != nil {
		return Entry{}, false, err
	}
	if len(srv.Command) == 0 {
		return Entry{}, false, fmt.Errorf("parse %q: mcp.%s.command is empty", path, repokeeperKey)
	}
	return Entry{Command: srv.Command[0], Args: srv.Command[1:], Enabled: srv.Enabled}, true, nil
}

// WriteEntry registers e. Like the Claude adapter, it changes only the bytes
// of our entry, and on an existing entry only type, command and enabled:
// keys the user added (environment, timeout, ...) are kept.
func (a *opencodeAdapter) WriteEntry(path string, e Entry) error {
	if err := checkJsonc(path); err != nil {
		return err
	}
	doc, err := loadJSONDoc(path)
	if err != nil {
		return err
	}
	argv := append([]string{e.Command}, e.Args...)
	if err := writeJSONEntry(doc, opencodeEntryPath, []jsonField{
		{"type", "local"},
		{"command", argv},
		{"enabled", e.Enabled},
	}, opencodeServer{Type: "local", Command: argv, Enabled: e.Enabled}); err != nil {
		return err
	}
	return doc.save(newConfigFileMode)
}

func (a *opencodeAdapter) RemoveEntry(path string) (bool, error) {
	if err := checkJsonc(path); err != nil {
		return false, err
	}
	doc, err := loadJSONDoc(path)
	if err != nil {
		return false, err
	}
	removed, err := doc.remove(opencodeEntryPath...)
	if err != nil || !removed {
		return false, err
	}
	return true, doc.save(newConfigFileMode)
}
