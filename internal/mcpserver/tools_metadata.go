// SPDX-License-Identifier: MIT
package mcpserver

import (
	"context"
	"sort"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/skaphos/repokeeper/v2/internal/registry"
)

// --- get_repo_metadata ---

// repoCheckoutEntry locates one local checkout of the repository whose
// metadata get_repo_metadata returns. It is built from the machine-local
// registry, never from the metadata file, so the file stays machine-agnostic
// while a single call still both describes and locates the repo.
type repoCheckoutEntry struct {
	CheckoutID string `json:"checkout_id"`
	Path       string `json:"path"`
	// Status is the registry's stored path state: present, missing, or moved.
	Status    string `json:"status"`
	LastSeen  string `json:"last_seen,omitempty"`
	RemoteURL string `json:"remote_url"`
}

func (s *MCPServer) handleGetRepoMetadata(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	repoArg, err := req.RequireString("repo")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter: repo"), nil
	}

	reg := s.engine.Registry()
	entry, err := resolveRepo(reg, repoArg)
	if err != nil {
		return newToolError(err), nil
	}

	status, err := s.engine.InspectRepo(ctx, entry.Path)
	if err != nil {
		return newToolError(err), nil
	}

	// No metadata file is reported as metadata: null. An untyped nil keeps
	// that explicit rather than relying on a typed nil pointer marshalling
	// the same way.
	var metadata any
	if status.RepoMetadata != nil {
		metadata = status.RepoMetadata
	}

	// checkouts is a supplemental sibling of the primary metadata payload, so
	// the envelope stays a JSON object and existing readers of .metadata are
	// unaffected.
	envelope := newEnvelope("metadata", metadata)
	envelope["checkouts"] = repoCheckouts(reg, *entry)
	return newStructuredEnvelopeResult(envelope)
}

// repoCheckouts lists every registered checkout that shares resolved's
// repo_id, sorted by path (then checkout_id) so the order does not depend on
// registry file order. The result is never nil: an empty collection must
// marshal as [], not null.
//
// An entry with a blank repo_id has no identity to group by; matching on ""
// would sweep in every other identity-less entry, so it reports only itself.
func repoCheckouts(reg *registry.Registry, resolved registry.Entry) []repoCheckoutEntry {
	var matches []registry.Entry
	switch {
	case strings.TrimSpace(resolved.RepoID) == "":
		matches = []registry.Entry{resolved}
	case reg != nil:
		matches = reg.FindEntriesByRepoID(resolved.RepoID)
	}

	checkouts := make([]repoCheckoutEntry, 0, len(matches))
	for _, match := range matches {
		checkouts = append(checkouts, repoCheckoutEntry{
			// Always the effective ID resolveRepo accepts, so it round-trips.
			CheckoutID: match.EffectiveCheckoutID(),
			Path:       match.Path,
			Status:     string(match.Status),
			LastSeen:   observedTime(match.LastSeen),
			// Redacted strips any credentials embedded in the remote URL, as
			// list_repositories does.
			RemoteURL: match.Redacted().RemoteURL,
		})
	}
	sort.Slice(checkouts, func(i, j int) bool {
		if checkouts[i].Path != checkouts[j].Path {
			return checkouts[i].Path < checkouts[j].Path
		}
		return checkouts[i].CheckoutID < checkouts[j].CheckoutID
	})
	return checkouts
}

// --- get_authoritative_paths ---

type authoritativePathsResponse struct {
	Authoritative []string          `json:"authoritative"`
	LowValue      []string          `json:"low_value"`
	Entrypoints   map[string]string `json:"entrypoints"`
}

func (s *MCPServer) handleGetAuthoritativePaths(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	repoArg, err := req.RequireString("repo")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter: repo"), nil
	}

	reg := s.engine.Registry()
	entry, err := resolveRepo(reg, repoArg)
	if err != nil {
		return newToolError(err), nil
	}

	status, err := s.engine.InspectRepo(ctx, entry.Path)
	if err != nil {
		return newToolError(err), nil
	}

	if status.RepoMetadata == nil {
		return mcp.NewToolResultError("no repo metadata found for " + repoArg), nil
	}

	resp := authoritativePathsResponse{
		Authoritative: status.RepoMetadata.Paths.Authoritative,
		LowValue:      status.RepoMetadata.Paths.LowValue,
		Entrypoints:   status.RepoMetadata.Entrypoints,
	}
	return newStructuredResult("paths", resp)
}

// --- get_related_repositories ---

type relatedRepoEntry struct {
	RepoID       string `json:"repo_id"`
	Relationship string `json:"relationship,omitempty"`
	Path         string `json:"path,omitempty"`
	Status       string `json:"status,omitempty"`
}

func (s *MCPServer) handleGetRelatedRepositories(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	repoArg, err := req.RequireString("repo")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter: repo"), nil
	}

	reg := s.engine.Registry()
	entry, err := resolveRepo(reg, repoArg)
	if err != nil {
		return newToolError(err), nil
	}

	status, err := s.engine.InspectRepo(ctx, entry.Path)
	if err != nil {
		return newToolError(err), nil
	}

	if status.RepoMetadata == nil || len(status.RepoMetadata.RelatedRepos) == 0 {
		return newStructuredListResult("repositories", []relatedRepoEntry{})
	}

	entries := make([]relatedRepoEntry, 0, len(status.RepoMetadata.RelatedRepos))
	for _, rel := range status.RepoMetadata.RelatedRepos {
		re := relatedRepoEntry{
			RepoID:       rel.RepoID,
			Relationship: rel.Relationship,
		}
		if reg != nil {
			if related := reg.FindByRepoID(rel.RepoID); related != nil {
				re.Path = related.Path
				re.Status = string(related.Status)
			}
		}
		entries = append(entries, re)
	}

	return newStructuredListResult("repositories", entries)
}
