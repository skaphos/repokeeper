// SPDX-License-Identifier: MIT
package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/types"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/skaphos/repokeeper/v2/internal/config"
	"github.com/skaphos/repokeeper/v2/internal/contract"
	"github.com/skaphos/repokeeper/v2/internal/engine"
	"github.com/skaphos/repokeeper/v2/internal/mcpserver"
	"github.com/skaphos/repokeeper/v2/internal/model"
	"github.com/skaphos/repokeeper/v2/internal/registry"
)

// --- mock engine ---

type mockEngine struct {
	cfg           *config.Config
	reg           *registry.Registry
	inspectResult *model.RepoStatus
	inspectErr    error
	statusResult  *model.StatusReport
	statusErr     error

	// Mutation tracking
	syncResult       []engine.SyncResult
	syncErr          error
	scanResult       []model.RepoStatus
	scanErr          error
	scanFunc         func(engine.ScanOptions) ([]model.RepoStatus, error)
	deleteRepoCalled bool
	deleteRepoArg    string
	deleteRepoErr    error
	cloneCalled      bool
	cloneErr         error
	cloneURL         string
	clonePath        string
	// cloneRegistersAs makes CloneAndRegister append a registry entry for the
	// cloned repo under this ID, which is what the real engine does on success.
	// Left empty the mock clones nothing, and handleAddRepository's lookup can
	// only ever fall through to repo_id "unknown" -- so any spec asserting a
	// real repo_id has to opt in here.
	cloneRegistersAs string
	reloadFromDisk   bool
	reloadErr        error
}

func (e *mockEngine) Status(_ context.Context, opts engine.StatusOptions) (*model.StatusReport, error) {
	if e.statusErr != nil {
		return nil, e.statusErr
	}
	if e.statusResult != nil {
		// Apply filter if FilterMissing requested — simulates engine behavior.
		if opts.Filter == engine.FilterDirty {
			var filtered []model.RepoStatus
			for _, r := range e.statusResult.Repos {
				if r.Worktree != nil && r.Worktree.Dirty {
					filtered = append(filtered, r)
				}
			}
			return &model.StatusReport{GeneratedAt: e.statusResult.GeneratedAt, Repos: filtered}, nil
		}
		return e.statusResult, nil
	}
	return &model.StatusReport{GeneratedAt: time.Now()}, nil
}
func (e *mockEngine) Sync(_ context.Context, opts engine.SyncOptions) ([]engine.SyncResult, error) {
	if e.syncErr != nil {
		return nil, e.syncErr
	}
	if e.syncResult != nil {
		return e.syncResult, nil
	}
	return []engine.SyncResult{}, nil
}
func (e *mockEngine) ExecuteSyncPlanWithCallbacks(_ context.Context, plan []engine.SyncResult, _ engine.SyncOptions, _ engine.SyncStartCallback, _ engine.SyncResultCallback) ([]engine.SyncResult, error) {
	if e.syncErr != nil {
		return nil, e.syncErr
	}
	// Simulate execution: mark planned items as executed.
	results := make([]engine.SyncResult, len(plan))
	for i, p := range plan {
		results[i] = p
		results[i].Planned = false
		results[i].OK = true
		results[i].Outcome = engine.SyncOutcomeFetched
	}
	return results, nil
}
func (e *mockEngine) InspectRepo(_ context.Context, path string) (*model.RepoStatus, error) {
	if e.inspectErr != nil {
		return nil, e.inspectErr
	}
	if e.inspectResult != nil {
		return e.inspectResult, nil
	}
	return &model.RepoStatus{
		RepoID: "github.com/example/alpha",
		Path:   path,
		Head:   model.Head{Branch: "main"},
		Tracking: model.Tracking{
			Upstream: "origin/main",
			Status:   model.TrackingEqual,
		},
	}, nil
}
func (e *mockEngine) DeleteRepo(_ context.Context, repo string, _ string, _ bool) error {
	e.deleteRepoCalled = true
	e.deleteRepoArg = repo
	return e.deleteRepoErr
}
func (e *mockEngine) CloneAndRegister(_ context.Context, remoteURL, targetPath, _ string, _ bool) error {
	e.cloneCalled = true
	e.cloneURL = remoteURL
	e.clonePath = targetPath
	if e.cloneErr != nil {
		return e.cloneErr
	}
	if e.cloneRegistersAs != "" && e.reg != nil {
		e.reg.Entries = append(e.reg.Entries, registry.Entry{
			RepoID:    e.cloneRegistersAs,
			Path:      targetPath,
			RemoteURL: remoteURL,
			Type:      "checkout",
			Status:    registry.StatusPresent,
			LastSeen:  time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC),
		})
	}
	return nil
}
func (e *mockEngine) Scan(_ context.Context, opts engine.ScanOptions) ([]model.RepoStatus, error) {
	if e.scanErr != nil {
		return nil, e.scanErr
	}
	if e.scanFunc != nil {
		return e.scanFunc(opts)
	}
	if e.scanResult != nil {
		return e.scanResult, nil
	}
	return []model.RepoStatus{}, nil
}
func (e *mockEngine) Registry() *registry.Registry { return e.reg }
func (e *mockEngine) Config() *config.Config       { return e.cfg }

func (e *mockEngine) ReloadConfig(path string) error {
	if e.reloadErr != nil {
		return e.reloadErr
	}
	if !e.reloadFromDisk {
		return nil
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	e.cfg = cfg
	e.reg = cfg.Registry
	return nil
}

var _ mcpserver.EngineAPI = (*mockEngine)(nil)

// --- helpers ---

func callTool(srv *mcpserver.MCPServer, name string, args map[string]any) (*mcp.CallToolResult, error) {
	st := srv.Inner().GetTool(name)
	Expect(st).NotTo(BeNil(), "tool %q not registered", name)

	req := mcp.CallToolRequest{}
	req.Params.Name = name
	req.Params.Arguments = args
	return st.Handler(context.Background(), req)
}

// rawResultJSON returns the tool result's text content verbatim, including the
// adapter contract envelope. Use it to assert on the envelope itself.
func rawResultJSON(result *mcp.CallToolResult) []byte {
	Expect(result).NotTo(BeNil())
	Expect(result.Content).NotTo(BeEmpty())
	tc, ok := result.Content[0].(mcp.TextContent)
	Expect(ok).To(BeTrue(), "expected TextContent, got %T", result.Content[0])
	return []byte(tc.Text)
}

// resultJSON returns the tool's *payload*, unwrapping the contract envelope.
//
// Every adapter-facing result is now `{"apiVersion": ..., "<key>": <payload>}`,
// so the raw text no longer decodes into the payload struct a caller expects.
// Unwrapping here keeps the assertions in each spec about the payload, which is
// what they are actually testing; envelope behaviour is asserted separately in
// the contract specs rather than repeated in every tool spec.
func resultJSON(result *mcp.CallToolResult) []byte {
	raw := rawResultJSON(result)

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return raw
	}
	if _, versioned := envelope["apiVersion"]; !versioned {
		return raw
	}
	// Picking "the" payload is only deterministic when there is exactly one.
	// A tool with supplemental fields (get_repo_metadata's checkouts) must be
	// read by key with resultField instead of letting map order decide.
	Expect(envelope).To(HaveLen(2), "resultJSON needs a single-payload envelope; use resultField for supplemental fields")
	for key, payload := range envelope {
		if key != "apiVersion" {
			return payload
		}
	}
	return raw
}

// resultField returns one named field of the contract envelope from the text
// content, for tools whose envelope carries more than one field.
func resultField(result *mcp.CallToolResult, key string) []byte {
	var envelope map[string]json.RawMessage
	Expect(json.Unmarshal(rawResultJSON(result), &envelope)).To(Succeed())
	var version string
	Expect(json.Unmarshal(envelope["apiVersion"], &version)).To(Succeed())
	Expect(version).To(Equal(contract.APIVersion))
	field, ok := envelope[key]
	Expect(ok).To(BeTrue(), "envelope missing field %q", key)
	return field
}

func structuredContentMap(result *mcp.CallToolResult) map[string]any {
	Expect(result).NotTo(BeNil())
	Expect(result.StructuredContent).NotTo(BeNil())
	structured, ok := result.StructuredContent.(map[string]any)
	Expect(ok).To(BeTrue(), "expected map structured content, got %T", result.StructuredContent)
	return structured
}

// structuredPayloadMap returns the tool's payload from structured content,
// unwrapping the contract envelope. Specs asserting on a tool's own fields want
// this; specs asserting on the envelope want structuredContentMap.
func structuredPayloadMap(result *mcp.CallToolResult) map[string]any {
	structured := structuredContentMap(result)
	Expect(structured).To(HaveKey("apiVersion"), "adapter-facing result is missing the contract apiVersion")
	Expect(structured["apiVersion"]).To(Equal(contract.APIVersion))
	// As in resultJSON, map order must not choose between several fields.
	Expect(structured).To(HaveLen(2), "structuredPayloadMap needs a single-payload envelope")

	for key, payload := range structured {
		if key == "apiVersion" {
			continue
		}
		asMap, ok := payload.(map[string]any)
		Expect(ok).To(BeTrue(), "expected object payload under %q, got %T", key, payload)
		return asMap
	}
	Fail("structured content carried no payload alongside apiVersion")
	return nil
}

// structuredContractMap flattens a result for the per-tool contract table,
// which mixes two shapes: list tools whose payload key sits beside apiVersion
// in the envelope, and object tools whose asserted fields live one level down
// inside the payload. Merging both levels lets the table name a field without
// caring which shape its tool uses.
func structuredContractMap(result *mcp.CallToolResult) map[string]any {
	structured := structuredContentMap(result)
	Expect(structured).To(HaveKey("apiVersion"), "adapter-facing result is missing the contract apiVersion")
	Expect(structured["apiVersion"]).To(Equal(contract.APIVersion))

	merged := make(map[string]any, len(structured))
	for key, value := range structured {
		merged[key] = value
		if key == "apiVersion" {
			continue
		}
		if inner, ok := value.(map[string]any); ok {
			for innerKey, innerValue := range inner {
				merged[innerKey] = innerValue
			}
		}
	}
	return merged
}

func structuredListJSON(result *mcp.CallToolResult, key string) []byte {
	structured := structuredContentMap(result)
	payload, ok := structured[key]
	Expect(ok).To(BeTrue(), "expected structured content key %q", key)
	b, err := json.Marshal(payload)
	Expect(err).NotTo(HaveOccurred())
	return b
}

// newInitializedClient starts an in-process client against srv and completes
// the MCP initialize handshake, returning the client and the context its calls
// must use. The in-process transport marshals every request and response
// through JSON, so calls made with this client exercise the serialized wire
// shape -- unlike callTool, which invokes the handler directly and sees the
// raw Go values.
func newInitializedClient(srv *mcpserver.MCPServer, name string) (*client.Client, context.Context) {
	c, err := client.NewInProcessClient(srv.Inner())
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { _ = c.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	DeferCleanup(cancel)
	Expect(c.Start(ctx)).To(Succeed())

	initReq := mcp.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcp.Implementation{Name: name, Version: "1.0.0"}
	_, err = c.Initialize(ctx, initReq)
	Expect(err).NotTo(HaveOccurred())

	return c, ctx
}

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

// --- test data ---

func newTestRegistry() *registry.Registry {
	return &registry.Registry{
		UpdatedAt: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC),
		Entries: []registry.Entry{
			{
				RepoID:      "github.com/example/alpha",
				Path:        fixturePath("/home/user/repos/alpha"),
				RemoteURL:   "git@github.com:example/alpha.git",
				Type:        "checkout",
				Labels:      map[string]string{"team": "platform", "env": "prod"},
				Annotations: map[string]string{"note": "primary service"},
				Status:      registry.StatusPresent,
				LastSeen:    time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC),
			},
			{
				RepoID:    "github.com/example/beta",
				Path:      fixturePath("/home/user/repos/beta"),
				RemoteURL: "git@github.com:example/beta.git",
				Type:      "checkout",
				Labels:    map[string]string{"team": "data"},
				Status:    registry.StatusPresent,
				LastSeen:  time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC),
			},
			{
				RepoID:   "github.com/example/gamma",
				Path:     fixturePath("/home/user/repos/gamma"),
				Type:     "mirror",
				Status:   registry.StatusMissing,
				LastSeen: time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC),
			},
		},
	}
}

// useSiblingCheckouts makes alpha a two-checkout repo: the original prod
// checkout plus a dev checkout of the same repo_id listed first, so a
// repo_id-only lookup would hand prod the dev checkout's metadata and vice
// versa.
func useSiblingCheckouts(eng *mockEngine) {
	devPath := fixturePath("/home/user/dev/alpha")
	eng.reg.Entries = append([]registry.Entry{{
		RepoID:      "github.com/example/alpha",
		Path:        devPath,
		Type:        "checkout",
		Labels:      map[string]string{"env": "dev"},
		Annotations: map[string]string{"note": "scratch checkout"},
		Status:      registry.StatusPresent,
	}}, eng.reg.Entries...)
	eng.statusResult = &model.StatusReport{
		GeneratedAt: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC),
		Repos: []model.RepoStatus{
			{RepoID: "github.com/example/alpha", Path: devPath, Type: "checkout"},
			{RepoID: "github.com/example/alpha", Path: fixturePath("/home/user/repos/alpha"), Type: "checkout"},
		},
	}
}

func newTestConfig() *config.Config {
	cfg := config.DefaultConfig()
	cfg.Exclude = []string{"**/node_modules/**"}
	return &cfg
}

func newTestStatusReport() *model.StatusReport {
	return &model.StatusReport{
		GeneratedAt: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC),
		Repos: []model.RepoStatus{
			{
				RepoID: "github.com/example/alpha",
				Path:   fixturePath("/home/user/repos/alpha"),
				Type:   "checkout",
				Labels: map[string]string{"runtime": "go"},
				Head:   model.Head{Branch: "main"},
				Worktree: &model.Worktree{
					Dirty:     true,
					Untracked: 1,
				},
				Tracking: model.Tracking{
					Upstream: "origin/main",
					Status:   model.TrackingAhead,
					Ahead:    intPtr(2),
				},
				RepoMetadata: &model.RepoMetadata{
					Name:        "Alpha Service",
					Labels:      map[string]string{"runtime": "go"},
					Entrypoints: map[string]string{"main": "cmd/alpha/main.go", "config": "config/"},
					Paths: model.RepoMetadataPaths{
						Authoritative: []string{"cmd/", "internal/", "pkg/"},
						LowValue:      []string{"vendor/", "testdata/"},
					},
					RelatedRepos: []model.RepoMetadataRelatedRepo{
						{RepoID: "github.com/example/beta", Relationship: "dependency"},
						{RepoID: "github.com/example/unknown", Relationship: "upstream"},
					},
				},
			},
			{
				RepoID: "github.com/example/beta",
				Path:   fixturePath("/home/user/repos/beta"),
				Type:   "checkout",
				Head:   model.Head{Branch: "develop"},
				Worktree: &model.Worktree{
					Dirty: false,
				},
				Tracking: model.Tracking{
					Upstream: "origin/develop",
					Status:   model.TrackingEqual,
				},
			},
		},
	}
}

// --- specs ---

var _ = Describe("MCPServer", func() {
	var (
		eng *mockEngine
		srv *mcpserver.MCPServer
	)

	var tmpDir string

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "mcpserver-test-*")
		Expect(err).NotTo(HaveOccurred())
		eng = &mockEngine{
			cfg: newTestConfig(),
			reg: newTestRegistry(),
		}
		cfgPath := filepath.Join(tmpDir, ".repokeeper.yaml")
		srv = mcpserver.New(eng, cfgPath, "0.1.0-test", nil)
	})

	AfterEach(func() {
		if tmpDir != "" {
			_ = os.RemoveAll(tmpDir)
		}
	})

	It("creates a server with all registered tools", func() {
		Expect(srv.Inner()).NotTo(BeNil())
		tools := srv.Inner().ListTools()
		// Phase 1 tools
		Expect(tools).To(HaveKey("list_repositories"))
		Expect(tools).To(HaveKey("get_repository_context"))
		Expect(tools).To(HaveKey("get_workspace_config"))
		// Phase 2 tools
		Expect(tools).To(HaveKey("build_workspace_inventory"))
		Expect(tools).To(HaveKey("select_repositories"))
		Expect(tools).To(HaveKey("get_repo_metadata"))
		Expect(tools).To(HaveKey("get_authoritative_paths"))
		Expect(tools).To(HaveKey("get_related_repositories"))
		// Phase 3 tools
		Expect(tools).To(HaveKey("scan_workspace"))
		Expect(tools).To(HaveKey("plan_sync"))
		Expect(tools).To(HaveKey("execute_sync"))
		Expect(tools).To(HaveKey("set_labels"))
		Expect(tools).To(HaveKey("add_repository"))
		Expect(tools).To(HaveKey("remove_repository"))
	})

	It("publishes explicit string item schemas for array mutation inputs", func() {
		tools := srv.Inner().ListTools()

		rootsSchema, ok := tools["scan_workspace"].Tool.InputSchema.Properties["roots"].(map[string]any)
		Expect(ok).To(BeTrue())
		Expect(rootsSchema["type"]).To(Equal("array"))
		rootsItems, ok := rootsSchema["items"].(map[string]any)
		Expect(ok).To(BeTrue())
		Expect(rootsItems["type"]).To(Equal("string"))

		removeSchema, ok := tools["set_labels"].Tool.InputSchema.Properties["remove"].(map[string]any)
		Expect(ok).To(BeTrue())
		Expect(removeSchema["type"]).To(Equal("array"))
		removeItems, ok := removeSchema["items"].(map[string]any)
		Expect(ok).To(BeTrue())
		Expect(removeItems["type"]).To(Equal("string"))

		setSchema, ok := tools["set_labels"].Tool.InputSchema.Properties["set"].(map[string]any)
		Expect(ok).To(BeTrue())
		Expect(setSchema["type"]).To(Equal("object"))
		additionalProperties, ok := setSchema["additionalProperties"].(map[string]any)
		Expect(ok).To(BeTrue())
		Expect(additionalProperties["type"]).To(Equal("string"))
	})

	It("publishes execute_sync confirm as a required boolean safety gate", func() {
		tool := srv.Inner().ListTools()["execute_sync"].Tool

		Expect(tool.InputSchema.Required).To(ContainElement("confirm"))
		confirmSchema, ok := tool.InputSchema.Properties["confirm"].(map[string]any)
		Expect(ok).To(BeTrue())
		Expect(confirmSchema["type"]).To(Equal("boolean"))
	})

	// --- Phase 1 tools ---

	Describe("list_repositories", func() {
		It("returns all repos when no filters given", func() {
			result, err := callTool(srv, "list_repositories", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())

			var structuredRepos []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "repositories"), &structuredRepos)).To(Succeed())
			Expect(structuredRepos).To(Equal(repos))
			Expect(repos).To(HaveLen(3))
			Expect(repos[0]["last_seen"]).To(Equal("2026-04-01T12:00:00Z"))
		})

		It("returns empty wrapped repositories when filters match nothing", func() {
			result, err := callTool(srv, "list_repositories", map[string]any{
				"label_selector": "team=missing",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos).To(BeEmpty())

			var structuredRepos []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "repositories"), &structuredRepos)).To(Succeed())
			Expect(structuredRepos).To(Equal(repos))
		})

		It("formats last_seen in UTC RFC3339", func() {
			eng.reg.Entries[0].LastSeen = time.Date(2026, 4, 1, 7, 0, 0, 0, time.FixedZone("CDT", -5*60*60))

			result, err := callTool(srv, "list_repositories", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos[0]["last_seen"]).To(Equal("2026-04-01T12:00:00Z"))
		})

		It("filters by status", func() {
			result, err := callTool(srv, "list_repositories", map[string]any{
				"status": "missing",
			})
			Expect(err).NotTo(HaveOccurred())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos).To(HaveLen(1))
			Expect(repos[0]["repo_id"]).To(Equal("github.com/example/gamma"))
		})

		It("filters by label selector", func() {
			result, err := callTool(srv, "list_repositories", map[string]any{
				"label_selector": "team=platform",
			})
			Expect(err).NotTo(HaveOccurred())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos).To(HaveLen(1))
			Expect(repos[0]["repo_id"]).To(Equal("github.com/example/alpha"))
		})

		It("returns error for invalid label selector", func() {
			result, err := callTool(srv, "list_repositories", map[string]any{
				"label_selector": "bad key=1",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("returns error when registry is nil", func() {
			eng.reg = nil
			result, err := callTool(srv, "list_repositories", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})
	})

	Describe("get_repository_context", func() {
		It("returns repo context for valid repo_id", func() {
			result, err := callTool(srv, "get_repository_context", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp["repo_id"]).To(Equal("github.com/example/alpha"))
			Expect(resp["path"]).To(Equal(fixturePath("/home/user/repos/alpha")))
		})

		It("returns error when repo parameter is missing", func() {
			result, err := callTool(srv, "get_repository_context", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("returns error for unknown repo", func() {
			result, err := callTool(srv, "get_repository_context", map[string]any{
				"repo": "nonexistent/repo",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("merges registry labels with status labels", func() {
			eng.inspectResult = &model.RepoStatus{
				RepoID: "github.com/example/alpha",
				Path:   fixturePath("/home/user/repos/alpha"),
				Labels: map[string]string{"runtime": "go"},
				Head:   model.Head{Branch: "main"},
			}

			result, err := callTool(srv, "get_repository_context", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			labels := resp["labels"].(map[string]any)
			// Registry labels (team, env) + status label (runtime)
			Expect(labels).To(HaveKey("team"))
			Expect(labels).To(HaveKey("env"))
			Expect(labels).To(HaveKey("runtime"))
		})

		// InspectRepo reports live Git state only, so checkout_id and type must
		// come from the registry entry the selector resolved to.
		It("reports the registered checkout_id and type of each checkout", func() {
			mirrorPath := fixturePath("/home/user/mirrors/alpha")
			devPath := fixturePath("/home/user/dev/alpha")
			eng.reg.Entries = append(eng.reg.Entries,
				registry.Entry{RepoID: "github.com/example/alpha", CheckoutID: "alpha-mirror", Path: mirrorPath, Type: "mirror", Status: registry.StatusPresent},
				registry.Entry{RepoID: "github.com/example/alpha", CheckoutID: "alpha-dev", Path: devPath, Type: "checkout", Status: registry.StatusPresent},
			)

			for _, want := range []struct{ repo, checkoutID, path, repoType string }{
				{repo: mirrorPath, checkoutID: "alpha-mirror", path: mirrorPath, repoType: "mirror"},
				{repo: "alpha-mirror", checkoutID: "alpha-mirror", path: mirrorPath, repoType: "mirror"},
				{repo: devPath, checkoutID: "alpha-dev", path: devPath, repoType: "checkout"},
				// No stored ID: the one derived from the path is reported.
				{repo: fixturePath("/home/user/repos/alpha"), checkoutID: "alpha", path: fixturePath("/home/user/repos/alpha"), repoType: "checkout"},
			} {
				By(want.repo)
				result, err := callTool(srv, "get_repository_context", map[string]any{"repo": want.repo})
				Expect(err).NotTo(HaveOccurred())
				Expect(result.IsError).To(BeFalse(), "%v", result.Content)

				var resp map[string]any
				Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
				Expect(resp).To(HaveKeyWithValue("path", want.path))
				Expect(resp).To(HaveKeyWithValue("checkout_id", want.checkoutID))
				Expect(resp).To(HaveKeyWithValue("type", want.repoType))
			}
		})

		It("omits type when the registry does not record one", func() {
			eng.reg.Entries[0].Type = ""

			result, err := callTool(srv, "get_repository_context", map[string]any{"repo": "github.com/example/alpha"})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse(), "%v", result.Content)

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp).To(HaveKeyWithValue("checkout_id", "alpha"))
			Expect(resp).NotTo(HaveKey("type"))
		})
	})

	Describe("get_workspace_config", func() {
		It("shares required config fields with the resource, including empty excludes", func() {
			eng.cfg.Exclude = nil
			eng.cfg.BranchPolicy.ProtectedPatterns = []string{"release/*"}
			eng.cfg.BranchPolicy.BaseBranch = "develop"
			eng.cfg.BranchPolicy.StaleDays = 14
			eng.cfg.BranchPolicy.RequireMerged = false
			result, err := callTool(srv, "get_workspace_config", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())
			var tool map[string]json.RawMessage
			Expect(json.Unmarshal(resultJSON(result), &tool)).To(Succeed())
			resourceText := expectResourceSuccess(srv.Inner().HandleMessage(context.Background(), resourceReadMessage("repokeeper://config")))
			var resource map[string]json.RawMessage
			Expect(json.Unmarshal([]byte(resourceText), &resource)).To(Succeed())
			for _, field := range []string{"apiVersion", "kind", "exclude", "registry_stale_days", "defaults", "branch_policy"} {
				Expect(tool).To(HaveKey(field))
				Expect(tool[field]).To(MatchJSON(string(resource[field])), field)
			}
			Expect(tool["exclude"]).To(MatchJSON("[]"))
			Expect(tool).To(HaveKey("config_path"))
			Expect(tool).To(HaveKey("repo_count"))
		})

		It("returns config with defaults", func() {
			result, err := callTool(srv, "get_workspace_config", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp["config_path"]).To(HaveSuffix(".repokeeper.yaml"))
			Expect(resp["repo_count"]).To(BeNumerically("==", 3))
			Expect(resp["registry_stale_days"]).To(BeNumerically("==", 30))

			defaults := resp["defaults"].(map[string]any)
			Expect(defaults["remote_name"]).To(Equal("origin"))
			Expect(defaults["main_branch"]).To(Equal("main"))
		})

		It("returns error when config is nil", func() {
			eng.cfg = nil
			result, err := callTool(srv, "get_workspace_config", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("reloads config and registry changes made after server startup", func() {
			cfgPath := filepath.Join(tmpDir, ".repokeeper.yaml")
			eng.cfg.Registry = eng.reg
			Expect(config.Save(eng.cfg, cfgPath)).To(Succeed())

			onDisk, err := config.Load(cfgPath)
			Expect(err).NotTo(HaveOccurred())
			onDisk.Exclude = []string{"**/manually-added/**"}
			onDisk.Registry.Entries = onDisk.Registry.Entries[:2]
			Expect(config.Save(onDisk, cfgPath)).To(Succeed())
			eng.reloadFromDisk = true

			result, err := callTool(srv, "get_workspace_config", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp["exclude"]).To(ConsistOf("**/manually-added/**"))
			Expect(resp["repo_count"]).To(BeNumerically("==", 2))
		})
	})

	// --- Phase 2 tools ---

	Describe("build_workspace_inventory", func() {
		BeforeEach(func() {
			eng.statusResult = newTestStatusReport()
		})

		It("returns all repos when no filter given", func() {
			result, err := callTool(srv, "build_workspace_inventory", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp["generated_at"]).NotTo(BeEmpty())
			repos := resp["repos"].([]any)
			Expect(repos).To(HaveLen(2))
		})

		It("filters by health filter", func() {
			result, err := callTool(srv, "build_workspace_inventory", map[string]any{
				"filter": "dirty",
			})
			Expect(err).NotTo(HaveOccurred())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			repos := resp["repos"].([]any)
			Expect(repos).To(HaveLen(1))
			first := repos[0].(map[string]any)
			Expect(first["repo_id"]).To(Equal("github.com/example/alpha"))
		})

		It("filters by label selector post-status", func() {
			result, err := callTool(srv, "build_workspace_inventory", map[string]any{
				"label_selector": "team=platform",
			})
			Expect(err).NotTo(HaveOccurred())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			// alpha has team=platform in registry, enriched onto status labels
			repos := resp["repos"].([]any)
			Expect(repos).To(HaveLen(1))
			first := repos[0].(map[string]any)
			Expect(first["repo_id"]).To(Equal("github.com/example/alpha"))
		})

		It("enriches with registry annotations", func() {
			result, err := callTool(srv, "build_workspace_inventory", map[string]any{
				"label_selector": "team=platform",
			})
			Expect(err).NotTo(HaveOccurred())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			repos := resp["repos"].([]any)
			first := repos[0].(map[string]any)
			annotations := first["annotations"].(map[string]any)
			Expect(annotations["note"]).To(Equal("primary service"))
		})

		It("returns error when engine status fails", func() {
			eng.statusErr = fmt.Errorf("engine failure")
			result, err := callTool(srv, "build_workspace_inventory", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("returns error for invalid label selector", func() {
			result, err := callTool(srv, "build_workspace_inventory", map[string]any{
				"label_selector": "bad key=1",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("labels and selects each checkout by its own registry entry", func() {
			useSiblingCheckouts(eng)
			result, err := callTool(srv, "build_workspace_inventory", map[string]any{
				"label_selector": "env=prod",
			})
			Expect(err).NotTo(HaveOccurred())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			repos := resp["repos"].([]any)
			Expect(repos).To(HaveLen(1))
			prod := repos[0].(map[string]any)
			Expect(prod["path"]).To(Equal(fixturePath("/home/user/repos/alpha")))
			Expect(prod["annotations"]).To(HaveKeyWithValue("note", "primary service"))

			result, err = callTool(srv, "build_workspace_inventory", map[string]any{
				"label_selector": "env=dev",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			repos = resp["repos"].([]any)
			Expect(repos).To(HaveLen(1))
			dev := repos[0].(map[string]any)
			Expect(dev["path"]).To(Equal(fixturePath("/home/user/dev/alpha")))
			Expect(dev["annotations"]).To(HaveKeyWithValue("note", "scratch checkout"))
		})

		It("leaves a checkout without its own registry entry unlabelled", func() {
			eng.statusResult = &model.StatusReport{
				GeneratedAt: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC),
				Repos: []model.RepoStatus{
					{RepoID: "github.com/example/alpha", Path: fixturePath("/home/user/elsewhere/alpha")},
				},
			}
			result, err := callTool(srv, "build_workspace_inventory", nil)
			Expect(err).NotTo(HaveOccurred())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			repos := resp["repos"].([]any)
			Expect(repos).To(HaveLen(1))
			entry := repos[0].(map[string]any)
			Expect(entry).NotTo(HaveKey("labels"))
			Expect(entry).NotTo(HaveKey("annotations"))
		})
	})

	Describe("select_repositories", func() {
		BeforeEach(func() {
			eng.statusResult = newTestStatusReport()
		})

		It("returns all repos when no selectors given", func() {
			result, err := callTool(srv, "select_repositories", nil)
			Expect(err).NotTo(HaveOccurred())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())

			var structuredRepos []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "repositories"), &structuredRepos)).To(Succeed())
			Expect(structuredRepos).To(Equal(repos))
			Expect(repos).To(HaveLen(2))
			Expect(repos[0]["match_reason"]).To(Equal("all"))
		})

		It("returns empty wrapped repositories when no repos match", func() {
			result, err := callTool(srv, "select_repositories", map[string]any{
				"name_match": "missing",
			})
			Expect(err).NotTo(HaveOccurred())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos).To(BeEmpty())

			var structuredRepos []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "repositories"), &structuredRepos)).To(Succeed())
			Expect(structuredRepos).To(Equal(repos))
		})

		It("filters by label selector", func() {
			result, err := callTool(srv, "select_repositories", map[string]any{
				"label_selector": "team=data",
			})
			Expect(err).NotTo(HaveOccurred())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos).To(HaveLen(1))
			Expect(repos[0]["repo_id"]).To(Equal("github.com/example/beta"))
		})

		It("filters by name match", func() {
			result, err := callTool(srv, "select_repositories", map[string]any{
				"name_match": "alpha",
			})
			Expect(err).NotTo(HaveOccurred())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos).To(HaveLen(1))
			Expect(repos[0]["repo_id"]).To(Equal("github.com/example/alpha"))
			Expect(repos[0]["match_reason"]).To(ContainSubstring("name:alpha"))
		})

		It("combines label and name filters", func() {
			result, err := callTool(srv, "select_repositories", map[string]any{
				"label_selector": "team=platform",
				"name_match":     "alpha",
			})
			Expect(err).NotTo(HaveOccurred())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos).To(HaveLen(1))
			Expect(repos[0]["match_reason"]).To(ContainSubstring("label:"))
			Expect(repos[0]["match_reason"]).To(ContainSubstring("name:"))
		})

		It("returns error for invalid field selector", func() {
			result, err := callTool(srv, "select_repositories", map[string]any{
				"field_selector": "invalid.field=x",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("returns error when engine status fails", func() {
			eng.statusErr = fmt.Errorf("engine failure")
			result, err := callTool(srv, "select_repositories", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("does not select a sibling checkout through another checkout's labels", func() {
			useSiblingCheckouts(eng)
			result, err := callTool(srv, "select_repositories", map[string]any{
				"label_selector": "env=prod",
			})
			Expect(err).NotTo(HaveOccurred())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos).To(HaveLen(1))
			Expect(repos[0]["path"]).To(Equal(fixturePath("/home/user/repos/alpha")))
		})
	})

	Describe("get_repo_metadata", func() {
		It("returns metadata when present", func() {
			eng.inspectResult = &model.RepoStatus{
				RepoID: "github.com/example/alpha",
				Path:   fixturePath("/home/user/repos/alpha"),
				Head:   model.Head{Branch: "main"},
				RepoMetadata: &model.RepoMetadata{
					Name:   "Alpha Service",
					Labels: map[string]string{"runtime": "go"},
				},
			}

			result, err := callTool(srv, "get_repo_metadata", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var resp map[string]any
			Expect(json.Unmarshal(resultField(result, "metadata"), &resp)).To(Succeed())
			Expect(resp["name"]).To(Equal("Alpha Service"))
		})

		It("returns null when no metadata exists", func() {
			eng.inspectResult = &model.RepoStatus{
				RepoID: "github.com/example/alpha",
				Path:   fixturePath("/home/user/repos/alpha"),
				Head:   model.Head{Branch: "main"},
			}

			result, err := callTool(srv, "get_repo_metadata", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			text := string(resultField(result, "metadata"))
			Expect(text).To(Equal("null"))
			// Missing metadata does not hide where the repo is checked out.
			Expect(structuredContentMap(result)).To(HaveKeyWithValue("checkouts", HaveLen(1)))
		})

		It("locates the single checkout of a registered repo", func() {
			result, err := callTool(srv, "get_repo_metadata", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			// The whole envelope is one JSON object with metadata and checkouts
			// as siblings; checkouts must never leak into the metadata payload.
			var envelope map[string]json.RawMessage
			Expect(json.Unmarshal(rawResultJSON(result), &envelope)).To(Succeed())
			Expect(envelope).To(HaveLen(3))
			Expect(envelope).To(HaveKey("apiVersion"))
			Expect(envelope).To(HaveKey("metadata"))

			var checkouts []map[string]any
			Expect(json.Unmarshal(resultField(result, "checkouts"), &checkouts)).To(Succeed())
			Expect(checkouts).To(Equal([]map[string]any{{
				"checkout_id": "alpha",
				"path":        fixturePath("/home/user/repos/alpha"),
				"status":      "present",
				"last_seen":   "2026-04-01T12:00:00Z",
				"remote_url":  "git@github.com:example/alpha.git",
			}}))
		})

		It("reports the registry's missing status and omits an unknown last_seen", func() {
			eng.reg.Entries[2].LastSeen = time.Time{}

			result, err := callTool(srv, "get_repo_metadata", map[string]any{
				"repo": "github.com/example/gamma",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var checkouts []map[string]any
			Expect(json.Unmarshal(resultField(result, "checkouts"), &checkouts)).To(Succeed())
			Expect(checkouts).To(HaveLen(1))
			Expect(checkouts[0]).To(HaveKeyWithValue("status", "missing"))
			Expect(checkouts[0]).To(HaveKeyWithValue("remote_url", ""))
			Expect(checkouts[0]).NotTo(HaveKey("last_seen"))
		})

		It("redacts credentials embedded in a checkout's remote URL", func() {
			eng.reg.Entries[0].RemoteURL = "https://user:s3cret@github.com/example/alpha.git"

			result, err := callTool(srv, "get_repo_metadata", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())
			Expect(string(rawResultJSON(result))).NotTo(ContainSubstring("s3cret"))
		})

		It("lists every checkout of the repo, sorted by path, whichever one is asked for", func() {
			// The dev checkout is registered first but sorts after the prod
			// one, so registry order cannot be what decides the output order.
			devPath := fixturePath("/home/user/zz-dev/alpha")
			eng.reg.Entries = append([]registry.Entry{{
				RepoID:     "github.com/example/alpha",
				CheckoutID: "alpha-dev",
				Path:       devPath,
				RemoteURL:  "git@github.com:example/alpha.git",
				Type:       "checkout",
				Status:     registry.StatusMoved,
				LastSeen:   time.Date(2026, 4, 2, 8, 30, 0, 0, time.UTC),
			}}, eng.reg.Entries...)

			want := []map[string]any{
				{
					"checkout_id": "alpha",
					"path":        fixturePath("/home/user/repos/alpha"),
					"status":      "present",
					"last_seen":   "2026-04-01T12:00:00Z",
					"remote_url":  "git@github.com:example/alpha.git",
				},
				{
					"checkout_id": "alpha-dev",
					"path":        devPath,
					"status":      "moved",
					"last_seen":   "2026-04-02T08:30:00Z",
					"remote_url":  "git@github.com:example/alpha.git",
				},
			}
			// A bare repo_id is ambiguous with two checkouts, so each one is
			// selected by its own unambiguous identifier.
			for _, repo := range []string{"alpha-dev", fixturePath("/home/user/repos/alpha")} {
				By(repo)
				result, err := callTool(srv, "get_repo_metadata", map[string]any{"repo": repo})
				Expect(err).NotTo(HaveOccurred())
				Expect(result.IsError).To(BeFalse(), "%v", result.Content)

				var checkouts []map[string]any
				Expect(json.Unmarshal(resultField(result, "checkouts"), &checkouts)).To(Succeed())
				Expect(checkouts).To(Equal(want))
			}
		})

		It("resolves a bare checkout name and locates its checkout", func() {
			eng.reg.Entries[1].CheckoutID = "beta"

			result, err := callTool(srv, "get_repo_metadata", map[string]any{"repo": "beta"})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse(), "%v", result.Content)

			var checkouts []map[string]any
			Expect(json.Unmarshal(resultField(result, "checkouts"), &checkouts)).To(Succeed())
			Expect(checkouts).To(HaveLen(1))
			Expect(checkouts[0]).To(HaveKeyWithValue("checkout_id", "beta"))
			Expect(checkouts[0]).To(HaveKeyWithValue("path", fixturePath("/home/user/repos/beta")))
		})

		It("accepts an advertised checkout_id back from a legacy registry with no stored IDs", func() {
			// An inline config registry skips registry.Load, so its entries carry
			// no checkout_id; the response advertises path-derived IDs instead,
			// and those must resolve on the follow-up call.
			for _, e := range eng.reg.Entries {
				Expect(e.CheckoutID).To(BeEmpty(), "fixture must be a legacy registry")
			}

			first, err := callTool(srv, "get_repo_metadata", map[string]any{"repo": "github.com/example/alpha"})
			Expect(err).NotTo(HaveOccurred())
			Expect(first.IsError).To(BeFalse(), "%v", first.Content)
			var checkouts []map[string]any
			Expect(json.Unmarshal(resultField(first, "checkouts"), &checkouts)).To(Succeed())
			Expect(checkouts).To(HaveLen(1))
			advertised, ok := checkouts[0]["checkout_id"].(string)
			Expect(ok).To(BeTrue())
			Expect(advertised).NotTo(BeEmpty())

			second, err := callTool(srv, "get_repo_metadata", map[string]any{"repo": advertised})
			Expect(err).NotTo(HaveOccurred())
			Expect(second.IsError).To(BeFalse(), "advertised checkout_id %q did not resolve: %v", advertised, second.Content)
			Expect(json.Unmarshal(resultField(second, "checkouts"), &checkouts)).To(Succeed())
			Expect(checkouts).To(ConsistOf(HaveKeyWithValue("path", fixturePath("/home/user/repos/alpha"))))
			// Resolution is read-only: the registry still holds no stored IDs.
			for _, e := range eng.reg.Entries {
				Expect(e.CheckoutID).To(BeEmpty())
			}
		})

		It("returns error when repo parameter is missing", func() {
			result, err := callTool(srv, "get_repo_metadata", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("returns error for unknown repo", func() {
			result, err := callTool(srv, "get_repo_metadata", map[string]any{
				"repo": "nonexistent/repo",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})
	})

	Describe("get_authoritative_paths", func() {
		It("returns paths and entrypoints from metadata", func() {
			eng.inspectResult = &model.RepoStatus{
				RepoID: "github.com/example/alpha",
				Path:   fixturePath("/home/user/repos/alpha"),
				Head:   model.Head{Branch: "main"},
				RepoMetadata: &model.RepoMetadata{
					Entrypoints: map[string]string{"main": "cmd/alpha/main.go"},
					Paths: model.RepoMetadataPaths{
						Authoritative: []string{"cmd/", "internal/"},
						LowValue:      []string{"vendor/"},
					},
				},
			}

			result, err := callTool(srv, "get_authoritative_paths", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			auth := resp["authoritative"].([]any)
			Expect(auth).To(ContainElement("cmd/"))
			Expect(auth).To(ContainElement("internal/"))

			low := resp["low_value"].([]any)
			Expect(low).To(ContainElement("vendor/"))

			entry := resp["entrypoints"].(map[string]any)
			Expect(entry["main"]).To(Equal("cmd/alpha/main.go"))
		})

		It("returns error when no metadata exists", func() {
			eng.inspectResult = &model.RepoStatus{
				RepoID: "github.com/example/alpha",
				Path:   fixturePath("/home/user/repos/alpha"),
				Head:   model.Head{Branch: "main"},
			}

			result, err := callTool(srv, "get_authoritative_paths", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("returns error when repo parameter is missing", func() {
			result, err := callTool(srv, "get_authoritative_paths", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})
	})

	Describe("get_related_repositories", func() {
		It("returns related repos with registry cross-reference", func() {
			eng.inspectResult = &model.RepoStatus{
				RepoID: "github.com/example/alpha",
				Path:   fixturePath("/home/user/repos/alpha"),
				Head:   model.Head{Branch: "main"},
				RepoMetadata: &model.RepoMetadata{
					RelatedRepos: []model.RepoMetadataRelatedRepo{
						{RepoID: "github.com/example/beta", Relationship: "dependency"},
						{RepoID: "github.com/example/unknown", Relationship: "upstream"},
					},
				},
			}

			result, err := callTool(srv, "get_related_repositories", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())

			var structuredRepos []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "repositories"), &structuredRepos)).To(Succeed())
			Expect(structuredRepos).To(Equal(repos))
			Expect(repos).To(HaveLen(2))

			// beta is in the registry — should have path and status
			Expect(repos[0]["repo_id"]).To(Equal("github.com/example/beta"))
			Expect(repos[0]["relationship"]).To(Equal("dependency"))
			Expect(repos[0]["path"]).To(Equal(fixturePath("/home/user/repos/beta")))
			Expect(repos[0]["status"]).To(Equal("present"))

			// unknown is not in the registry — path and status should be empty
			Expect(repos[1]["repo_id"]).To(Equal("github.com/example/unknown"))
			Expect(repos[1]["relationship"]).To(Equal("upstream"))
			Expect(repos[1]).NotTo(HaveKey("path"))
		})

		It("returns empty array when no metadata", func() {
			eng.inspectResult = &model.RepoStatus{
				RepoID: "github.com/example/alpha",
				Path:   fixturePath("/home/user/repos/alpha"),
				Head:   model.Head{Branch: "main"},
			}

			result, err := callTool(srv, "get_related_repositories", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos).To(BeEmpty())

			var structuredRepos []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "repositories"), &structuredRepos)).To(Succeed())
			Expect(structuredRepos).To(Equal(repos))
		})

		It("returns empty array when metadata has no related repos", func() {
			eng.inspectResult = &model.RepoStatus{
				RepoID:       "github.com/example/alpha",
				Path:         fixturePath("/home/user/repos/alpha"),
				Head:         model.Head{Branch: "main"},
				RepoMetadata: &model.RepoMetadata{Name: "Alpha"},
			}

			result, err := callTool(srv, "get_related_repositories", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())

			var repos []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &repos)).To(Succeed())
			Expect(repos).To(BeEmpty())

			var structuredRepos []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "repositories"), &structuredRepos)).To(Succeed())
			Expect(structuredRepos).To(Equal(repos))
		})

		It("returns error when repo parameter is missing", func() {
			result, err := callTool(srv, "get_related_repositories", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})
	})

	// --- MCP Resources ---

	Describe("resources", func() {
		It("serves config resource", func() {
			response := srv.Inner().HandleMessage(
				context.Background(),
				resourceReadMessage("repokeeper://config"),
			)

			text := expectResourceSuccess(response)
			var cfg map[string]any
			Expect(json.Unmarshal([]byte(text), &cfg)).To(Succeed())
			Expect(cfg).To(HaveKey("exclude"))
		})

		It("serves registry resource", func() {
			response := srv.Inner().HandleMessage(
				context.Background(),
				resourceReadMessage("repokeeper://registry"),
			)

			text := expectResourceSuccess(response)
			var reg map[string]any
			Expect(json.Unmarshal([]byte(text), &reg)).To(Succeed())
			Expect(reg).To(HaveKey("repos"))
		})

		It("serves repo entry resource by repo_id", func() {
			response := srv.Inner().HandleMessage(
				context.Background(),
				resourceReadMessage("repokeeper://repo/github.com/example/alpha"),
			)

			text := expectResourceSuccess(response)
			var entry map[string]any
			Expect(json.Unmarshal([]byte(text), &entry)).To(Succeed())
			Expect(entry["repo_id"]).To(Equal("github.com/example/alpha"))
			Expect(entry["path"]).To(Equal(fixturePath("/home/user/repos/alpha")))
		})

		It("returns error for unknown repo resource", func() {
			response := srv.Inner().HandleMessage(
				context.Background(),
				resourceReadMessage("repokeeper://repo/nonexistent/repo"),
			)
			expectResourceError(response)
		})

		It("serves repo metadata resource", func() {
			eng.inspectResult = &model.RepoStatus{
				RepoID: "github.com/example/alpha",
				Path:   fixturePath("/home/user/repos/alpha"),
				Head:   model.Head{Branch: "main"},
				RepoMetadata: &model.RepoMetadata{
					Name: "Alpha Service",
				},
			}

			response := srv.Inner().HandleMessage(
				context.Background(),
				resourceReadMessage("repokeeper://repo/github.com/example/alpha/metadata"),
			)

			text := expectResourceSuccess(response)
			var meta map[string]any
			Expect(json.Unmarshal([]byte(text), &meta)).To(Succeed())
			Expect(meta["name"]).To(Equal("Alpha Service"))
		})

		It("returns error for repo metadata when no metadata exists", func() {
			eng.inspectResult = &model.RepoStatus{
				RepoID: "github.com/example/alpha",
				Path:   fixturePath("/home/user/repos/alpha"),
				Head:   model.Head{Branch: "main"},
			}

			response := srv.Inner().HandleMessage(
				context.Background(),
				resourceReadMessage("repokeeper://repo/github.com/example/alpha/metadata"),
			)
			expectResourceError(response)
		})

		It("returns error when config is nil for config resource", func() {
			eng.cfg = nil
			response := srv.Inner().HandleMessage(
				context.Background(),
				resourceReadMessage("repokeeper://config"),
			)
			expectResourceError(response)
		})

		It("returns error when registry is nil for registry resource", func() {
			eng.reg = nil
			response := srv.Inner().HandleMessage(
				context.Background(),
				resourceReadMessage("repokeeper://registry"),
			)
			expectResourceError(response)
		})
	})

	// --- Phase 3: Mutation tools ---

	Describe("scan_workspace", func() {
		It("returns scan results", func() {
			eng.scanResult = []model.RepoStatus{
				{RepoID: "github.com/example/alpha", Path: fixturePath("/home/user/repos/alpha")},
				{RepoID: "github.com/example/beta", Path: fixturePath("/home/user/repos/beta")},
			}

			result, err := callTool(srv, "scan_workspace", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp["discovered"]).To(BeNumerically("==", 2))
			repos := resp["repos"].([]any)
			Expect(repos).To(HaveLen(2))
		})

		It("returns error when scan fails", func() {
			eng.scanErr = fmt.Errorf("scan failure")
			result, err := callTool(srv, "scan_workspace", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("rejects non-string roots items", func() {
			result, err := callTool(srv, "scan_workspace", map[string]any{
				"roots": []any{fixturePath("/home/user/repos"), 1},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())

			text := string(resultJSON(result))
			Expect(text).To(ContainSubstring(`argument "roots" item 1 must be a string`))
		})

		It("counts additions independently from pruning and reports current missing entries", func() {
			now := time.Now()
			eng.reg = &registry.Registry{Entries: []registry.Entry{
				{RepoID: "github.com/example/existing", CheckoutID: "existing", Path: "/repos/existing", Status: registry.StatusPresent, LastSeen: now},
				{RepoID: "github.com/example/stale", Path: "/repos/stale", Status: registry.StatusMissing, LastSeen: now.Add(-60 * 24 * time.Hour)},
				{RepoID: "github.com/example/recent-missing", Path: "/repos/recent-missing", Status: registry.StatusMissing, LastSeen: now.Add(-7 * 24 * time.Hour)},
			}}
			eng.cfg = newTestConfig()
			eng.cfg.RegistryStaleDays = 30
			eng.scanFunc = func(_ engine.ScanOptions) ([]model.RepoStatus, error) {
				eng.reg.Entries[0].Path = "/repos/existing-moved"
				eng.reg.Entries = append(eng.reg.Entries, registry.Entry{
					RepoID: "github.com/example/new",
					Path:   "/repos/new",
					Status: registry.StatusPresent,
				})
				return []model.RepoStatus{{RepoID: "github.com/example/new", Path: "/repos/new"}}, nil
			}

			result, err := callTool(srv, "scan_workspace", map[string]any{"prune_stale": true})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp["new"]).To(BeNumerically("==", 1))
			Expect(resp["pruned"]).To(BeNumerically("==", 1))
			Expect(resp["missing"]).To(BeNumerically("==", 1))
		})

		It("uses and preserves config edits made after server startup", func() {
			cfgPath := filepath.Join(tmpDir, ".repokeeper.yaml")
			eng.cfg.Registry = eng.reg
			Expect(config.Save(eng.cfg, cfgPath)).To(Succeed())

			onDisk, err := config.Load(cfgPath)
			Expect(err).NotTo(HaveOccurred())
			onDisk.Exclude = []string{"**/manually-added/**"}
			Expect(config.Save(onDisk, cfgPath)).To(Succeed())
			eng.reloadFromDisk = true
			eng.scanFunc = func(opts engine.ScanOptions) ([]model.RepoStatus, error) {
				if len(opts.Exclude) != 1 || opts.Exclude[0] != "**/manually-added/**" {
					return nil, fmt.Errorf("scan used stale excludes: %v", opts.Exclude)
				}
				concurrentEdit, err := config.Load(cfgPath)
				if err != nil {
					return nil, err
				}
				concurrentEdit.Exclude = []string{"**/edited-during-scan/**"}
				if err := config.Save(concurrentEdit, cfgPath); err != nil {
					return nil, err
				}
				return []model.RepoStatus{}, nil
			}

			result, err := callTool(srv, "scan_workspace", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			reloaded, err := config.Load(cfgPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(reloaded.Exclude).To(Equal([]string{"**/edited-during-scan/**"}))
		})
	})

	Describe("plan_sync", func() {
		BeforeEach(func() {
			eng.syncResult = []engine.SyncResult{
				{RepoID: "github.com/example/alpha", Path: fixturePath("/home/user/repos/alpha"), Action: "fetch --all --prune", Outcome: engine.SyncOutcomePlannedFetch, OK: true, Planned: true, Error: "dry-run", RemoteTrackingRefs: model.RemoteTrackingRefStatus{StaleCount: 1, Stale: []string{"origin/merged"}}},
			}
		})

		It("returns dry-run plan", func() {
			result, err := callTool(srv, "plan_sync", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var entries []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &entries)).To(Succeed())

			var structuredEntries []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "plan"), &structuredEntries)).To(Succeed())
			Expect(structuredEntries).To(Equal(entries))
			Expect(entries).To(HaveLen(1))
			Expect(entries[0]["planned"]).To(BeTrue())
			Expect(entries[0]).To(HaveKeyWithValue("ok", true))
			Expect(entries[0]).NotTo(HaveKey("error"))
			Expect(entries[0]["repo_id"]).To(Equal("github.com/example/alpha"))
			refs := entries[0]["remote_tracking_refs"].(map[string]any)
			Expect(refs["stale_count"]).To(BeNumerically("==", 1))
		})

		It("preserves skip and failure reasons without marking them planned", func() {
			eng.syncResult = []engine.SyncResult{
				{RepoID: "missing", Path: "/missing", Outcome: engine.SyncOutcomeSkippedMissing, Error: engine.SyncErrorMissing},
				{RepoID: "dirty", Path: "/dirty", Outcome: engine.SyncOutcomeSkippedLocalUpdate, OK: true, Planned: true, Action: "fetch", Error: "skipped-local-update: dirty working tree", SkipReason: "dirty working tree"},
			}
			result, err := callTool(srv, "plan_sync", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())
			var entries []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "plan"), &entries)).To(Succeed())
			Expect(entries).To(HaveLen(2))
			Expect(entries[0]).To(HaveKeyWithValue("planned", false))
			Expect(entries[0]).To(HaveKeyWithValue("ok", false))
			Expect(entries[0]).To(HaveKeyWithValue("error", "missing"))
			Expect(entries[1]).To(HaveKeyWithValue("planned", false))
			Expect(entries[1]).To(HaveKeyWithValue("ok", true))
			Expect(entries[1]).To(HaveKeyWithValue("skip_reason", "dirty working tree"))
			Expect(entries[1]).To(HaveKeyWithValue("action", "fetch"))
		})

		It("rejects unsupported sync label filters instead of silently widening the target set", func() {
			for _, tool := range []string{"plan_sync", "execute_sync"} {
				result, err := callTool(srv, tool, map[string]any{"label_selector": "env=prod", "confirm": true})
				Expect(err).NotTo(HaveOccurred())
				Expect(result.IsError).To(BeTrue(), tool)
				Expect(string(resultJSON(result))).To(ContainSubstring("label_selector is not supported"))
			}
		})

		It("returns empty wrapped plan when there are no sync actions", func() {
			eng.syncResult = nil

			result, err := callTool(srv, "plan_sync", nil)
			Expect(err).NotTo(HaveOccurred())

			var entries []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &entries)).To(Succeed())
			Expect(entries).To(BeEmpty())

			var structuredEntries []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "plan"), &structuredEntries)).To(Succeed())
			Expect(structuredEntries).To(Equal(entries))
		})

		It("returns error when sync fails", func() {
			eng.syncErr = fmt.Errorf("sync failure")
			result, err := callTool(srv, "plan_sync", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		// Finding 2: an unknown/typo filter must be rejected in the handler,
		// not passed to the engine (where it fails open and syncs ALL repos).
		It("rejects an unknown filter", func() {
			result, err := callTool(srv, "plan_sync", map[string]any{
				"filter": "drity",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
			Expect(string(resultJSON(result))).To(ContainSubstring("invalid filter"))
		})
	})

	Describe("execute_sync", func() {
		BeforeEach(func() {
			eng.syncResult = []engine.SyncResult{
				{RepoID: "github.com/example/alpha", Path: fixturePath("/home/user/repos/alpha"), Action: "fetch --all --prune", Outcome: engine.SyncOutcomeFetched, Planned: true},
			}
		})

		It("rejects without confirm=true", func() {
			result, err := callTool(srv, "execute_sync", map[string]any{
				"confirm": false,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())

			text := string(resultJSON(result))
			Expect(text).To(ContainSubstring("safety gate"))
		})

		It("rejects when confirm is missing", func() {
			result, err := callTool(srv, "execute_sync", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())

			text := string(resultJSON(result))
			Expect(text).To(ContainSubstring(`required argument "confirm" not found`))
		})

		It("rejects non-boolean confirm values", func() {
			result, err := callTool(srv, "execute_sync", map[string]any{
				"confirm": "true",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())

			text := string(resultJSON(result))
			Expect(text).To(ContainSubstring(`argument "confirm" must be a boolean`))
		})

		It("executes sync with confirm=true", func() {
			result, err := callTool(srv, "execute_sync", map[string]any{
				"confirm": true,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var entries []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &entries)).To(Succeed())

			var structuredEntries []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "results"), &structuredEntries)).To(Succeed())
			Expect(structuredEntries).To(Equal(entries))
			Expect(entries).To(HaveLen(1))
			Expect(entries[0]["ok"]).To(BeTrue())
			Expect(entries[0]["outcome"]).To(Equal("fetched"))
		})

		It("returns empty wrapped results when execution plan is empty", func() {
			eng.syncResult = nil

			result, err := callTool(srv, "execute_sync", map[string]any{
				"confirm": true,
			})
			Expect(err).NotTo(HaveOccurred())

			var entries []map[string]any
			Expect(json.Unmarshal(resultJSON(result), &entries)).To(Succeed())
			Expect(entries).To(BeEmpty())

			var structuredEntries []map[string]any
			Expect(json.Unmarshal(structuredListJSON(result, "results"), &structuredEntries)).To(Succeed())
			Expect(structuredEntries).To(Equal(entries))
		})

		It("returns error when sync fails", func() {
			eng.syncErr = fmt.Errorf("sync failure")
			result, err := callTool(srv, "execute_sync", map[string]any{
				"confirm": true,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		// Finding 2: execute_sync{filter:"drity",force:true,push_local:true}
		// must be rejected rather than force-push every repo.
		It("rejects an unknown filter even with confirm=true", func() {
			result, err := callTool(srv, "execute_sync", map[string]any{
				"confirm":    true,
				"filter":     "drity",
				"force":      true,
				"push_local": true,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
			Expect(string(resultJSON(result))).To(ContainSubstring("invalid filter"))
		})
	})

	Describe("set_labels", func() {
		It("returns an empty labels object after removing the last label", func() {
			entry := eng.reg.FindByRepoID("github.com/example/alpha")
			entry.Labels = map[string]string{"probe": "value"}
			for range 2 {
				result, err := callTool(srv, "set_labels", map[string]any{
					"repo": "github.com/example/alpha", "remove": []any{"probe"},
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(result.IsError).To(BeFalse())
				var response map[string]json.RawMessage
				Expect(json.Unmarshal(resultJSON(result), &response)).To(Succeed())
				Expect(response).To(HaveKey("labels"))
				Expect(response["labels"]).To(MatchJSON("{}"))
				// Response normalization must not change the persisted nil-map convention.
				Expect(entry.Labels).To(BeNil())
			}
		})

		It("sets labels on a repo", func() {
			result, err := callTool(srv, "set_labels", map[string]any{
				"repo": "github.com/example/alpha",
				"set":  map[string]any{"tier": "critical"},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp["repo_id"]).To(Equal("github.com/example/alpha"))
			labels := resp["labels"].(map[string]any)
			Expect(labels["tier"]).To(Equal("critical"))
			// Original labels should still be present
			Expect(labels["team"]).To(Equal("platform"))
		})

		It("removes labels from a repo", func() {
			result, err := callTool(srv, "set_labels", map[string]any{
				"repo":   "github.com/example/alpha",
				"remove": []any{"env"},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			labels := resp["labels"].(map[string]any)
			Expect(labels).NotTo(HaveKey("env"))
			Expect(labels["team"]).To(Equal("platform"))
		})

		It("returns error for unknown repo", func() {
			result, err := callTool(srv, "set_labels", map[string]any{
				"repo": "nonexistent/repo",
				"set":  map[string]any{"x": "y"},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("returns error when repo parameter is missing", func() {
			result, err := callTool(srv, "set_labels", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("rejects non-string remove items", func() {
			result, err := callTool(srv, "set_labels", map[string]any{
				"repo":   "github.com/example/alpha",
				"remove": []any{"env", 1},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())

			text := string(resultJSON(result))
			Expect(text).To(ContainSubstring(`argument "remove" item 1 must be a string`))
		})

		It("rejects non-string set values", func() {
			result, err := callTool(srv, "set_labels", map[string]any{
				"repo": "github.com/example/alpha",
				"set":  map[string]any{"tier": 1},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())

			text := string(resultJSON(result))
			Expect(text).To(ContainSubstring(`argument "set" key "tier" must have a string value`))
		})
	})

	Describe("add_repository", func() {
		It("clones and registers a repository", func() {
			result, err := callTool(srv, "add_repository", map[string]any{
				"url":  "git@github.com:example/new.git",
				"path": fixturePath("/home/user/repos/new"),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())
			Expect(eng.cloneCalled).To(BeTrue())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp["path"]).To(Equal(fixturePath("/home/user/repos/new")))
			Expect(resp["status"]).To(Equal("cloned"))
		})

		It("returns error when clone fails", func() {
			eng.cloneErr = fmt.Errorf("clone failed")
			result, err := callTool(srv, "add_repository", map[string]any{
				"url":  "git@github.com:example/fail.git",
				"path": fixturePath("/home/user/repos/fail"),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("returns error when url is missing", func() {
			result, err := callTool(srv, "add_repository", map[string]any{
				"path": fixturePath("/home/user/repos/new"),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("returns error when path is missing", func() {
			result, err := callTool(srv, "add_repository", map[string]any{
				"url": "git@github.com:example/new.git",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})
	})

	Describe("remove_repository", func() {
		It("removes a repo from registry (tracking-only)", func() {
			result, err := callTool(srv, "remove_repository", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())
			Expect(eng.deleteRepoCalled).To(BeTrue())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp["repo_id"]).To(Equal("github.com/example/alpha"))
			Expect(resp["removed"]).To(BeTrue())
		})

		It("returns error when delete fails", func() {
			eng.deleteRepoErr = fmt.Errorf("delete failed")
			result, err := callTool(srv, "remove_repository", map[string]any{
				"repo": "github.com/example/alpha",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		It("returns error when repo parameter is missing", func() {
			result, err := callTool(srv, "remove_repository", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
		})

		// Finding 5: schema advertises "repo_id or absolute path"; removal
		// must route through resolveRepo so an absolute checkout path works.
		It("removes a repo by absolute path", func() {
			result, err := callTool(srv, "remove_repository", map[string]any{
				"repo": fixturePath("/home/user/repos/beta"),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())
			Expect(eng.deleteRepoCalled).To(BeTrue())

			var resp map[string]any
			Expect(json.Unmarshal(resultJSON(result), &resp)).To(Succeed())
			Expect(resp["repo_id"]).To(Equal("github.com/example/beta"))
		})

		It("passes the exact checkout path through when a repo has multiple checkouts", func() {
			eng.reg = registryWithDuplicateRepoID()

			result, err := callTool(srv, "remove_repository", map[string]any{
				"repo": fixturePath("/home/user/repos/dup-b"),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeFalse())
			Expect(eng.deleteRepoArg).To(Equal(fixturePath("/home/user/repos/dup-b")))
		})

		It("returns error for an unknown repo before touching the engine", func() {
			result, err := callTool(srv, "remove_repository", map[string]any{
				"repo": fixturePath("/home/user/repos/does-not-exist"),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsError).To(BeTrue())
			Expect(eng.deleteRepoCalled).To(BeFalse())
		})

		// Finding 1: delete_files performs permanent working-tree deletion and
		// must be gated behind a strict-bool confirm=true, mirroring execute_sync.
		Describe("delete_files safety gate", func() {
			It("rejects delete_files=true without confirm", func() {
				result, err := callTool(srv, "remove_repository", map[string]any{
					"repo":         "github.com/example/alpha",
					"delete_files": true,
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(result.IsError).To(BeTrue())
				Expect(eng.deleteRepoCalled).To(BeFalse())
				Expect(string(resultJSON(result))).To(ContainSubstring(`required argument "confirm" not found`))
			})

			It("rejects delete_files=true with confirm=false", func() {
				result, err := callTool(srv, "remove_repository", map[string]any{
					"repo":         "github.com/example/alpha",
					"delete_files": true,
					"confirm":      false,
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(result.IsError).To(BeTrue())
				Expect(eng.deleteRepoCalled).To(BeFalse())
				Expect(string(resultJSON(result))).To(ContainSubstring("safety gate"))
			})

			It("rejects a non-boolean confirm", func() {
				result, err := callTool(srv, "remove_repository", map[string]any{
					"repo":         "github.com/example/alpha",
					"delete_files": true,
					"confirm":      "true",
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(result.IsError).To(BeTrue())
				Expect(eng.deleteRepoCalled).To(BeFalse())
				Expect(string(resultJSON(result))).To(ContainSubstring(`argument "confirm" must be a boolean`))
			})

			It("proceeds with delete_files=true and confirm=true", func() {
				result, err := callTool(srv, "remove_repository", map[string]any{
					"repo":         "github.com/example/alpha",
					"delete_files": true,
					"confirm":      true,
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(result.IsError).To(BeFalse())
				Expect(eng.deleteRepoCalled).To(BeTrue())
			})

			It("does not require confirm for tracking-only removal", func() {
				result, err := callTool(srv, "remove_repository", map[string]any{
					"repo": "github.com/example/alpha",
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(result.IsError).To(BeFalse())
				Expect(eng.deleteRepoCalled).To(BeTrue())
			})
		})
	})
})

var _ = Describe("resolveRepo", Ordered, func() {
	// resolveRepo is tested indirectly through get_repository_context above.
	// These additional specs cover edge cases.

	var (
		eng *mockEngine
		srv *mcpserver.MCPServer
	)

	BeforeAll(func() {
		eng = &mockEngine{
			cfg: newTestConfig(),
			reg: newTestRegistry(),
		}
		srv = mcpserver.New(eng, "/tmp/test.yaml", "0.1.0-test", nil)
	})

	It("resolves by absolute path", func() {
		result, err := callTool(srv, "get_repository_context", map[string]any{
			"repo": fixturePath("/home/user/repos/beta"),
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
	})
})

// registryWithDuplicateRepoID returns a registry where one repo_id maps to two
// distinct local checkouts — the ambiguity case from finding 4.
func registryWithDuplicateRepoID() *registry.Registry {
	return &registry.Registry{
		UpdatedAt: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC),
		Entries: []registry.Entry{
			{
				RepoID:     "github.com/example/dup",
				CheckoutID: "dup-a",
				Path:       fixturePath("/home/user/repos/dup-a"),
				Type:       "checkout",
				Status:     registry.StatusPresent,
				LastSeen:   time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC),
			},
			{
				RepoID:     "github.com/example/dup",
				CheckoutID: "dup-b",
				Path:       fixturePath("/home/user/repos/dup-b"),
				Type:       "checkout",
				Status:     registry.StatusPresent,
				LastSeen:   time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC),
			},
		},
	}
}

// Finding 4: resolveRepo must reject an ambiguous repo_id rather than silently
// act on an arbitrary checkout; an absolute path still disambiguates.
var _ = Describe("resolveRepo ambiguity", func() {
	var (
		eng *mockEngine
		srv *mcpserver.MCPServer
	)

	BeforeEach(func() {
		eng = &mockEngine{cfg: newTestConfig(), reg: registryWithDuplicateRepoID()}
		srv = mcpserver.New(eng, "/tmp/ambiguous.yaml", "0.1.0-test", nil)
	})

	It("errors on set_labels for an ambiguous repo_id", func() {
		result, err := callTool(srv, "set_labels", map[string]any{
			"repo": "github.com/example/dup",
			"set":  map[string]any{"tier": "critical"},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeTrue())
		Expect(string(resultJSON(result))).To(And(
			ContainSubstring("ambiguous"),
			ContainSubstring(`checkout_id="dup-a"`),
			ContainSubstring("path="+strconv.Quote(fixturePath("/home/user/repos/dup-b"))),
		))
	})

	It("errors on get_repository_context for an ambiguous repo_id", func() {
		result, err := callTool(srv, "get_repository_context", map[string]any{
			"repo": "github.com/example/dup",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeTrue())
		Expect(string(resultJSON(result))).To(ContainSubstring("ambiguous"))
	})

	It("disambiguates via absolute path", func() {
		result, err := callTool(srv, "set_labels", map[string]any{
			"repo": fixturePath("/home/user/repos/dup-b"),
			"set":  map[string]any{"tier": "critical"},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
		Expect(eng.reg.Entries[1].Labels).To(HaveKeyWithValue("tier", "critical"))
		Expect(eng.reg.Entries[0].Labels).To(BeNil())
	})

	It("disambiguates via checkout_id", func() {
		result, err := callTool(srv, "get_repository_context", map[string]any{
			"repo": "dup-b",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
	})

	It("does not treat a relative selector as a path", func() {
		eng.reg = &registry.Registry{Entries: []registry.Entry{
			{RepoID: "github.com/example/path-owner", CheckoutID: "path-owner", Path: "checkout-b"},
			{RepoID: "github.com/example/checkout-owner", CheckoutID: "checkout-b", Path: fixturePath("/home/user/repos/checkout-b")},
		}}

		result, err := callTool(srv, "set_labels", map[string]any{
			"repo": "checkout-b",
			"set":  map[string]any{"selected": "checkout-id"},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
		Expect(eng.reg.Entries[0].Labels).To(BeNil())
		Expect(eng.reg.Entries[1].Labels).To(HaveKeyWithValue("selected", "checkout-id"))
	})

	It("rejects a path shared by multiple registry entries", func() {
		eng.reg = &registry.Registry{Entries: []registry.Entry{
			{RepoID: "github.com/example/first", Path: fixturePath("/home/user/repos/shared")},
			{RepoID: "github.com/example/second", Path: fixturePath("/home/user/repos/shared")},
		}}

		result, err := callTool(srv, "get_repository_context", map[string]any{
			"repo": fixturePath("/home/user/repos/shared"),
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeTrue())
		Expect(string(resultJSON(result))).To(ContainSubstring("ambiguous"))
	})
})

// Finding 3: ServeStdio dispatches tool calls on a concurrent worker pool and
// handlers mutate/iterate the shared registry lock-free. Without the
// server-level mutex two overlapping calls trigger a fatal concurrent
// map/slice access. This spec drives many overlapping handlers and must pass
// cleanly under `go test -race`; before the serialization fix it faults.
var _ = Describe("concurrent tool access", func() {
	It("serializes overlapping registry mutations and reads", func() {
		eng := &mockEngine{cfg: newTestConfig(), reg: newTestRegistry()}
		eng.scanResult = []model.RepoStatus{
			{RepoID: "github.com/example/alpha", Path: fixturePath("/home/user/repos/alpha")},
		}
		srv := mcpserver.New(eng, "/tmp/concurrent.yaml", "0.1.0-test", nil)

		const workers = 8
		const iterations = 25
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func(w int) {
				defer GinkgoRecover()
				defer wg.Done()
				for i := 0; i < iterations; i++ {
					switch w % 4 {
					case 0:
						_, _ = callTool(srv, "set_labels", map[string]any{
							"repo": "github.com/example/alpha",
							"set":  map[string]any{"k": fmt.Sprintf("%d-%d", w, i)},
						})
					case 1:
						_, _ = callTool(srv, "list_repositories", nil)
					case 2:
						_, _ = callTool(srv, "scan_workspace", nil)
					default:
						_, _ = callTool(srv, "get_repository_context", map[string]any{
							"repo": "github.com/example/beta",
						})
					}
				}
			}(w)
		}
		wg.Wait()
	})
})

// --- resource test helpers ---

// resourceReadMessage builds a JSON-RPC resources/read request as []byte.
func resourceReadMessage(uri string) []byte {
	return []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":%q}}`, uri))
}

// expectResourceSuccess asserts the response is a successful resource read and
// returns the text content of the first resource.
func expectResourceSuccess(response mcp.JSONRPCMessage) string {
	resp, ok := response.(mcp.JSONRPCResponse)
	Expect(ok).To(BeTrue(), "expected JSONRPCResponse, got %T", response)

	result, ok := resp.Result.(mcp.ReadResourceResult)
	Expect(ok).To(BeTrue(), "expected ReadResourceResult, got %T", resp.Result)
	Expect(result.Contents).NotTo(BeEmpty())

	tc, ok := result.Contents[0].(mcp.TextResourceContents)
	Expect(ok).To(BeTrue(), "expected TextResourceContents, got %T", result.Contents[0])

	// Resources are adapter-facing, so their text is the contract envelope.
	// Assert the version here once, then hand back the payload so each spec
	// keeps asserting on the resource's own fields.
	var envelope map[string]json.RawMessage
	Expect(json.Unmarshal([]byte(tc.Text), &envelope)).To(Succeed(), tc.Text)
	Expect(envelope).To(HaveKey("apiVersion"), "resource is missing the contract apiVersion: %s", tc.Text)

	var version string
	Expect(json.Unmarshal(envelope["apiVersion"], &version)).To(Succeed())
	Expect(version).To(Equal(contract.APIVersion))

	for key, payload := range envelope {
		if key != "apiVersion" {
			return string(payload)
		}
	}
	Fail("resource envelope carried no payload alongside apiVersion")
	return ""
}

// expectResourceError asserts the response is a JSON-RPC error.
func expectResourceError(response mcp.JSONRPCMessage) {
	_, ok := response.(mcp.JSONRPCError)
	Expect(ok).To(BeTrue(), "expected JSONRPCError, got %T", response)
}

// --- In-process MCP client protocol tests (for SKA-470) ---

var _ = Describe("InProcess MCP Client", func() {
	var (
		eng *mockEngine
		srv *mcpserver.MCPServer
	)

	BeforeEach(func() {
		var err error
		tmpDir, err := os.MkdirTemp("", "mcp-inprocess-*")
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

		eng = &mockEngine{
			cfg: newTestConfig(),
			reg: newTestRegistry(),
		}
		cfgPath := filepath.Join(tmpDir, ".repokeeper.yaml")
		srv = mcpserver.New(eng, cfgPath, "0.1.0-test", nil)
	})

	It("exposes all 14 tools via real in-process client ListTools", func() {
		// This is the key acceptance test for "Claude Code discovers and lists all 14 MCP tools"
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		toolsResult, err := c.ListTools(ctx, mcp.ListToolsRequest{})
		Expect(err).NotTo(HaveOccurred())
		Expect(toolsResult.Tools).To(HaveLen(14), "expected exactly 14 tools")

		toolNames := make(map[string]bool)
		for _, t := range toolsResult.Tools {
			toolNames[t.Name] = true
			// Basic annotation sanity
			if t.Name == "execute_sync" {
				Expect(t.Annotations.DestructiveHint).To(Equal(boolPtr(true)))
			}
			if t.Name == "list_repositories" {
				Expect(t.Annotations.ReadOnlyHint).To(Equal(boolPtr(true)))
			}
		}

		// Spot-check key tools from all phases
		Expect(toolNames).To(HaveKey("list_repositories"))
		Expect(toolNames).To(HaveKey("get_repository_context"))
		Expect(toolNames).To(HaveKey("build_workspace_inventory"))
		Expect(toolNames).To(HaveKey("plan_sync"))
		Expect(toolNames).To(HaveKey("execute_sync"))
		Expect(toolNames).To(HaveKey("remove_repository"))
	})

	It("returns record-shaped structured content for every tool through the real client", func() {
		report := newTestStatusReport()
		eng.statusResult = report
		eng.inspectResult = &report.Repos[0]
		eng.syncResult = []engine.SyncResult{{
			RepoID:  "github.com/example/alpha",
			Path:    fixturePath("/home/user/repos/alpha"),
			Action:  "fetch --all --prune",
			Outcome: engine.SyncOutcomeFetched,
			Planned: true,
		}}

		// add_repository reports the repo ID it finds in the registry after the
		// clone, so the mock has to actually register something -- otherwise the
		// handler falls through to "unknown" and a presence-only assertion would
		// happily certify that as a success.
		newRepoDir, err := os.MkdirTemp("", "mcp-contract-newrepo-*")
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { _ = os.RemoveAll(newRepoDir) })
		newRepoPath := filepath.Join(newRepoDir, "newone")
		eng.cloneRegistersAs = "github.com/example/newone"

		c, ctx := newInitializedClient(srv, "contract-test-client")

		// Every expectation asserts a value, not just the presence of a key.
		// Presence alone proves nothing here: each response struct tags these
		// fields without omitempty, so the key is emitted no matter what the
		// handler computed, and the assertion could only ever fail if someone
		// edited a struct tag.
		cases := []struct {
			name      string
			arguments map[string]any
			expect    map[string]types.GomegaMatcher
		}{
			{name: "list_repositories", expect: map[string]types.GomegaMatcher{
				"repositories": HaveLen(3),
			}},
			{name: "build_workspace_inventory", expect: map[string]types.GomegaMatcher{
				"generated_at": Equal("2026-04-01T12:00:00Z"),
				"repos":        HaveLen(2),
			}},
			{name: "select_repositories", arguments: map[string]any{"label_selector": "team=platform"}, expect: map[string]types.GomegaMatcher{
				"repositories": HaveLen(1),
			}},
			{name: "get_repository_context", arguments: map[string]any{"repo": "github.com/example/alpha"}, expect: map[string]types.GomegaMatcher{
				"repo_id":  Equal("github.com/example/alpha"),
				"path":     Equal(fixturePath("/home/user/repos/alpha")),
				"head":     HaveKeyWithValue("branch", "main"),
				"tracking": HaveKeyWithValue("upstream", "origin/main"),
			}},
			{name: "get_repo_metadata", arguments: map[string]any{"repo": "github.com/example/alpha"}, expect: map[string]types.GomegaMatcher{
				"name": Equal("Alpha Service"),
				"paths": SatisfyAll(
					HaveKeyWithValue("authoritative", ConsistOf("cmd/", "internal/", "pkg/")),
					HaveKeyWithValue("low_value", ConsistOf("vendor/", "testdata/")),
				),
				"related_repos": ConsistOf(
					HaveKeyWithValue("repo_id", "github.com/example/beta"),
					HaveKeyWithValue("repo_id", "github.com/example/unknown"),
				),
				// The supplemental envelope field, read off the wire.
				"checkouts": ConsistOf(SatisfyAll(
					HaveKeyWithValue("checkout_id", "alpha"),
					HaveKeyWithValue("path", fixturePath("/home/user/repos/alpha")),
					HaveKeyWithValue("status", "present"),
				)),
			}},
			{name: "get_authoritative_paths", arguments: map[string]any{"repo": "github.com/example/alpha"}, expect: map[string]types.GomegaMatcher{
				"authoritative": HaveLen(3),
				"low_value":     HaveLen(2),
				"entrypoints":   HaveKeyWithValue("main", "cmd/alpha/main.go"),
			}},
			{name: "get_related_repositories", arguments: map[string]any{"repo": "github.com/example/alpha"}, expect: map[string]types.GomegaMatcher{
				"repositories": HaveLen(2),
			}},
			{name: "get_workspace_config", expect: map[string]types.GomegaMatcher{
				"config_path":         HaveSuffix(".repokeeper.yaml"),
				"registry_stale_days": BeNumerically("==", 30),
				"defaults":            Not(BeEmpty()),
				"repo_count":          BeNumerically("==", 3),
			}},
			{name: "scan_workspace", expect: map[string]types.GomegaMatcher{
				"discovered": BeNumerically("==", 0),
				"new":        BeNumerically("==", 0),
				"missing":    BeNumerically("==", 1),
				"pruned":     BeNumerically("==", 0),
				"repos":      BeEmpty(),
			}},
			{name: "plan_sync", expect: map[string]types.GomegaMatcher{
				"plan": HaveLen(1),
			}},
			{name: "execute_sync", arguments: map[string]any{"confirm": true}, expect: map[string]types.GomegaMatcher{
				"results": HaveLen(1),
			}},
			{name: "set_labels", arguments: map[string]any{"repo": "github.com/example/alpha", "set": map[string]any{"tier": "critical"}}, expect: map[string]types.GomegaMatcher{
				"repo_id": Equal("github.com/example/alpha"),
				"labels":  HaveKeyWithValue("tier", "critical"),
			}},
			{name: "add_repository", arguments: map[string]any{"url": "git@github.com:example/newone.git", "path": newRepoPath}, expect: map[string]types.GomegaMatcher{
				"repo_id": Equal("github.com/example/newone"),
				"path":    Equal(newRepoPath),
				"status":  Equal("cloned"),
			}},
			{name: "remove_repository", arguments: map[string]any{"repo": "github.com/example/beta", "delete_files": false}, expect: map[string]types.GomegaMatcher{
				"repo_id": Equal("github.com/example/beta"),
				"removed": BeTrue(),
			}},
		}

		toolsResult, err := c.ListTools(ctx, mcp.ListToolsRequest{})
		Expect(err).NotTo(HaveOccurred())
		contractNames := make(map[string]struct{}, len(cases))
		for _, tc := range cases {
			contractNames[tc.name] = struct{}{}
		}
		// Name the uncovered tool before comparing counts. A bare length
		// mismatch reports "expected 14 to have length 15" and dumps the case
		// map, which is exactly the moment a developer needs the tool's name
		// instead.
		for _, tool := range toolsResult.Tools {
			Expect(contractNames).To(HaveKey(tool.Name), "registered tool %q lacks a protocol contract case", tool.Name)
		}
		Expect(contractNames).To(HaveLen(len(toolsResult.Tools)), "a contract case names a tool that is not registered")

		for _, tc := range cases {
			By(tc.name)
			result, callErr := c.CallTool(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: tc.name, Arguments: tc.arguments},
			})
			Expect(callErr).NotTo(HaveOccurred(), tc.name)
			Expect(result.IsError).To(BeFalse(), tc.name)
			Expect(result.Content).NotTo(BeEmpty(), tc.name)
			structured := structuredContractMap(result)
			for key, matcher := range tc.expect {
				Expect(structured).To(HaveKey(key), "%s missing contract key %q", tc.name, key)
				Expect(structured[key]).To(matcher, "%s contract key %q", tc.name, key)
			}
		}
	})

	It("can call a read tool end-to-end through the in-process client", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "list_repositories",
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
		Expect(result.Content).NotTo(BeEmpty())
	})

	It("can call plan_sync and execute_sync (with confirm) through the real client", func() {
		eng.syncResult = []engine.SyncResult{
			{RepoID: "github.com/example/alpha", Path: fixturePath("/home/user/repos/alpha"), Action: "fetch --all --prune", Outcome: engine.SyncOutcomeFetched, Planned: true},
		}

		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		// plan_sync should work without confirm
		planResult, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "plan_sync"},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(planResult.IsError).To(BeFalse())

		// execute_sync must reject without confirm (safety gate)
		badExec, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "execute_sync",
				Arguments: map[string]any{"confirm": false},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(badExec.IsError).To(BeTrue())
		text := badExec.Content[0].(mcp.TextContent).Text
		Expect(text).To(ContainSubstring("safety gate"))

		// execute_sync with confirm=true should succeed
		goodExec, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "execute_sync",
				Arguments: map[string]any{"confirm": true},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(goodExec.IsError).To(BeFalse())
	})

	It("exposes correct annotations on mutation vs read-only tools via client", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		toolsResult, err := c.ListTools(ctx, mcp.ListToolsRequest{})
		Expect(err).NotTo(HaveOccurred())

		for _, t := range toolsResult.Tools {
			switch t.Name {
			case "execute_sync", "scan_workspace", "set_labels", "add_repository", "remove_repository":
				Expect(t.Annotations.ReadOnlyHint).To(Equal(boolPtr(false)))
				if t.Name == "execute_sync" || t.Name == "remove_repository" {
					Expect(t.Annotations.DestructiveHint).To(Equal(boolPtr(true)))
				}
			default:
				// All others should be marked read-only
				Expect(t.Annotations.ReadOnlyHint).To(Equal(boolPtr(true)))
			}
		}
	})

	// Additional per-tool in-process tests to progress SKA-200
	It("exercises get_repository_context via real client (success + error)", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		// Success path
		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "get_repository_context",
				Arguments: map[string]any{"repo": "github.com/example/alpha"},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
		structured := structuredPayloadMap(result)
		Expect(structured["repo_id"]).To(Equal("github.com/example/alpha"))

		// Error path - unknown repo
		badResult, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "get_repository_context",
				Arguments: map[string]any{"repo": "does/not/exist"},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(badResult.IsError).To(BeTrue())
	})

	It("exercises build_workspace_inventory and asserts structuredContent is a record", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "build_workspace_inventory"},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())

		structured := structuredPayloadMap(result)
		Expect(structured).To(HaveKey("repos"))
		// Ensure it's a proper object, not a bare array at top level
		Expect(structured["generated_at"]).NotTo(BeNil())
	})

	// === Dedicated per-tool in-process client tests (SKA-200) ===

	It("dedicated: get_workspace_config via real client", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "get_workspace_config"},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
	})

	It("dedicated: select_repositories via real client (success + error)", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "select_repositories",
				Arguments: map[string]any{"label_selector": "team=platform"},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())

		// Error case: invalid field selector
		bad, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "select_repositories",
				Arguments: map[string]any{"field_selector": "invalid.field=true"},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(bad.IsError).To(BeTrue())
	})

	It("dedicated: get_repo_metadata via real client (success + null case)", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "get_repo_metadata",
				Arguments: map[string]any{"repo": "github.com/example/alpha"},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())

		// Clients validate structuredContent as a record ("expected record,
		// received array" was a real regression), so after the JSON round trip
		// the envelope must still be an object, with null metadata and a
		// checkouts array beside it.
		structured := structuredContentMap(result)
		Expect(structured).To(HaveKeyWithValue("apiVersion", contract.APIVersion))
		Expect(structured).To(HaveKeyWithValue("metadata", BeNil()))
		Expect(structured).To(HaveKeyWithValue("checkouts", ConsistOf(
			HaveKeyWithValue("path", fixturePath("/home/user/repos/alpha")),
		)))
	})

	It("dedicated: get_authoritative_paths via real client (error when no metadata)", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		// In the test fixtures most repos have no .repokeeper-repo.yaml, so this correctly errors.
		// This still exercises the full tool path via the real client.
		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "get_authoritative_paths",
				Arguments: map[string]any{"repo": "github.com/example/alpha"},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeTrue())
	})

	It("dedicated: get_related_repositories via real client", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "get_related_repositories",
				Arguments: map[string]any{"repo": "github.com/example/alpha"},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
	})

	It("dedicated: scan_workspace via real client (success + error)", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "scan_workspace"},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
	})

	It("dedicated: set_labels via real client (success + error)", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "set_labels",
				Arguments: map[string]any{
					"repo": "github.com/example/alpha",
					"set":  map[string]any{"tier": "critical"},
				},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
	})

	It("dedicated: add_repository via real client (exercises the tool path)", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		// Use the argument names the handler actually requires (url + path) so
		// this exercises the valid add_repository protocol path, not just the
		// missing-parameter error branch.
		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "add_repository",
				Arguments: map[string]any{
					"url":  "git@github.com:example/newone.git",
					"path": "/tmp/fake-new-repo",
				},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
	})

	It("dedicated: remove_repository via real client", func() {
		c, err := client.NewInProcessClient(srv.Inner())
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = c.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(c.Start(ctx)).To(Succeed())

		initReq := mcp.InitializeRequest{}
		initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "1.0.0"}
		_, err = c.Initialize(ctx, initReq)
		Expect(err).NotTo(HaveOccurred())

		result, err := c.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "remove_repository",
				Arguments: map[string]any{
					"repo":         "github.com/example/beta",
					"delete_files": false,
				},
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.IsError).To(BeFalse())
	})
})

// fixturePath returns p as a platform-absolute path. resolveRepo detects path
// selectors with filepath.IsAbs, which rejects "/home/user/..." on Windows.
func fixturePath(p string) string {
	abs, err := filepath.Abs(filepath.FromSlash(p))
	if err != nil {
		panic(err)
	}
	return abs
}
