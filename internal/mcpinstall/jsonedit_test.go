// SPDX-License-Identifier: MIT
package mcpinstall

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// loadTestJSONDoc writes content to a temp file and loads it. A nil content
// loads a path that does not exist.
func loadTestJSONDoc(t *testing.T, content *string) *jsonDoc {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if content != nil {
		if err := os.WriteFile(path, []byte(*content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := loadJSONDoc(path)
	if err != nil {
		t.Fatalf("loadJSONDoc: %v", err)
	}
	return doc
}

func ptr(s string) *string { return &s }

// claudeStyleDoc is laid out the way Claude Code writes ~/.claude.json
// (JSON.stringify(doc, null, 2)): insertion-ordered keys, two-space indent, no
// HTML escaping. It also holds an integer above 2^53 and a \u escape, neither
// of which survives a float64 / re-encode round trip.
const claudeStyleDoc = `{
  "numStartups": 12,
  "userID": 9007199254740993,
  "tipsHistory": {
    "a": 1
  },
  "note": "a <b> & c é"
}
`

var testServer = claudeServer{Command: "/bin/rk", Args: []string{"mcp"}}

func TestJSONDocEdits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   *string // nil: the file does not exist
		edit func(*jsonDoc) error
		want string
	}{
		{
			name: "insert appends after the last member, copying its layout",
			in:   ptr(claudeStyleDoc),
			edit: func(d *jsonDoc) error { return d.set(claudeEntryPath, testServer) },
			want: `{
  "numStartups": 12,
  "userID": 9007199254740993,
  "tipsHistory": {
    "a": 1
  },
  "note": "a <b> & c é",
  "mcpServers": {
    "repokeeper": {
      "command": "/bin/rk",
      "args": [
        "mcp"
      ]
    }
  }
}
`,
		},
		{
			name: "missing file gets a two-space document",
			in:   nil,
			edit: func(d *jsonDoc) error { return d.set(claudeEntryPath, testServer) },
			want: `{
  "mcpServers": {
    "repokeeper": {
      "command": "/bin/rk",
      "args": [
        "mcp"
      ]
    }
  }
}
`,
		},
		{
			name: "insert into an empty nested object indents from its line",
			in:   ptr("{\n  \"a\": 1,\n  \"mcpServers\": {}\n}\n"),
			edit: func(d *jsonDoc) error { return d.set(claudeEntryPath, testServer) },
			want: `{
  "a": 1,
  "mcpServers": {
    "repokeeper": {
      "command": "/bin/rk",
      "args": [
        "mcp"
      ]
    }
  }
}
`,
		},
		{
			name: "null parent is replaced by an object",
			in:   ptr("{\n  \"mcpServers\": null,\n  \"z\": 0\n}\n"),
			edit: func(d *jsonDoc) error { return d.set(claudeEntryPath, map[string]any{"command": "x"}) },
			want: "{\n  \"mcpServers\": {\n    \"repokeeper\": {\n      \"command\": \"x\"\n    }\n  },\n  \"z\": 0\n}\n",
		},
		{
			name: "replace changes only the value bytes and keeps position",
			in:   ptr("{\n  \"b\": 1,\n  \"a\": \"old\",\n  \"c\": 3\n}"),
			edit: func(d *jsonDoc) error { return d.set([]string{"a"}, "new") },
			want: "{\n  \"b\": 1,\n  \"a\": \"new\",\n  \"c\": 3\n}",
		},
		{
			name: "replace keeps the original spacing around the colon",
			in:   ptr("{\n  \"a\" :   1\n}\n"),
			edit: func(d *jsonDoc) error { return d.set([]string{"a"}, 2) },
			want: "{\n  \"a\" :   2\n}\n",
		},
		{
			name: "remove first member",
			in:   ptr("{\n  \"a\": 1,\n  \"b\": 2,\n  \"c\": 3\n}\n"),
			edit: removeKeys("a"),
			want: "{\n  \"b\": 2,\n  \"c\": 3\n}\n",
		},
		{
			name: "remove middle member",
			in:   ptr("{\n  \"a\": 1,\n  \"b\": 2,\n  \"c\": 3\n}\n"),
			edit: removeKeys("b"),
			want: "{\n  \"a\": 1,\n  \"c\": 3\n}\n",
		},
		{
			name: "remove last member drops the preceding comma",
			in:   ptr("{\n  \"a\": 1,\n  \"b\": 2,\n  \"c\": 3\n}\n"),
			edit: removeKeys("c"),
			want: "{\n  \"a\": 1,\n  \"b\": 2\n}\n",
		},
		{
			name: "remove only member leaves an empty object",
			in:   ptr("{\n  \"mcpServers\": {\n    \"repokeeper\": {\n      \"command\": \"x\"\n    }\n  }\n}\n"),
			edit: removeKeys(claudeEntryPath...),
			want: "{\n  \"mcpServers\": {}\n}\n",
		},
		{
			name: "remove first member keeps the object's opening gap",
			in:   ptr("{\n  \"a\": 1,\n\n\t\"b\": 2\n}\n"),
			edit: removeKeys("a"),
			want: "{\n  \"b\": 2\n}\n",
		},
		{
			name: "remove middle member keeps the next member's own gap",
			in:   ptr("{\n  \"a\": 1,\n  \"repokeeper\": {},\n\n    \"c\": 3\n}\n"),
			edit: removeKeys("repokeeper"),
			want: "{\n  \"a\": 1,\n\n    \"c\": 3\n}\n",
		},
		{
			name: "remove drops every duplicate of the key",
			in:   ptr(`{"a": 1, "b": 2, "a": 3}`),
			edit: removeKeys("a"),
			want: `{"b": 2}`,
		},
		{
			name: "compact document stays compact",
			in:   ptr(`{"x":1,"mcpServers":{"other":{"command":"o"}}}`),
			edit: func(d *jsonDoc) error { return d.set(claudeEntryPath, testServer) },
			want: `{"x":1,"mcpServers":{"other":{"command":"o"},"repokeeper":{"command":"/bin/rk","args":["mcp"]}}}`,
		},
		{
			name: "compact insert into an empty object uses the document's colon",
			in:   ptr(`{"x":1,"mcpServers":{}}`),
			edit: func(d *jsonDoc) error { return d.set(claudeEntryPath, map[string]any{"command": "c"}) },
			want: `{"x":1,"mcpServers":{"repokeeper":{"command":"c"}}}`,
		},
		{
			name: "tab-indented document keeps tabs",
			in:   ptr("{\n\t\"a\": 1,\n\t\"mcpServers\": {}\n}\n"),
			edit: func(d *jsonDoc) error { return d.set(claudeEntryPath, map[string]any{"command": "c"}) },
			want: "{\n\t\"a\": 1,\n\t\"mcpServers\": {\n\t\t\"repokeeper\": {\n\t\t\t\"command\": \"c\"\n\t\t}\n\t}\n}\n",
		},
		{
			name: "structural characters inside strings are not mistaken for structure",
			in:   ptr(`{"k\"ey": "x, y} {z", "mcpServers": {"o": {"command": "a,b}"}}}`),
			edit: func(d *jsonDoc) error { return d.set(claudeEntryPath, map[string]any{"command": "c"}) },
			// The lone sibling has no leading whitespace to copy, so the new
			// member follows the comma directly; only our entry is new.
			want: `{"k\"ey": "x, y} {z", "mcpServers": {"o": {"command": "a,b}"},"repokeeper": {"command":"c"}}}`,
		},
		{
			name: "values are written without HTML escaping",
			in:   ptr("{}"),
			edit: func(d *jsonDoc) error { return d.set([]string{"cmd"}, "/opt/<a>&b") },
			want: "{\n  \"cmd\": \"/opt/<a>&b\"\n}",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc := loadTestJSONDoc(t, tc.in)
			if err := tc.edit(doc); err != nil {
				t.Fatalf("edit: %v", err)
			}
			if got := string(doc.raw); got != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

func removeKeys(keys ...string) func(*jsonDoc) error {
	return func(d *jsonDoc) error {
		removed, err := d.remove(keys...)
		if err == nil && !removed {
			return os.ErrNotExist
		}
		return err
	}
}

func TestJSONDocLookupUsesLastDuplicate(t *testing.T) {
	t.Parallel()
	doc := loadTestJSONDoc(t, ptr(`{"a": 1, "a": 2}`))
	m, ok, err := doc.lookup("a")
	if err != nil || !ok {
		t.Fatalf("lookup: ok=%v err=%v", ok, err)
	}
	if got := string(doc.value(m)); got != "2" {
		t.Fatalf("got %s, want the last duplicate (2)", got)
	}
}

func TestJSONDocDecodeMemberUsesLastDuplicate(t *testing.T) {
	t.Parallel()
	doc := loadTestJSONDoc(t, ptr(`{"mcpServers": {"repokeeper": {"command": 123, "args": ["x"], "command": "/bin/rk"}}}`))
	m, ok, err := doc.lookup(claudeEntryPath...)
	if err != nil || !ok {
		t.Fatalf("lookup: ok=%v err=%v", ok, err)
	}
	var srv claudeServer
	if err := doc.decodeMember(m, "mcpServers.repokeeper", &srv); err != nil {
		t.Fatalf("a stale earlier duplicate must not be decoded: %v", err)
	}
	if srv.Command != "/bin/rk" {
		t.Fatalf("command: got %q, want the last duplicate", srv.Command)
	}
}

func TestJSONDocRejectsNonObjectParent(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		`{"mcpServers": ["not", "an", "object"]}`,
		`{"mcpServers": "string"}`,
		`{"mcpServers": 3}`,
	} {
		doc := loadTestJSONDoc(t, ptr(in))
		if err := doc.set(claudeEntryPath, testServer); err == nil || !strings.Contains(err.Error(), "mcpServers is not a JSON object") {
			t.Errorf("set on %s: got err %v", in, err)
		}
		if _, _, err := doc.lookup(claudeEntryPath...); err == nil {
			t.Errorf("lookup on %s: expected error", in)
		}
		if string(doc.raw) != in {
			t.Errorf("document changed despite error: %s", doc.raw)
		}
	}
}

func TestLoadJSONDocRejectsUnfaithfulInput(t *testing.T) {
	t.Parallel()
	for name, in := range map[string]string{
		"malformed":         `{"a": `,
		"trailing value":    `{"a": 1} {"b": 2}`,
		"trailing garbage":  "{\"a\": 1}\nxyz",
		"top-level array":   `[1, 2]`,
		"top-level null":    `null`,
		"whitespace only":   " \n",
		"top-level string":  `"x"`,
		"unterminated text": `{"a": "b}`,
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := loadJSONDoc(path)
		if err == nil {
			t.Errorf("%s: expected parse error", name)
			continue
		}
		// The path is %q-quoted in the message, which doubles each backslash
		// on Windows, so look for the quoted form.
		if !strings.Contains(err.Error(), strconv.Quote(path)) {
			t.Errorf("%s: error %q does not name the path", name, err)
		}
	}
}

func TestJSONDocSaveSkipsUnchangedFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"a": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := loadJSONDoc(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(path), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) })
	// A write would need to create a temp file in the now read-only
	// directory; an unchanged document must not attempt one.
	if err := doc.save(0o600); err != nil {
		t.Fatalf("save of unchanged doc: %v", err)
	}
}
