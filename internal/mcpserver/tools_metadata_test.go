// SPDX-License-Identifier: MIT

package mcpserver

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/skaphos/repokeeper/v2/internal/registry"
)

func checkoutTestPath(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.FromSlash(p))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// A repo with no registered checkouts must report [], not null, so an
// adapter's parse path is the same whether or not anything is checked out.
func TestRepoCheckoutsUnregisteredIsEmptyList(t *testing.T) {
	t.Parallel()

	other := registry.Entry{RepoID: "github.com/example/other", Path: checkoutTestPath(t, "/repos/other"), Status: registry.StatusPresent}
	tests := []struct {
		name string
		reg  *registry.Registry
	}{
		{"nil registry", nil},
		{"empty registry", &registry.Registry{}},
		{"only other repos", &registry.Registry{Entries: []registry.Entry{other}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := repoCheckouts(tc.reg, registry.Entry{RepoID: "github.com/example/unregistered"})
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != "[]" {
				t.Fatalf("checkouts = %s, want []", b)
			}
		})
	}
}

// An identity-less entry must not be grouped with every other identity-less
// entry by matching on the blank repo_id.
func TestRepoCheckoutsBlankRepoIDReportsOnlyItself(t *testing.T) {
	t.Parallel()

	self := registry.Entry{CheckoutID: "self", Path: checkoutTestPath(t, "/repos/self"), Status: registry.StatusPresent}
	reg := &registry.Registry{Entries: []registry.Entry{
		{CheckoutID: "stranger", Path: checkoutTestPath(t, "/repos/stranger"), Status: registry.StatusPresent},
		self,
	}}

	got := repoCheckouts(reg, self)
	if len(got) != 1 || got[0].CheckoutID != "self" || got[0].Path != self.Path {
		t.Fatalf("checkouts = %+v, want only the resolved entry", got)
	}
}
