# MCP verification results: Claude Code

Recorded end-to-end run of all 14 RepoKeeper MCP tools, called by a real Claude Code client
([#300](https://github.com/skaphos/repokeeper/issues/300)). The reusable procedure and checklist are
in [mcp-setup.md](mcp-setup.md#manual-verification-checklist); this page records what one run
observed.

## Run

| | |
|---|---|
| Date | 2026-12-16 |
| RepoKeeper | `v2.1.2-0.20261212190307-169e76cb07c4`, clean build of commit `169e76c` with go1.27.5 |
| Claude Code | 2.1.348, headless (`claude -p`), model `claude-sonnet-5-5` |
| Platform | linux/amd64 (WSL2) |
| Transport | stdio |
| Workspace | Disposable, from `scripts/verify-mcp.sh`, shown below as `<WORKSPACE>` |
| Verdict | All 14 tools work from Claude Code. One defect found, in `get_repository_context`; three items still need a person (see [Not verified](#not-verified)) |

Two sessions were run with `--strict-mcp-config`, no built-in tools, and an isolated Claude Code
config directory, so the RepoKeeper server was the only thing the client could call:

1. **Read session**: the generated `.mcp.json` as is, with only the nine read-only tools in
   `--allowedTools`. 20 calls.
2. **Mutation session**: the same server command behind a pass-through script that recorded the
   JSON-RPC traffic, plus a Claude Code hook that recorded the registry, the checkouts on disk, and
   beta's refs after every call. 23 calls.

Results below come from the tool calls and results in Claude Code's `stream-json` output, the
recorded traffic, and the on-disk snapshots, not from the model's summary.

## Results per tool

| Tool | Result | Evidence |
|---|---|---|
| `list_repositories` | Pass | Three repos; `status: missing` returned `"repositories": []` |
| `get_repository_context` | Pass, with defect | alpha clean, gamma dirty (1 unstaged), beta `behind` 1 after the fetch. Unknown repo: `repository "github.com/example/does-not-exist" not found in registry`. Defect: the response omits `checkout_id` and `type` although the registry has them |
| `get_workspace_config` | Pass | Returned the workspace's config path, `exclude`, defaults, and `repo_count: 3` |
| `build_workspace_inventory` | Pass | Three repos; `filter: dirty` returned only gamma |
| `select_repositories` | Pass | Matched by `name_match`, by `field_selector: worktree.dirty=true`, and by `label_selector: team=platform` |
| `get_repo_metadata` | Pass | alpha's metadata plus its checkout; beta returned `metadata: null` plus its checkout |
| `get_authoritative_paths` | Pass | alpha's paths and entrypoints; beta returned the error `no repo metadata found for <WORKSPACE>/repos/beta` |
| `get_related_repositories` | Pass | alpha `depends-on` beta, resolved to beta's local path; beta returned `[]` |
| `plan_sync` | Pass | Planned a fetch for three repos, or only gamma with `filter: dirty`. Nothing was fetched and the config was byte-identical afterwards. `label_selector` was rejected |
| `scan_workspace` | Pass | Re-registered gamma after its removal (`discovered: 4, new: 1`); also ran with explicit `roots` and `prune_stale: true` (nothing was stale, so nothing was pruned) |
| `execute_sync` | Pass | Without `confirm`: `required argument "confirm" not found`. With `confirm: false`: `safety gate: execute_sync requires confirm=true`. Neither fetched. With `confirm: true` it fetched all three and beta's `origin/main` advanced; with `filter: behind, update_local: true` it rebased beta onto it |
| `set_labels` | Pass | Added two labels, removed one, both written to the registry. A numeric value was rejected: `argument "set" key "team" must have a string value` |
| `add_repository` | Pass | Cloned and registered delta. Repeating the call failed because the path already exists, and left the registry unchanged |
| `remove_repository` | Pass | Tracking-only removal of gamma left its files. `delete_files: true` without `confirm` was rejected and deleted nothing; with `confirm: true` it deleted delta from disk and registry |

## Checklist

### Tool discovery

- [x] Claude Code connected and listed exactly 14 tools.
- [x] The server sent the expected annotations to Claude Code: `readOnlyHint: true` on the nine
      read-only tools, `false` on the five mutation tools, and `destructiveHint: true` on
      `execute_sync` and `remove_repository`.
- [ ] Annotations are displayed correctly in the Claude Code interface.

### Structured content and errors

- [x] Every successful call returned `structuredContent` as a JSON object. Lists were nested under a
      named key, and empty lists were `[]`.
- [x] No `expected record / received array` or other client-side schema errors in either session.
- [x] Invalid input produced `isError: true` with a message naming the problem.

### Overall

- [x] Claude reasoned correctly over the results: it identified the dirty repo, the dependency, and
      why beta went from behind to equal.
- [x] With only the read-only tools allowed, all 19 read calls ran without approval, and a
      `set_labels` call was blocked by Claude Code and never changed the registry.
- [ ] In an interactive session, mutation tools show a permission prompt, and approving or declining
      it behaves as expected.
- [ ] The server log is free of warnings. It had no errors, but each scan logged
      `[WARN] IsRepo probe failed` for ordinary directories that are not repositories.

## Not verified

- **Interactive permission prompts.** Headless mode has nobody to answer a prompt, so it denies the
  call instead. A person needs to check the prompt itself.
- **How annotations appear in the interface.** Only the values sent to the client were checked.
- **Tools being called from ordinary requests.** Both sessions were told exactly which calls to make,
  so this run does not show how well Claude picks the right tool by itself.
- **Not exercised:** pruning an entry that is really stale, `push_local`, `force`, mirror clones from
  Claude Code, and remotes that need network access or credentials. Fixture remotes are local
  `file://` repositories. `plan_sync` output was not compared with the CLI dry run, and no other MCP
  client was tested.
