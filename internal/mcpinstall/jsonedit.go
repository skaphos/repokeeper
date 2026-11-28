// SPDX-License-Identifier: MIT
package mcpinstall

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// jsonDoc edits a JSON config file that another program owns (~/.claude.json,
// .mcp.json, opencode.json) without re-serialising it.
//
// Every edit splices new bytes over the exact span of the one member it
// changes, so everything else (key order, number literals, string escapes,
// whitespace) stays byte-for-byte as the owning program wrote it. ADR-0008
// requires unrelated keys to be "preserved verbatim". A decode/re-encode round
// trip through map[string]any cannot do that: it sorts keys, rounds integers
// above 2^53 to the nearest float64, and re-escapes <, > and & (issue #405).
type jsonDoc struct {
	path  string
	raw   []byte
	orig  []byte // file contents as read; nil when the file did not exist
	style jsonStyle
}

// jsonStyle is the document's formatting, inferred from its first top-level
// member. It is used only where there is no neighbouring member to copy, such
// as an insertion into an empty object, and for indenting nested values.
type jsonStyle struct {
	unit    string // one level of indentation; "" when the document is compact
	colon   string // separator between a key and its value
	compact bool
}

// jsonMember is one name/value pair of a JSON object, located by byte offset.
type jsonMember struct {
	key        string // unescaped
	gapStart   int    // first byte after the preceding '{' or ','
	keyStart   int    // the key's opening quote
	keyEnd     int    // just past the key's closing quote
	valueStart int
	valueEnd   int // exclusive
}

// jsonObject is a scanned JSON object: the offsets of its braces and members.
type jsonObject struct {
	open, close int
	members     []jsonMember
}

// index returns the position of the last member named key, or -1. When a key
// is duplicated the last occurrence wins, matching encoding/json and
// JavaScript's JSON.parse.
func (o jsonObject) index(key string) int {
	for i := len(o.members) - 1; i >= 0; i-- {
		if o.members[i].key == key {
			return i
		}
	}
	return -1
}

// loadJSONDoc reads path as a top-level JSON object. A missing or empty file
// yields an empty object. A malformed file, trailing data after the object, or
// a top-level value that is not an object is a parse error that names the
// path: we refuse to rewrite a file we cannot edit faithfully.
func loadJSONDoc(path string) (*jsonDoc, error) {
	orig, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		orig = nil
	}
	raw := bytes.Clone(orig)
	if len(raw) == 0 {
		raw = []byte("{}\n")
	} else if err := validateJSONObject(raw); err != nil {
		return nil, fmt.Errorf("parse %q: %w", path, err)
	}
	d := &jsonDoc{path: path, raw: raw, orig: orig}
	root, err := d.root()
	if err != nil {
		return nil, err
	}
	d.style = inferJSONStyle(raw, root)
	return d, nil
}

// validateJSONObject reports whether raw is exactly one JSON object, with
// nothing but whitespace around it.
func validateJSONObject(raw []byte) error {
	if !json.Valid(raw) {
		// json.Valid gives no detail; Unmarshal reports where the input breaks,
		// including trailing data after the first value.
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return errors.New("invalid JSON")
	}
	if trimmed := bytes.TrimLeft(raw, jsonSpace); len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("top-level JSON value is not an object")
	}
	return nil
}

const jsonSpace = " \t\r\n"

func (d *jsonDoc) root() (jsonObject, error) {
	start := len(d.raw) - len(bytes.TrimLeft(d.raw, jsonSpace))
	end := len(bytes.TrimRight(d.raw, jsonSpace))
	return d.scan(start, end)
}

func (d *jsonDoc) scan(start, end int) (jsonObject, error) {
	obj, err := scanJSONObject(d.raw, start, end)
	if err != nil {
		return jsonObject{}, fmt.Errorf("parse %q: %w", d.path, err)
	}
	return obj, nil
}

// scanJSONObject locates the members of the object that occupies exactly
// doc[start:end]. The decoder's InputOffset gives each token's end; the gaps
// between tokens are found by skipping whitespace and separators directly.
func scanJSONObject(doc []byte, start, end int) (jsonObject, error) {
	dec := json.NewDecoder(bytes.NewReader(doc[start:end]))
	offset := func() int { return start + int(dec.InputOffset()) }

	tok, err := dec.Token()
	if err != nil {
		return jsonObject{}, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return jsonObject{}, errors.New("not a JSON object")
	}
	obj := jsonObject{open: offset() - 1}
	prevEnd := offset()
	for dec.More() {
		gapStart := prevEnd
		if i := skipJSONSpace(doc, prevEnd); i < end && doc[i] == ',' {
			gapStart = i + 1
		}
		keyStart := skipJSONSpace(doc, gapStart)
		tok, err := dec.Token()
		if err != nil {
			return jsonObject{}, err
		}
		key, ok := tok.(string)
		if !ok {
			return jsonObject{}, fmt.Errorf("expected object key, got %v", tok)
		}
		keyEnd := offset()
		colon := skipJSONSpace(doc, keyEnd)
		if colon >= end || doc[colon] != ':' {
			return jsonObject{}, fmt.Errorf("expected ':' after object key %q", key)
		}
		valueStart := skipJSONSpace(doc, colon+1)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return jsonObject{}, err
		}
		valueEnd := offset()
		obj.members = append(obj.members, jsonMember{
			key:        key,
			gapStart:   gapStart,
			keyStart:   keyStart,
			keyEnd:     keyEnd,
			valueStart: valueStart,
			valueEnd:   valueEnd,
		})
		prevEnd = valueEnd
	}
	if _, err := dec.Token(); err != nil {
		return jsonObject{}, err
	}
	obj.close = offset() - 1
	return obj, nil
}

func skipJSONSpace(doc []byte, i int) int {
	for i < len(doc) && strings.IndexByte(jsonSpace, doc[i]) >= 0 {
		i++
	}
	return i
}

func inferJSONStyle(raw []byte, root jsonObject) jsonStyle {
	style := jsonStyle{unit: "  ", colon: ": "}
	if len(root.members) == 0 {
		return style
	}
	first := root.members[0]
	style.colon = string(raw[first.keyEnd:first.valueStart])
	gap := raw[first.gapStart:first.keyStart]
	nl := bytes.LastIndexByte(gap, '\n')
	if nl < 0 {
		return jsonStyle{colon: style.colon, compact: true}
	}
	style.unit = strings.TrimPrefix(string(gap[nl+1:]), lineIndent(raw, root.open))
	return style
}

// lineIndent returns the leading whitespace of the line containing pos.
func lineIndent(raw []byte, pos int) string {
	start := bytes.LastIndexByte(raw[:pos], '\n') + 1
	end := start
	for end < pos && (raw[end] == ' ' || raw[end] == '\t') {
		end++
	}
	return string(raw[start:end])
}

func (d *jsonDoc) value(m jsonMember) []byte { return d.raw[m.valueStart:m.valueEnd] }

// objectAt returns the object reached by descending through keys from the
// root. It reports false when any key is absent or its value is null, and an
// error when a value on the way is present but not an object.
func (d *jsonDoc) objectAt(keys ...string) (jsonObject, bool, error) {
	obj, err := d.root()
	if err != nil {
		return jsonObject{}, false, err
	}
	for i, k := range keys {
		idx := obj.index(k)
		if idx < 0 {
			return jsonObject{}, false, nil
		}
		m := obj.members[idx]
		v := d.value(m)
		if isJSONNull(v) {
			return jsonObject{}, false, nil
		}
		if v[0] != '{' {
			return jsonObject{}, false, d.notObject(keys[:i+1], v)
		}
		if obj, err = d.scan(m.valueStart, m.valueEnd); err != nil {
			return jsonObject{}, false, err
		}
	}
	return obj, true, nil
}

// lookup returns the member at keys, which must name at least one key.
func (d *jsonDoc) lookup(keys ...string) (jsonMember, bool, error) {
	parent, ok, err := d.objectAt(keys[:len(keys)-1]...)
	if err != nil || !ok {
		return jsonMember{}, false, err
	}
	idx := parent.index(keys[len(keys)-1])
	if idx < 0 {
		return jsonMember{}, false, nil
	}
	return parent.members[idx], true, nil
}

// decodeMember unmarshals m's value, which must be an object, into dst. field
// names the member in error messages.
//
// Duplicate keys collapse to their last occurrence first, matching the rest
// of the editor: decoding the object straight into a struct would assign
// every occurrence in turn, so a stale "command": 123 before the real value
// would be a type error. Only the decode sees the collapsed object; the file
// is never rewritten with it.
func (d *jsonDoc) decodeMember(m jsonMember, field string, dst any) error {
	v := d.value(m)
	if v[0] != '{' {
		return fmt.Errorf("parse %q: %s is not a JSON object (got %s)", d.path, field, jsonKind(v))
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(v, &fields); err != nil {
		return fmt.Errorf("parse %q: %s: %w", d.path, field, err)
	}
	collapsed, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("parse %q: %s: %w", d.path, field, err)
	}
	if err := json.Unmarshal(collapsed, dst); err != nil {
		return fmt.Errorf("parse %q: %s: %w", d.path, field, err)
	}
	return nil
}

// set writes v at keys, creating any missing (or null) parent objects.
// An existing member keeps its position and only its value bytes change.
func (d *jsonDoc) set(keys []string, v any) error {
	obj, err := d.root()
	if err != nil {
		return err
	}
	for i, k := range keys {
		rest := nestJSON(keys[i+1:], v)
		idx := obj.index(k)
		if idx < 0 {
			return d.insertMember(obj, k, rest)
		}
		m := obj.members[idx]
		val := d.value(m)
		if i == len(keys)-1 || isJSONNull(val) {
			return d.replaceValue(m, rest)
		}
		if val[0] != '{' {
			return d.notObject(keys[:i+1], val)
		}
		if obj, err = d.scan(m.valueStart, m.valueEnd); err != nil {
			return err
		}
	}
	return nil
}

// remove deletes the member at keys, including any duplicate occurrences, and
// reports whether anything was removed.
func (d *jsonDoc) remove(keys ...string) (bool, error) {
	removed := false
	for {
		parent, ok, err := d.objectAt(keys[:len(keys)-1]...)
		if err != nil || !ok {
			return removed, err
		}
		idx := parent.index(keys[len(keys)-1])
		if idx < 0 {
			return removed, nil
		}
		d.removeMember(parent, idx)
		removed = true
	}
}

// jsonField is one key RepoKeeper owns inside its entry. A nil value means
// the key must be absent.
type jsonField struct {
	key   string
	value any
}

// writeJSONEntry writes RepoKeeper's entry at entryPath. When an object entry
// already exists, each of fields is set in place (or deleted, for a nil value)
// and every other key in the entry is left alone, so keys the user added
// survive a reinstall. Otherwise fresh is written as the whole entry; its
// field order is the order a new entry gets.
func writeJSONEntry(doc *jsonDoc, entryPath []string, fields []jsonField, fresh any) error {
	m, ok, err := doc.lookup(entryPath...)
	if err != nil {
		return err
	}
	if !ok || doc.value(m)[0] != '{' {
		return doc.set(entryPath, fresh)
	}
	for _, f := range fields {
		keyPath := append(slices.Clone(entryPath), f.key)
		if f.value == nil {
			if _, err := doc.remove(keyPath...); err != nil {
				return err
			}
			continue
		}
		if err := doc.set(keyPath, f.value); err != nil {
			return err
		}
	}
	return nil
}

// save writes the document atomically, creating the parent directory. It is a
// no-op when no edit changed the file's bytes.
func (d *jsonDoc) save(mode fs.FileMode) error {
	if d.orig != nil && bytes.Equal(d.raw, d.orig) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(d.path), 0o755); err != nil {
		return err
	}
	return WriteAtomic(d.path, d.raw, mode)
}

func (d *jsonDoc) insertMember(obj jsonObject, key string, v any) error {
	name, err := encodeJSONValue(key, "", "")
	if err != nil {
		return err
	}
	if n := len(obj.members); n > 0 {
		// Copy the last member's leading whitespace and colon so the new
		// member is laid out like its siblings.
		last := obj.members[n-1]
		val, err := d.encodeFor(last, v)
		if err != nil {
			return err
		}
		var b bytes.Buffer
		b.WriteByte(',')
		b.Write(d.raw[last.gapStart:last.keyStart])
		b.Write(name)
		b.Write(d.raw[last.keyEnd:last.valueStart])
		b.Write(val)
		d.splice(last.valueEnd, last.valueEnd, b.Bytes())
		return nil
	}
	if d.style.compact || d.style.unit == "" {
		val, err := encodeJSONValue(v, "", "")
		if err != nil {
			return err
		}
		d.splice(obj.open+1, obj.close, concatBytes(name, []byte(d.style.colon), val))
		return nil
	}
	base := lineIndent(d.raw, obj.open)
	indent := base + d.style.unit
	val, err := encodeJSONValue(v, indent, d.style.unit)
	if err != nil {
		return err
	}
	d.splice(obj.open+1, obj.close, concatBytes(
		[]byte("\n"+indent), name, []byte(d.style.colon), val, []byte("\n"+base)))
	return nil
}

func (d *jsonDoc) replaceValue(m jsonMember, v any) error {
	val, err := d.encodeFor(m, v)
	if err != nil {
		return err
	}
	d.splice(m.valueStart, m.valueEnd, val)
	return nil
}

func (d *jsonDoc) removeMember(obj jsonObject, idx int) {
	m := obj.members[idx]
	switch {
	case len(obj.members) == 1:
		// Leave an empty object, as JSON.stringify would write it.
		d.splice(obj.open+1, obj.close, nil)
	case idx == 0:
		// First member: the gap after '{' is the object's opening layout, so
		// keep it and drop the key, value, comma and the next member's gap;
		// the next member becomes first and takes over the opening gap.
		d.splice(m.keyStart, obj.members[1].keyStart, nil)
	case idx < len(obj.members)-1:
		// Middle member: drop its own leading gap, key, value and trailing
		// comma, stopping where the next member's gap starts, so the next
		// member keeps its own leading whitespace (a blank line, a tab, ...).
		d.splice(m.gapStart, obj.members[idx+1].gapStart, nil)
	default:
		// Last member: drop the preceding comma along with it.
		d.splice(obj.members[idx-1].valueEnd, m.valueEnd, nil)
	}
}

// encodeFor encodes v for the value slot of member m: indented to m's line
// when m starts its own line, compact otherwise.
func (d *jsonDoc) encodeFor(m jsonMember, v any) ([]byte, error) {
	gap := d.raw[m.gapStart:m.keyStart]
	nl := bytes.LastIndexByte(gap, '\n')
	if nl < 0 || d.style.compact {
		return encodeJSONValue(v, "", "")
	}
	return encodeJSONValue(v, string(gap[nl+1:]), d.style.unit)
}

func (d *jsonDoc) splice(from, to int, b []byte) {
	out := make([]byte, 0, len(d.raw)-(to-from)+len(b))
	out = append(out, d.raw[:from]...)
	out = append(out, b...)
	d.raw = append(out, d.raw[to:]...)
}

func (d *jsonDoc) notObject(keys []string, v []byte) error {
	return fmt.Errorf("parse %q: %s is not a JSON object (got %s)", d.path, strings.Join(keys, "."), jsonKind(v))
}

// encodeJSONValue encodes v without HTML escaping, so <, > and & in a command
// path or argument stay literal rather than becoming < and so on, matching
// how Claude Code and OpenCode write their files. With a non-empty unit, nested
// lines start with prefix; the first line never does, because it continues
// the line holding the key.
func encodeJSONValue(v any, prefix, unit string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if unit != "" {
		enc.SetIndent(prefix, unit)
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// nestJSON wraps v in one single-key object per key, outermost first.
func nestJSON(keys []string, v any) any {
	for i := len(keys) - 1; i >= 0; i-- {
		v = map[string]any{keys[i]: v}
	}
	return v
}

func isJSONNull(v []byte) bool { return string(v) == "null" }

func jsonKind(v []byte) string {
	switch v[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	default:
		return "number"
	}
}

func concatBytes(parts ...[]byte) []byte {
	return bytes.Join(parts, nil)
}
