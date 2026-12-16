# RepoKeeper — Design Spec

## 1. Summary

**RepoKeeper** is a cross-platform multi-repo hygiene tool for developers who work across multiple machines and directory layouts. It inventories repositories, reports drift and broken tracking, and provides explainable repository maintenance workflows with fetch/prune-first sync, optional local update modes, and explicit separation between planning and execution.

Primary interfaces:

* **CLI** (scriptable, automation-friendly)
* **MCP server** (typed inspection and planning surface for agents; see [ADR-0001](docs/adr/0001-mcp-server.md))

Key safety rule: **never update submodules** (no recursion).

## 2. Problem Statement

You have many git repos across **macOS, Windows, Linux (incl. WSL/VM)** with:

* different directory layouts per machine
* inconsistent sets of repos per machine
* repos out of sync with remotes
* stale remote-tracking branches due to deleted PR branches
* local branches tracking remotes that no longer exist ("upstream gone")

You want "bring everything back in line" behavior **en masse**, but:

* the working tree may be dirty
* you sometimes need CLI-only operation
* you want a terminal UI when available
* you must avoid touching submodules

## 3. Goals

### 3.1 Functional goals (v1 / "80%")

1. **Discover** repos under configured roots.
2. **Identify** repos consistently across machines (remote URL normalization).
3. **Report** per-repo state:

    * dirty/clean
    * current branch / detached HEAD
    * remote URL(s), presence of `origin`
    * upstream tracking status (including "gone")
    * ahead/behind relative to upstream (where possible)
    * has submodules (presence detection only)
4. **Sync** safely:

    * run `git fetch --all --prune --prune-tags` with submodule recursion disabled
    * default to remote refresh without hidden branch switching
    * allow stronger local update modes only through explicit policy and execution paths
5. **Persist per-machine registry** mapping repo-id → local path.
6. **Output**:

    * human-readable table
    * machine-readable JSON

### 3.2 Non-goals (defer)

* Auto-clone or credential management.
* Silent branch switching as a side effect of sync.
* Silent local branch deletion as a side effect of sync.
* Desktop GUI.
* Full parity for non-Git backends (Hg remains experimental; see §9.1).

## 4. Safety & Policy

### 4.1 Submodules: do not update

RepoKeeper **must not** update submodules and must defend against user git configs that enable recursive submodule fetching.

Implementation requirements:

* Never run `git submodule …`.
* Always fetch with recursion disabled using either:

    * `git fetch --no-recurse-submodules …` ([Git][2])
    * and/or `git -c fetch.recurseSubmodules=false fetch …` (belt-and-suspenders)

### 4.2 Working tree safety

* Fetch/prune is allowed even if dirty (it does not modify working tree files).
* RepoKeeper sync must **not**:

    * `checkout`, `pull`, `reset`, `rebase`, `merge` in v1.

Branch switching and prune execution are separate workflow areas with their own plan -> confirm -> execute lifecycles.

### 4.3 MCP boundary

RepoKeeper MCP is **primarily** a read-and-plan surface.

* MCP may expose inventory, inspection, validation, and side-effect-free preview tools.
* The current MCP server also exposes explicit state-changing tools such as scan, sync execution, label mutation, and add/remove flows.
* Any mutation through MCP must remain explicit and safety-bounded; it must not be hidden behind read-only or preview operations.
* The CLI remains the primary operator interface for execution.

### 4.4 Mutating command safety

RepoKeeper distinguishes machine-local state from repo-local files:

* `scan`, `get`, `describe`, `add`, and `import` may read repo-local metadata but do not create or modify repo files.
* `label` and `edit` remain machine-local registry changes only.
* `index --write` is the explicit repo-local metadata write flow.
* Promotion merges machine-local labels into `repo_metadata.labels` without overwriting existing shared keys.
* Selector-driven bulk promotion is explicit through `repokeeper index repos --selector ... --local-selector ... --promote-local-labels --write`.
* `--yes` can skip the final confirmation prompt for a mutating command, but it never substitutes for an explicit write-capable command or flag.
* `.repokeeper.yaml` owns machine-local config, registry, and execution policy; `.repokeeper-repo.yaml` owns source-controlled repository metadata.

## 5. User Experience

### 5.1 CLI commands (v1)

#### Global flags (apply to all commands)

* `--verbose` / `-v` — increase output verbosity (show per-repo git commands being run, timing info). Repeatable (`-vv` for debug-level).
* `--quiet` / `-q` — suppress non-essential output; only errors and requested data.
* `--config <path>` — override config file location (default resolution: nearest local `.repokeeper.yaml`, then platform config dir fallback; see §6.2.1).
* `--no-color` — disable colored output (also respected via `NO_COLOR` env var).
* `--yes` — accept mutating actions without interactive confirmation.

#### Exit codes

| Code | Meaning |
|------|---------|
| 0 | Success — all operations completed, no issues found |
| 1 | Warnings — operations completed but some repos have issues (dirty, gone upstreams, etc.) |
| 2 | Errors — one or more operations failed (network, auth, corrupt repo, etc.) |
| 3 | Fatal — RepoKeeper itself could not run (bad config, missing git binary, etc.) |

Commands that produce status output (`get`, `scan`) use exit code 1 when any repo has a warning-level condition, making them useful in CI/scripts (`repokeeper get && echo "all clean"`).

#### `repokeeper version`

Prints the RepoKeeper version, Go version, and build metadata (commit SHA, build date).

#### `repokeeper init`

Bootstrap that creates a RepoKeeper config file.

Behavior:

* Uses the config file directory as the default root.
* Uses default exclude patterns (`node_modules`, `.terraform`, `dist`, `vendor`).
* Runs an initial scan immediately after writing config.
* Writes `.repokeeper.yaml` in the current working directory by default (see §6.2.1).
* If a config already exists, errors unless `--force` is provided.

Flags:

* `--force` — overwrite existing config without prompting

#### `repokeeper scan`

Scans roots for repositories and updates local registry.
Paths configured in `ignored_paths` are excluded from scan discovery and are not re-added.

Flags:

* `--roots <comma-separated>`
* `--exclude <comma-separated globs>` (e.g., `node_modules,.terraform`)
* `--follow-symlinks` (default false)
* `--write-registry` (default true)
* `--vcs git,hg` (default `git`; `hg` experimental)
* `-o, --format table|json` (default table)

#### `repokeeper get`

Reads registry (and optionally scans roots) and prints repo health.

Flags:

* `--roots …` (optional)
* `--registry <path>` (optional)
* `--vcs git,hg` (default `git`; `hg` experimental)
* `-o, --format table|wide|json` (default table)
* `--only errors|dirty|clean|gone|diverged|remote-mismatch|missing|all` (default all)
* `--reconcile-remote-mismatch none|registry|git` (default `none`; explicit reconcile mode for remote mismatch entries)
* `--dry-run` (default true; set to false to apply reconcile changes)

When filtered to `diverged`, table/wide output includes `REASON` and `RECOMMENDED_ACTION`, and JSON adds a `diverged` guidance array for automation-friendly remediation hints.

#### `repokeeper describe <selector>`

Alias form: `repokeeper describe repo <selector>`

Shows detailed status for a single checkout. The CLI resolver shared by `describe`, `label`, `edit`, `delete`, `move`, and `index` matches absolute paths first, then checkout IDs, then repository IDs, with relative paths resolved from the current directory or config root. The explicit `repo_id@checkout_id` form is also supported.
Existing symlinks are resolved on both the selector and stored path; missing paths resolve their existing ancestors and retain the absent suffix so checkouts under symlinked roots remain addressable. Ambiguous selectors (including duplicate checkout IDs or qualified IDs) fail with matching qualified IDs and absolute paths instead of selecting the first entry.

Flags:

* `--registry <path>` (optional)
* `-o, --format table|json` (default table)

#### `repokeeper index <selector>`

Interactively proposes repo-local metadata for one tracked repository and previews the YAML that would be written.

Behavior:

* Reads existing repo-local metadata from `.repokeeper-repo.yaml` or `repokeeper.yaml` when present.
* Asks the user for generic metadata such as `name`, `repo_id`, `labels`, `entrypoints`, `paths`, `provides`, and `related_repos`.
* Prints a preview to stdout on every run.
* After the preview, validates the proposal as a write would; an invalid proposal fails before any write confirmation.
* Warns on stderr (suppressed by `--quiet`) for each `related_repos[].repo_id` that has no registry entry, matched exactly as `get_related_repositories` matches it. The warning never blocks `--write` and does not raise the exit code, because the related repository may simply not be cloned on this machine.
* Writes only when `--write` is passed.
* Prompts before writing unless `--yes` is passed.
* `--promote-local-labels` seeds shared `repo_metadata.labels` from machine-local registry labels without overwriting existing shared keys.

Flags:

* `--write` (required to write a repo-local metadata file)
* `--force` (overwrite or replace an existing repo-local metadata file)
* `--promote-local-labels` (merge machine-local labels into shared repo metadata labels)

#### `repokeeper index repos`

Explicit bulk metadata promotion for selected repositories.

Behavior:

* Filters tracked repos with `--selector` (shared labels) and `--local-selector` (machine-local labels).
* Requires `--promote-local-labels`.
* Prints a preview for every selected repo, followed by the same validation and `related_repos` warnings as `repokeeper index <selector>`, each warning prefixed with its repo ID.
* Writes only when `--write` is passed.
* Prompts once before writing unless `--yes` is passed.

Flags:

* `--selector` (shared repo metadata labels)
* `--local-selector` (machine-local labels)
* `--promote-local-labels` (required for bulk promotion)
* `--write`
* `--force`

#### `repokeeper install` / `repokeeper install list` / `repokeeper uninstall`

Registers (or removes) `repokeeper mcp` in the config file of each detected agent runtime. Replaces the earlier `skill install/uninstall` workflow per ADR-0008: the MCP server is the preferred integration surface, and the skill is now a manual-copy resource at `docs/skills/repokeeper/SKILL.md`.

Behavior:

* Auto-detects Claude Code, Codex, and OpenCode; `--claude`/`--codex`/`--opencode` restrict the target set.
* `--scope user` (default) or `--scope project`. `--scope project --codex` is a hard error (Codex has no project scope).
* `--command PATH` overrides the binary path written to config; default is `os.Executable()` so Homebrew's bin shim is recorded rather than a version-specific Cellar path.
* `--manual [=all|claude|codex|opencode]` prints the config snippet(s) to stdout without writing anything (covers Cursor, Windsurf, and any unsupported runtime).
* `install list [--json]` reports `not registered`, `registered`, `registered (stale)`, or `unsupported` for each runtime at the chosen scope.
* `uninstall` prompts once before deleting unless `--yes` is set; empty stdin aborts as a safe default.

#### `repokeeper add <path> <git-repo-url>`

Clones and registers a repository entry.

Flags:

* `--branch <name>` (optional; checkout clone)
* `--mirror` (optional; full mirror clone, bare with no working tree)
* `--registry <path>` (optional)

#### `repokeeper delete <selector>`

Removes a repository entry from the registry.

Flags:

* `--registry <path>` (optional)
* `--tracking-only` (optional; keep files on disk, remove registry entry, and add path to `ignored_paths`)

#### `repokeeper edit <selector>`

Opens a single repo registry entry in the configured editor and writes validated changes.
The edit payload is only that one repo entry (not the full registry document).

Flags:

* `--registry <path>` (optional)

#### `repokeeper reconcile`

Runs the sync workflow on repos (all or selected).
Shows a preflight plan and prompts for confirmation before executing unless `--yes` is passed.

Sync policy modes:

* `remote_only` — fetch/prune without local branch mutation
* `update_local` — includes `remote_only` and may also apply local branch updates when repo state and safeguards allow

The current CLI surface exposes `update_local` explicitly through `--update-local`. Longer-term policy defaults belong in `.repokeeper.yaml`, but configuration changes default planning behavior, not mutation confirmation requirements.

Flags:

* `--only errors|dirty|clean|gone|diverged|remote-mismatch|missing|all`
* `--concurrency <n>` (default: min(8, CPU))
* `--timeout <duration>` (default 60s/repo)
* `--continue-on-error` (default true; continue syncing remaining repos after per-repo failures)
* `--vcs git,hg` (default `git`; `hg` experimental)
* `--dry-run`
* `--yes` (skip confirmation prompt and execute immediately)
* `--update-local` (optional; after fetch, run local branch updates based on tracking state)
* `--push-local` (optional; when branch is ahead, run `git push` instead of skipping)
* `--rebase-dirty` (optional; stash, rebase, then pop for dirty worktrees)
* `--force` (optional; allow rebase when branch is diverged)
* `--protected-branches` (default none; block auto-rebase on matching branches)
* `--allow-protected-rebase` (optional; override protected branch safeguard)
* `--checkout-missing` (optional; clone repos marked missing from registry metadata)
* `-o, --format table|wide|json`

Sync does not own general branch navigation. Branch switching / checkout is a separate workflow area.

#### `repokeeper repair upstream`

Inspects registered repositories for missing or mismatched upstream tracking and optionally repairs them.
When running with `--dry-run=false`, the command prompts before applying repairs unless `--yes` is passed.

Flags:

* `--registry <path>` (optional)
* `--dry-run` (default true; preview only)
* `--only all|missing|mismatch`
* `-o, --format table|json`

#### `repokeeper export`

Exports config and optional registry into a single YAML bundle for migration.

Flags:

* Positional output path: `[output-file|-]` (default stdout)
* `--output <path|->` (default `-`; optional flag form)
* `--include-registry` (default true)

#### `repokeeper import`

Imports a previously exported YAML bundle.

Flags:

* Positional bundle input: `<path>` or `-` (stdin). When omitted, import reads stdin.
* `--force` (overwrite existing config)
* `--include-registry` (default true)
* `--preserve-registry-path` (default false; by default registry path is rewritten beside imported config)
* clone imported registry repos into current directory by default
* `--dangerously-delete-existing` (dangerous; delete existing target paths before clone)
* `--file-only` (config only; disables registry import and cloning)

### 5.2 TUI command (withdrawn)

A Bubble Tea dashboard shipped as the no-argument entry point through v1.x and was retired under
[ADR-0017](docs/adr/0017-retire-the-tui.md). Its goal, a filter-first repo list with contextual
actions, is served today by the MCP server driven by an agent and by label selectors on the CLI.
The original k9s-style design lives in this section's git history; a reinstated TUI would be a
new ADR and a new package, not a revival.

### 6.2.4 Repo-local metadata overlay

RepoKeeper supports an optional repo-root metadata file with this lookup order:

1. `.repokeeper-repo.yaml`
2. `repokeeper.yaml`

The file is read at runtime and merged into `RepoStatus` as a nested `repo_metadata` block plus `repo_metadata_file`, `repo_metadata_fingerprint`, and `repo_metadata_error` fields.
RepoKeeper also stores a derived snapshot of those fields in the machine-local registry so later `scan`, `get`, `describe`, and MCP reads can reuse validated metadata when the on-disk fingerprint is unchanged.

`scan` replaces the four snapshot fields together with what it observed, so fixing a file clears the saved error and deleting it clears the saved contents. If the checkout is missing, or the checkout or file cannot be read, the last saved snapshot is kept; a read failure is saved only when there is no earlier snapshot, and is never cached by fingerprint. Registry writes that do not inspect metadata (`add`, upstream repair) leave the snapshot unchanged.

Validation rules:

* `apiVersion` and `kind` are optional, but when present must match the supported schema.
* `labels` keys follow the same key constraints as registry labels.
* `entrypoints` and `paths` must be repository-relative and cannot escape the repo root.
* Missing file means no metadata.
* Invalid file becomes an in-band per-repo error; it does not abort `scan`, `get`, or `describe`.

### 5.3 Kubectl-Style CLI Alignment (Milestone 6+)

RepoKeeper CLI should align with common `kubectl` conventions where practical, with one intentional delta: preserve colorized table output when terminal capability allows.

#### 5.3.1 Command shape

Target command grammar (additive, backwards-compatible aliases during migration):

* `repokeeper get` (status/list view)
* `repokeeper get repos` (legacy-compatible alias)
* `repokeeper describe repo <selector>`
* `repokeeper edit <selector>`
* `repokeeper delete <selector>`
* `repokeeper reconcile` (sync/reconciliation workflows)
* `repokeeper reconcile repos` (legacy-compatible alias)
* `repokeeper repair upstream` (tracking repair workflows)

Legacy command forms (`status`, `sync`, `repair-upstream`) have been removed; the kubectl-style commands above are the canonical forms.

#### 5.3.2 Output contracts

List-style commands (`get`, `reconcile`, `repair`) should converge on:

* `-o table|wide|json|yaml|name` (phase 1: `table|json`, phase 2 extends format set)
* `--no-headers`
* stable sorting and deterministic rows
* explicit per-row machine outcome fields for automation (example: `outcome=fetched|rebased|pushed|skipped_*|failed_*`)

Human-oriented table output is not an adapter contract. Machine-readable JSON and MCP schemas intended for adapters are contractual surfaces and should be versioned/documented accordingly.

Table baseline for repos:

* `NAME` (repo id short name), `PATH`, `BRANCH`, `TRACKING`, `DIRTY`, `STATUS`

The default repo table adds `ERROR_CLASS` whenever a displayed repository has an error; unclassified errors display as `unknown`. `get`/`status` emit per-repository error diagnostics on stderr and include the displayed error count in their completion summary. Filters apply before diagnostics and counting. `--quiet` suppresses the summary but retains errors. JSON and custom-column data remain on stdout, and repository errors exit with status 2.

`-o wide` extends with:

* `PRIMARY_REMOTE`, `UPSTREAM`, `AHEAD`, `BEHIND`, `ERROR_CLASS`

#### 5.3.3 Styling and color policy (intentional delta vs kubectl)

RepoKeeper should keep color by default for human table output when:

* stdout is a TTY,
* terminal supports ANSI,
* `--no-color` is not set,
* `NO_COLOR` is not set.

RepoKeeper should suppress color for machine-focused output (`json`, `yaml`, `name`) regardless of TTY.

Recommended semantic colors:

* green: healthy (`up to date`, success outcomes),
* yellow: warnings/action-needed (`dirty`, non-fatal skips),
* red: failures/errors (`diverged`, operation failures),
* blue: informational states (`mirror`, local-only).

#### 5.3.4 Filter and selector direction

Current `--only` filters remain supported.
Current selectors include:
* `--field-selector` for operational state filtering (for example, `tracking.status=diverged`)
* `-l, --selector` for shared repo-metadata label filtering (`key` and `key=value`, comma-separated AND)
* `--local-selector` for machine-local registry label filtering (`key` and `key=value`, comma-separated AND)

`--only` remains supported as shorthand aliases.

#### 5.3.5 Migration strategy

1. Add new kubectl-style command aliases and shared output primitives.
2. Move documentation/examples to new command forms.
3. Keep old forms available through at least one minor release cycle.
4. Emit deprecation notices only after parity is achieved.

## 6. Data Model

### 6.1 Repo identity

RepoKeeper uses a stable `repo_id` based on normalized remote URL, preferably `origin`.

Normalization rules (examples):

* Strip protocol/user:

    * `git@github.com:Org/Repo.git` → `github.com/Org/Repo`
    * `https://github.com/Org/Repo.git` → `github.com/Org/Repo`
* Lowercase host; preserve path case (GitHub is case-insensitive, but be conservative).
* Strip trailing `.git`.
* Strip trailing slashes.

RepoKeeper also carries an additive machine-local `checkout_id` for distinguishing multiple local checkouts that share the same `repo_id`.
By default, `checkout_id` is derived from the checkout path basename unless explicitly set in registry data.
Scans reuse the stored ID for the same repository at a known path. For new paths, a basename collision receives a path-hash suffix (and a numeric suffix if needed). Existing entries reserve their IDs even while missing.
During registry loading and upsert, stored IDs are trimmed before any allocation. Legacy entries without `checkout_id` (including whitespace-only values) use the same collision-safe allocation; explicit IDs remain reserved regardless of entry order.

### 6.2 Config files

#### 6.2.1 Machine config

Config path is resolved in this order for runtime commands (`scan`, `get`, `reconcile`):

1. `--config` flag (if provided).
2. `REPOKEEPER_CONFIG` environment variable (if set).
3. Nearest `.repokeeper.yaml` in current directory or any parent directory.
4. Platform default:

| Platform | Default path |
|----------|-------------|
| Linux | `$XDG_CONFIG_HOME/repokeeper/config.yaml` (falls back to `~/.config/repokeeper/config.yaml`) |
| macOS | `~/Library/Application Support/repokeeper/config.yaml` (falls back to `~/.config/repokeeper/config.yaml`) |
| Windows | `%APPDATA%\\repokeeper\\config.yaml` |

`repokeeper init` resolves write target in this order:

1. `--config` flag (if provided).
2. `REPOKEEPER_CONFIG` environment variable (if set).
3. Current directory: `.repokeeper.yaml`.

The registry is embedded directly in `.repokeeper.yaml` under the `registry` key. For backward compatibility, older configs may still contain `registry_path`.

Implementation: use Go's `os.UserConfigDir()` as the base, which already returns the correct platform directory.

```yaml
apiVersion: "skaphos.io/repokeeper/v1beta1"
kind: "RepoKeeperConfig"
exclude:
  - "**/node_modules/**"
  - "**/.terraform/**"
  - "**/dist/**"
ignored_paths: []
registry:
  updated_at: "2026-02-10T16:00:00-06:00"
  repos: []
defaults:
  remote_name: "origin"
  main_branch: "main"
  concurrency: 8
  timeout_seconds: 60
branch_policy:
  protected_patterns: ["main", "master", "release/*"]  # never prune candidates (path.Match globs)
  base_branch: ""        # empty => base resolved per repo
  stale_days: 0          # 0 disables staleness escalation
  require_merged: true   # trust only reachability as merge proof
```

The effective default root is the directory containing the active config file.

This file is the home for machine-local policy and execution defaults. It is not the source-controlled metadata surface for shared repository context.

`branch_policy` is machine-local retention and protection policy for local-branch
prune-safety classification (see ADR-0014/ADR-0015). `protected_patterns` is a
distinct set from the `--protected-branches` rebase knob and never alters rebase
behavior. `base_branch` is resolved per repository when empty (registry branch →
upstream-derived → `defaults.main_branch`). Malformed globs, an over-broad `*`, a
glob-shaped `base_branch`, or a negative `stale_days` are rejected at load
(fail-closed). Policy affects classification only; it never deletes a branch.

#### 6.2.2 Registry (embedded in machine config by default)

Per-machine mapping of stable repo identity to one or more local checkout entries.

```yaml
updated_at: "2026-02-10T16:00:00-06:00"
repos:
  - repo_id: "github.com/example/tools-foo"
    checkout_id: "tools-foo"
    path: "/Users/shawn/code/tools-foo"
    remote_url: "git@github.com:example/tools-foo.git"
    type: "checkout"    # checkout | mirror
    branch: "main"      # optional preferred branch for checkout clones
    repo_metadata_file: "/Users/shawn/code/tools-foo/.repokeeper-repo.yaml"
    repo_metadata_fingerprint: "file:/Users/shawn/code/tools-foo/.repokeeper-repo.yaml:123:1774500000000000000"
    repo_metadata: {}
    last_seen: "2026-02-10T16:00:00-06:00"
    status: "present"   # present | missing | moved
```

**Registry staleness detection:**

During `scan`, RepoKeeper validates every existing registry entry:

* If the path still exists and contains a valid git repo → update `last_seen`, mark `present`.
* If the path no longer exists on disk → mark `missing`. The entry is **retained** (not deleted) so users can see what disappeared.
* If the same `repo_id` is found with a different `checkout_id` → retain both checkout entries.
* A new path without an explicit checkout identity is registered separately, even if another checkout with the same basename is missing. Path absence alone never establishes a move or transfers local metadata.
* If a caller supplies the same `repo_id` and an explicit existing `checkout_id` at a different path → mark that checkout entry `moved` and update the path. Discovery does not supply explicit IDs for new paths.

**Binding a live checkout to its registry entry:**

`repo_id` derives from the live remote URL, so it changes when the remote does, while the path keeps identifying the checkout. Status, filters, and reconciliation therefore look an entry up in this order:

1. `repo_id` and path both match.
2. The path alone matches. A changed remote still binds to the entry at the same path, which is what lets `--only remote-mismatch` and `--reconcile-remote-mismatch` see the change.
3. The `repo_id` alone matches (the checkout moved).

Paths compare as `scan` compares them (cleaned; case-insensitive on Windows), so each path maps to one entry. Accepting the live remote with `--reconcile-remote-mismatch registry` updates both `remote_url` and `repo_id`. The entry keeps its `checkout_id` unless another checkout already holds that ID under the new `repo_id`; then it gets a fresh one, allocated as discovery would, so no two entries share a (`repo_id`, `checkout_id`) key. `git` mode restores the registry URL on the checkout and leaves the entry unchanged.

`repokeeper get` surfaces missing/moved repos so the user can act:

* `--only missing` — show only repos whose paths no longer exist.
* Missing repos older than a configurable threshold (default: 30 days, `registry_stale_days` in config) can be auto-pruned with `repokeeper scan --prune-stale`.

*(Optional future)* Global manifest for cross-machine "missing repos" reconciliation.

### 6.3 Status JSON schema (v1)

Top-level:

```json
{
  "apiVersion": "skaphos.io/repokeeper/v1",
  "generated_at": "…",
  "repos": [
    {
      "repo_id": "github.com/org/repo",
      "path": "…",
      "bare": false,
      "remotes": [
        { "name": "origin", "url": "git@github.com:org/repo.git" },
        { "name": "upstream", "url": "git@github.com:upstream-org/repo.git" }
      ],
      "primary_remote": "origin",
      "head": { "branch": "main", "detached": false },
      "worktree": { "dirty": true, "staged": 1, "unstaged": 2, "untracked": 0 },
      "tracking": {
        "upstream": "origin/main",
        "status": "ahead|behind|diverged|equal|gone|none",
        "ahead": 2,
        "behind": 0
      },
      "remote_tracking_refs": {
        "stale_count": 2,
        "stale": ["origin/merged-pr", "upstream/old-topic"]
      },
      "local_branches": {
        "branches": [
          {
            "name": "feature/done",
            "is_current": false,
            "checked_out_elsewhere": false,
            "protected": false,
            "upstream": "origin/feature/done",
            "upstream_status": "gone",
            "ahead": null,
            "behind": null,
            "merged_into_base": true,
            "patch_equivalent_to_base": null,
            "last_commit_at": "…",
            "category": "safe_to_prune",
            "reasons": ["merged_into_base"]
          }
        ]
      },
      "repair_upstream_suggestion": true,
      "submodules": { "has_submodules": true },
      "last_sync": { "ok": true, "at": "…", "error": "" }
    }
  ]
}
```

Field notes:

* **`bare`** — `true` for bare repos. When bare, `worktree` is `null` (no working tree to inspect).
* **`remotes`** — all configured remotes for the repo, not just one. The `primary_remote` field indicates which remote was used for `repo_id` derivation.
* **`primary_remote`** — preference order: `origin` > first alphabetically. Used for repo identity and tracking status.
* **`tracking.ahead`** / **`tracking.behind`** — integer counts. Both `0` when `status` is `"equal"`. Both `null` when `status` is `"gone"` or `"none"` (no upstream to compare against).
* **`repair_upstream_suggestion`** — optional boolean emitted on repos with `tracking.status == "gone"`, indicating that `repokeeper repair upstream` is the suggested inspection and repair path.
* **`remote_tracking_refs`** — a read-only hygiene signal produced with `git remote prune --dry-run`. `stale_count` and `stale` describe refs a later fetch/prune would remove. When a remote cannot be queried, `inspection_error` is populated and the repository inspection continues.
* **`local_branches`** — a read-only prune-safety classification of every local branch (see ADR-0014). Each branch carries a `category` (`keep` / `safe_to_prune` / `probably_safe` / `needs_review`) and machine-readable `reasons`. A positive integration signal — reachability (`merged_into_base`) or, when policy permits, patch-equivalence (`patch_equivalent_to_base`) — is required for any prune category; only `safe_to_prune` is auto-prune-eligible, and `probably_safe` is review-required. Tri-state signals are `null` when a check was unavailable. When enumeration fails, `inspection_error` is populated. This is a read-only signal: no branch is deleted. The `category`/`reasons` vocabulary is part of this `v1` contract.
* **`apiVersion`** — identifies the schema of this JSON contract (see the stability policy below). When filtered to `diverged`, the top-level object additionally carries a `diverged` advice array; `apiVersion` is unchanged by that filter.

> The consumer-facing version of this contract — the full surface inventory, read/mutation
> classifications, and migration notes for adapter authors — is published at
> [docs/adapter-contract.md](docs/adapter-contract.md). This section remains the schema reference.

Standalone adapters declare and enforce both a bounded core-release range and exact supported output
contract identifiers, plus the capabilities each feature requires. Core, output-contract, MCP
protocol, and adapter versions are independent. The declaration, runtime checks, unsupported-version
behavior, and adapter test obligations are defined in
[the adapter compatibility policy](docs/adapter-contract.md#11-declaring-which-core-versions-you-support).

#### JSON output schema stability policy

**Every** adapter-facing machine-readable surface is a contractual surface (§"adapter contract": machine-readable JSON is versioned/documented, unlike human-oriented table output) — not just `get` / `status`. Each is identified by the top-level `apiVersion`, currently `skaphos.io/repokeeper/v1`. The contract:

* **Every adapter-facing response carries `apiVersion`.** No adapter-facing surface emits a bare top-level array; each wraps its payload in an envelope so an adapter can determine compatibility from the first response, with no separate handshake call.
* **Additive changes are non-breaking and do not bump `apiVersion`.** Adding a new top-level or per-record field is always allowed; consumers must ignore unknown fields.
* **Breaking changes bump `apiVersion`.** Removing or renaming a field, changing a field's type, changing the meaning of an existing enum value, **or adding a new enum value** to an existing field, is breaking. (Adding a value is breaking because a consumer switching exhaustively over the value space breaks on it.) The version moves forward (`v1` → next) and the change is documented here.
* **Required collection payloads marshal as `[]`, never `null`** and never as an omitted field, so an adapter's parse path is uniform. Optional nested collections may be omitted when empty.
* The output `apiVersion` is versioned **independently of the config `apiVersion`** (`internal/config`) and of the repo-metadata `apiVersion` (`internal/repometa`, which uses its own unprefixed `repokeeper/vN` scheme and has never shared a value with either). The output contract and the config schema did share a single beta value until the output contract was promoted to `v1` for the 2.0.0 release; they are now deliberately different, and a bump to one still does not require a bump to another. The config value in particular is written into user `.repokeeper.yaml` files and validated on load, so it cannot follow the output contract. (The superseded value is deliberately not spelled out here — the drift test below rejects any stale version token in this section.) `TestContractVersionIsIndependentOfOtherSchemas` pins all three to their own literals, so defining one in terms of another fails the build.
* The value is sourced from a single constant (`contract.APIVersion` in `internal/contract`), shared by the CLI and the MCP server so the two cannot drift. A test (`TestDesignDocNamesStatusJSONAPIVersion`) enumerates every contract-version token in this section and asserts each equals the current constant. It matches tokens rather than asking whether the current value appears anywhere: `skaphos.io/repokeeper/v1` is a prefix of `…/v1beta1`, so a `strings.Contains` check passed against the stale documented version and guarded nothing.

MCP config and registry resources use explicit transport DTOs in `internal/mcpserver/resource_results.go`,
separate from the YAML persistence types. Registry entries use snake_case fields, `repos` is always an
array, and unknown `updated_at` / `last_seen` observations are omitted. Known observations are UTC
RFC3339 timestamps. Config-embedded registries use the same DTO and URL redaction as direct resources.
This completes the resource field-shape migration for 2.0.0 without changing stored YAML.

`get` / `status` inspects current metadata in memory without saving the config or registry, including filtered and repeated reads. Explicit root rescans and applied remote-mismatch reconciliation retain their persistence paths.

`describe -o json` inspects current metadata without persisting a cache refresh. Table output retains
the existing cache behavior. Fatal invocation errors produce no JSON; completed batch reports may
carry per-repository errors and a nonzero exit status together with a valid envelope. Consumers must
inspect both. The published inventory is checked against live CLI/MCP registrations, and real-process
tests enforce read behavior, error framing, and shared record parity.

### 6.4 Sync (reconcile) JSON schema

`reconcile -o json` (alias `sync -o json`) emits the contract envelope with the per-repo result objects under `results` — one record per repo in the sync set. The same per-record fields appear in the other action commands (`scan`, `repair upstream`) and in the MCP `plan_sync`/`execute_sync` results, so CLI and MCP consumers parse identical records:

```json
{
  "apiVersion": "skaphos.io/repokeeper/v1",
  "results": [
    {
      "repo_id": "github.com/org/repo",
      "path": "/home/user/work/org/repo",
      "action": "git fetch --all --prune",
      "outcome": "fetched",
      "ok": true,
      "remote_tracking_refs": {
        "stale_count": 1,
        "stale": ["origin/merged-pr"]
      }
    },
    {
      "repo_id": "github.com/org/no-upstream",
      "path": "/home/user/work/org/no-upstream",
      "action": "",
      "outcome": "skipped_no_upstream",
      "ok": true,
      "error": "skipped-no-upstream"
    }
  ]
}
```

Until 2.0.0 this surface emitted a bare top-level array. That shape was chosen deliberately, to keep CLI and MCP records identical, but an array has nowhere to carry `apiVersion` — so an adapter could detect a breaking change on `get`/`status` and nowhere else. 2.0.0 wraps every adapter-facing surface, CLI and MCP together, which preserves the record parity the array shape existed to protect while making the contract version discoverable everywhere.

Field notes:

* **`outcome`** — the typed `OutcomeKind` (`fetched`, `rebased`, `pushed`, `skipped_no_upstream`, `skipped_missing`, `failed_fetch`, etc.). With `--dry-run` the planned variants are emitted (`planned_fetch`, `planned_push`, `planned_checkout_missing`) and **`planned`** is `true`.
* **`ok`** — `false` only for operational failures (and `skipped_missing`); intentional skips report `ok: true` with a populated **`error`** reason. Exit-code behavior is independent of this field and unchanged by `-o json`.
* **`error`** / **`skip_reason`** — omitted when empty.
* **`remote_tracking_refs`** — included in dry-run plans so callers can see which refs the planned fetch/prune would remove. Detection failures are reported as `inspection_error` without turning an otherwise valid fetch plan into a failure.
* The shape is a stable adapter surface: additive fields are non-breaking; renaming/removing a field or changing a value's meaning is a break. The DTO lives in `cmd/repokeeper` (`syncResultJSON`).

The real-process regression in `test/e2e/sync_plan_parity_spec_test.go` compares this CLI array against MCP `structuredContent.plan` on the same disposable workspace. It verifies selected paths, actions, outcomes, `ok`, `planned`, `error`, `skip_reason`, and remote-tracking details while preserving configuration, registry, refs, HEAD, and dirty files. MCP emits an explicit false `planned` for skips/failures, where CLI may omit it. MCP planning continues after per-repository failures, matching CLI's default and `execute_sync`; the unsupported sync `label_selector` is rejected rather than ignored.

## 7. Git Operations (Engine Contract)

RepoKeeper shells out to the installed `git` binary for parity with real-world behavior. Use Go git libraries only when the CLI is a poor fit (performance, missing capability, or brittle parsing), and document any such fallback.

### 7.0 Git CLI Strategy & Compatibility Matrix

RepoKeeper makes a **closed** compatibility claim for exactly Git `2.53`, `2.54`, and `2.55`. It does not infer support for older or newer lines from a numeric minimum. The executable source of truth is [`test/e2e/testdata/git-compatibility.json`](test/e2e/testdata/git-compatibility.json); it pins every archive, checksum, runner image, and exact patch. Adding a new Git minor retires the oldest line in the same reviewed change.

| Environment | Git 2.53 | Git 2.54 | Git 2.55 | Routine representative |
| --- | --- | --- | --- | --- |
| Linux (`ubuntu-24.04`) | 2.53.0 | 2.54.0 | 2.55.0 | 2.55.0 |
| macOS (`macos-15`) | 2.53.0 | 2.54.0 | 2.55.0 | 2.54.0 |
| native Windows (`windows-2025`) | 2.53.0.windows.1 | 2.54.0.windows.1 | 2.55.0.windows.1 | 2.55.0.windows.1 |
| WSL1 / Ubuntu 24.04 (`windows-2025`) | 2.53.0 | 2.54.0 | 2.55.0 | 2.54.0 |

Provisioning Git on four runner images is too costly to repeat for every change, so routine pull request CI does not execute the matrix at all. All twelve cells run on the release pull request, gating the merge that cuts the version, and again on the pushed tag, where they produce the exact, unique, successful evidence required before publication. The four representatives remain available as the `routine` scope for local and on-demand runs. WSL uses the checksum-pinned Canonical Noble `20240423` root filesystem and never falls back to native Windows, WSL2, or runner Git.

The compatibility audit covers every command family delegated by `internal/gitx` and `internal/vcs`: `rev-parse`, `remote`, `remote get-url`, `remote prune --dry-run`, `config`, `status --porcelain=v1`, `symbolic-ref`, `for-each-ref` (including merged and tracking formats), `rev-list`, `fetch`, `pull --rebase`, `push`, `branch --set-upstream-to`, `remote set-url`, `stash`, `reset --hard`, `clean`, `clone`, and `cherry`. Changes to those invocations require updating the declaration and matrix tests.

Experimental multi-VCS compatibility matrix:

| VCS | Support level | Discovery | Status | Sync (safe) | Notes |
| --- | --- | --- | --- | --- | --- |
| Git | default | Yes | Yes | Yes (`fetch --all --prune --prune-tags`) | Full feature path |
| Mercurial (`hg`) | experimental | Yes | Yes | Partial (`hg pull`) | `--update-local` rebase/push/stash flows are intentionally unsupported |

## 9. Stretch Goals

### 9.1 Multi-VCS Support (Hg)

RepoKeeper is **Git-first**, but the architecture should stay adapter-friendly so Mercurial (hg) support doesn’t require a rewrite. This affects layout decisions early:

* Keep core orchestration in `internal/engine/` and add a thin VCS adapter interface (discover/status/sync).
* Implement Git as the default adapter; treat Hg as optional, stretch target.
* Maintain a per-VCS compatibility matrix (minimum supported + tested tool versions).
* Keep CLI flags extensible (example: `--vcs git,hg`) without changing defaults.
* Keep non-Git adapters explicitly marked experimental until sync/repair parity is proven.

### 7.1 Detection commands

* **Verify repo:** `git rev-parse --is-inside-work-tree`
* **Detect bare repo:** `git rev-parse --is-bare-repository` — returns `true` for bare repos.
* **Determine git dir:** `git rev-parse --git-dir`
* **List all remotes:** `git remote` — enumerate all configured remotes.
* **Remote URL (per remote):** `git remote get-url <name>` — called for each remote. Primary remote selection: prefer `origin`, fall back to first remote alphabetically.
* **Stale remote-tracking refs (per remote):** `git remote prune --dry-run -- <name>` — queries the remote and parses only `* [would prune] <ref>` records. The dry-run does not update local refs. Remote names follow `--` to prevent option injection.
* **Dirty state:** `git status --porcelain=v1` — **skip for bare repos** (no working tree).
* **Current branch:** `git symbolic-ref --quiet --short HEAD` (if fails → detached) — **skip for bare repos**.
* **Submodule presence** (no recursion):

    * check file `.gitmodules` exists AND has at least one `submodule.*.path` entry:

        * `git config --file .gitmodules --get-regexp ^submodule\\..*\\.path$`

#### Bare repo handling

Bare repos (cloned with `--bare`) have no working tree. RepoKeeper detects them via `git rev-parse --is-bare-repository` and adjusts behavior:

* `worktree` in status output is `null`.
* `head.branch` / `head.detached` are still reported (bare repos have HEAD).
* Fetch/prune operates normally on bare repos.
* Bare repos are flagged in table output with a `[bare]` indicator.

### 7.2 Tracking status (preferred)

Use `git for-each-ref` to get upstream + ahead/behind + gone status in one pass.

Example:

* `git for-each-ref refs/heads --format="%(refname:short)|%(upstream:short)|%(upstream:track)|%(upstream:trackshort)"`

To get exact ahead/behind counts (when upstream exists and is not gone):

* `git rev-list --left-right --count <branch>...@{upstream}`

Notes:

* `%(upstream:track)` can emit `"[gone]"` when the upstream ref is missing ([Git][3])
* This is the cleanest way to detect "dangling upstream"

### 7.3 Sync operation (core action)

Per repo:

* `git fetch --all --prune --prune-tags --no-recurse-submodules`

`--no-recurse-submodules` explicitly disables recursive fetching of submodules ([Git][2])

Optional additional defense:

* `git -c fetch.recurseSubmodules=false fetch …`

### 7.4 Error handling guidelines

* Capture combined stdout/stderr.
* Classify errors:

    * auth/permission
    * remote missing
    * not a repo / corrupted repo
    * network/timeouts
* Persist last error in status output.

## 8. Architecture

### 8.1 Packages (Go)

Module: `github.com/skaphos/repokeeper/v2`

```
/cmd/repokeeper/              # cobra commands (main entry point)
/internal/config/             # config load/save, platform path resolution
/internal/registry/           # registry load/save, staleness detection
/internal/discovery/          # scan roots for repos, glob/exclude
/internal/gitx/               # git execution helpers, output parsing
/internal/model/              # RepoStatus structs, JSON types
/internal/engine/             # orchestration: status, sync, scan (core logic)
/internal/mcpserver/          # MCP server adapter over the engine (ADR-0001)
/.github/workflows/           # CI: lint, test, build, release
/.golangci.yml                # linter configuration
/.goreleaser.yaml             # release configuration
```

Each `internal/` package has a corresponding `*_suite_test.go` (Ginkgo bootstrap) and `*_test.go` files.

### 8.2 CLI framework

Use Cobra for subcommands, flags, help text ([GitHub][4])

Config loading: YAML (either viper or lightweight YAML parsing).

### 8.3 Concurrency model

* A worker pool processes repos for `get` and `reconcile`.
* Concurrency is bounded by `--concurrency`.
* Each repo action has a context timeout.

### 8.4 TUI model (withdrawn)

Retired under [ADR-0017](docs/adr/0017-retire-the-tui.md); see §5.2.

## 9. Future: Cross-Machine Registry Sync

A key future capability is **pushing your repo structure to other machines** so you can reconcile what's cloned where and potentially auto-clone missing repos.

### 9.1 Architecture considerations (factor in now)

The v1 data model should be designed so the registry is **portable and mergeable**:

* **`repo_id` is the cross-machine join key** — the normalized remote URL is machine-independent by design.
* **`checkout_id` is the machine-local checkout key** — it distinguishes multiple local clones of the same upstream without redefining `repo_id`.
* **Registry is serializable** — YAML/JSON, no machine-specific binary state. Already the case.
* **Timestamps on entries** — `last_seen` per repo enables conflict resolution (last-writer-wins or newest-wins). Added in §6.2.2.
* **Metadata snapshots are derived cache** — export/import should strip repo-metadata snapshot cache fields by default and rebuild them locally.

### 9.2 Planned sync mechanisms (future, not v1)

* **File-based:** Baseline export/import is implemented in v1 (`repokeeper export` / `repokeeper import`). Future work can extend this with remote targets (cloud drive, git repo, S3 bucket).
* **Network-based:** Lightweight HTTP/gRPC server mode (`repokeeper serve`) that other machines can push/pull registries to/from.
* **Git-based:** Store registries in a dedicated git repo (for example, a `repokeeper/registries/` folder) and sync via git itself — dogfooding.

### 9.3 Reconciliation (future)

Given registries from multiple machines, RepoKeeper can produce a **global manifest** showing:

* Which repos exist on which machines.
* Which repos are missing from a given machine.
* Optionally: `repokeeper clone-missing` to clone repos that exist elsewhere but not locally.

> **v1 action item:** No sync code is needed, but ensure the registry schema and `repo_id` normalization are stable enough to be shared across machines without breaking.

## 10. Open Questions (explicitly deferred)

* Auto-update `main` safely (future).
* Auto-clean local branches (future).
* Better handling for worktrees and submodules status display (future).
* Network sync transport choice (HTTP vs gRPC vs git-based) (future).
* Authentication/authorization for network sync (future).
* Conflict resolution strategy when two machines modify the same repo entry (future).

---

## Appendix A — Why `for-each-ref` is preferred for tracking/gone

`git for-each-ref` supports upstream fields and can emit `"[gone]"` when upstream refs are missing, making it a reliable way to detect stale tracking relationships ([Git][3])

[2]: https://git-scm.com/docs/git-fetch "Git - git-fetch Documentation"
[3]: https://git-scm.com/docs/git-for-each-ref "git-for-each-ref Documentation - Git"
[4]: https://github.com/spf13/cobra "spf13/cobra: A Commander for modern Go CLI interactions - GitHub"
[6]: https://onsi.github.io/ginkgo/ "Ginkgo - A Go Testing Framework"
[7]: https://onsi.github.io/gomega/ "Gomega - A Go Matcher Library"
[8]: https://golangci-lint.run/ "golangci-lint - Fast Go linters runner"
[9]: https://goreleaser.com/ "GoReleaser - Release Go projects as fast and easily as possible"
