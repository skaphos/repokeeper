// SPDX-License-Identifier: MIT
package mcpinstall

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// tomlConfigWithUserKeys holds a stale RepoKeeper entry the user extended
// with env and a startup timeout. The Codex and Grok adapters rewrite the
// whole TOML file, but must merge into this table rather than replace it
// (issue #405).
const tomlConfigWithUserKeys = `model = "o3"

[mcp_servers.repokeeper]
command = "/old/repokeeper"
args = ["mcp"]
enabled = true
startup_timeout_sec = 30

[mcp_servers.repokeeper.env]
REPOKEEPER_CONFIG = "/home/u/.config/repokeeper/config.yaml"
`

func TestTOMLAdaptersKeepUserKeysOnReinstall(t *testing.T) {
	t.Parallel()
	for _, r := range []Runtime{&codexAdapter{}, &grokAdapter{}} {
		t.Run(r.Name(), func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tomlConfigWithUserKeys), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := r.WriteEntry(path, Entry{Command: "/new/repokeeper", Args: []string{"mcp"}, Enabled: true}); err != nil {
				t.Fatal(err)
			}
			entry := readTOMLEntry(t, path)
			if entry["command"] != "/new/repokeeper" {
				t.Fatalf("command not updated: %v", entry["command"])
			}
			if entry["startup_timeout_sec"] != int64(30) {
				t.Fatalf("lost startup_timeout_sec: %v", entry)
			}
			wantEnv := map[string]any{"REPOKEEPER_CONFIG": "/home/u/.config/repokeeper/config.yaml"}
			if !reflect.DeepEqual(entry["env"], wantEnv) {
				t.Fatalf("lost env: %v", entry["env"])
			}

			got, present, err := r.ReadEntry(path)
			if err != nil || !present || got.Command != "/new/repokeeper" {
				t.Fatalf("ReadEntry: %+v present=%v err=%v", got, present, err)
			}
		})
	}
}

func TestTOMLAdaptersDropArgsWhenEmpty(t *testing.T) {
	t.Parallel()
	for _, r := range []Runtime{&codexAdapter{}, &grokAdapter{}} {
		t.Run(r.Name(), func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tomlConfigWithUserKeys), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := r.WriteEntry(path, Entry{Command: "/new/repokeeper", Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if entry := readTOMLEntry(t, path); entry["args"] != nil {
				t.Fatalf("args should be removed, got %v", entry["args"])
			}
		})
	}
}

func readTOMLEntry(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Model      string                    `toml:"model"`
		MCPServers map[string]map[string]any `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("rewrote invalid TOML: %v\n%s", err, raw)
	}
	if doc.Model != "o3" {
		t.Fatalf("lost top-level key model:\n%s", raw)
	}
	return doc.MCPServers[repokeeperKey]
}
