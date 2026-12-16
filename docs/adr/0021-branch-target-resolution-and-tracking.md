# ADR-0021: Branch Target Resolution and Tracking Policy

**Status:** Proposed
**Date:** 2026-12-16
**Author:** Shawn Stratton

## Context

[ADR-0002](0002-branch-switch-workflow.md) makes branch switching a separate plan -> confirm ->
execute workflow. It names seven classifications, requires deterministic target resolution, and
allows a local tracking branch to be planned when exactly one remote has the requested name.

It leaves these questions open, and the planner ([#281][i281]) and CLI command ([#280][i280]) would
otherwise each answer them:

- `blocked-detached` is named, but no rule says when it applies or whether it can be overridden.
- A worktree may be switched dirty under "an explicit policy or option", without saying what counts
  as dirty or what the option permits. `model.Worktree.Dirty` is true for untracked files alone, yet
  ADR-0002 has a separate `blocked-untracked-conflict`.
- Several classifications can apply to one repository, and no order is given.
- An ambiguous name may return "an explicit error or `needs-review`", which is two outcomes.
- Nothing says how an upstream is chosen, shown, or protected once a branch already has one.

Git's own defaults do not settle them safely. `checkout.defaultRemote` silently picks one of several
remotes, `git switch` overwrites an ignored file that the target branch tracks, and leaving a
detached HEAD can strand commits with only a warning.

## Decision

RepoKeeper resolves a branch target with the rules below. Each repository gets exactly one ADR-0002
classification. This ADR refines ADR-0002 and does not supersede it.

### Request

A request is one branch name, an optional remote name, and an optional dirty-worktree allowance.

- The name is literal and case-sensitive. `origin/foo` means a branch named `origin/foo`; a remote is
  only ever selected through the separate remote input.
- A name that is not a valid branch name, including shorthands such as `-` and `@{-1}`, fails the
  whole request before any repository is planned.
- Tags, commit IDs, and other revisions are never targets. A switch never detaches HEAD.
- Planning reads local refs only and does not fetch. A remote "has" a branch when the remote is
  configured and `refs/remotes/<remote>/<branch>` exists locally.

### Target resolution

The first matching row applies.

| Local branch | Remote input | Remotes that have the branch | Result |
| --- | --- | --- | --- |
| any | names a remote that is not configured | any | `blocked-missing-target` (`remote_not_configured`) |
| exists | none | any | use the local branch |
| exists | given, and the branch's upstream is that remote's branch of the same name | any | use the local branch |
| exists | given, and the branch has another upstream or none | any | `needs-review` (`upstream_mismatch`) |
| absent | given | that remote has it | create a tracking branch from that remote |
| absent | given | that remote does not | `blocked-missing-target` (`target_not_on_remote`) |
| absent | none | exactly one | create a tracking branch from that remote |
| absent | none | two or more | `needs-review` (`ambiguous_remote`) |
| absent | none | none | `blocked-missing-target` (`target_not_found`) |

An ambiguous result lists every candidate remote, sorted by name. Nothing breaks the tie: not the
primary remote, not `checkout.defaultRemote`, and not the candidates pointing at the same commit. The
operator resolves it by naming the remote.

### Classification order

The first matching row sets the classification and its leading reason code.

| # | Condition | Classification | Reason code |
| --- | --- | --- | --- |
| 1 | The backend is unsupported, the repository is bare, HEAD has no commit, or any required check failed | `needs-review` | `unsupported_backend`, `no_worktree`, `head_unborn`, `inspection_failed` |
| 2 | Target resolution returned a classification | as resolved | as resolved |
| 3 | The target is already checked out here | `switch-ready`, no action | `already_on_target` |
| 4 | A merge, rebase, cherry-pick, revert, or bisect is in progress | `needs-review` | `operation_in_progress` |
| 5 | HEAD is detached | `blocked-detached` | `head_detached` |
| 6 | The target is checked out in another worktree | `needs-review` | `checked_out_elsewhere` |
| 7 | Tracked files have staged, unstaged, or unmerged changes, and the allowance below does not apply | `blocked-dirty` | `tracked_changes` |
| 8 | An untracked or ignored path would be overwritten by the target | `blocked-untracked-conflict` | `untracked_conflict` |
| 9 | A tracking branch must be created | `needs-create-tracking` | `create_from_remote` |
| 10 | Otherwise | `switch-ready` | `local_branch` |

When the result is not executable, other blockers that also apply are listed after the leading reason,
in table order, so an operator does not discover them one at a time.

Only `switch-ready` and `needs-create-tracking` are executable, and only after confirmation. Every
other classification is skipped and reported. No general "force" option makes them executable.

### Detached HEAD

A detached HEAD always blocks, even when the commit is reachable from a branch. There is no override.
The rationale names the current commit and says whether any branch, tag, or remote-tracking ref
contains it, because switching away would otherwise strand it. The operator attaches HEAD with Git
first.

### Dirty worktree

- Dirty means changes to tracked files. Untracked files block only when they collide with a path in
  the target; otherwise they stay in place and the plan reports their count.
- An ignored file that collides counts as a conflict, because Git would overwrite it without asking.
- The dirty-worktree allowance is an explicit option on one request; no configuration setting turns it
  on. It applies only when no changed path differs between HEAD and the target, so the changes carry
  over untouched. The plan then adds the reason `dirty_allowed`. If any changed path differs, the
  result stays `blocked-dirty`.
- The allowance never covers row 8. Nothing in this workflow stashes, merges, or discards changes.

### Branch creation and upstream tracking

- A branch is created only for `needs-create-tracking`: a local branch with the requested name, at the
  remote-tracking ref's commit, with that ref as its upstream. The result does not depend on
  `branch.autoSetupMerge` or `checkout.guess`.
- An existing local branch is used as it is. Its upstream is never set, changed, or removed, and the
  branch is never fast-forwarded, rebased, or reset. A missing or gone upstream does not block; the
  plan reports it as `no_upstream` or `upstream_gone`. Repairing it belongs to `repair upstream`.
- The workflow never creates a branch from HEAD or the base branch, never creates a remote branch, and
  never pushes.

### Preview

Every plan entry states:

- the current branch, or the detached commit;
- the requested branch and remote;
- the classification, ordered reason codes, and a readable rationale;
- the action: none, switch, or create and switch;
- the target branch's upstream, or that it has none;
- for a creation, the new branch name, source ref, source commit, and upstream to be configured.

`needs-create-tracking` must be visibly different from a plain switch before confirmation. A
`blocked-missing-target` rationale says that refs are as of the last fetch.

Execution does only what the confirmed plan states. It re-checks each repository first, and skips it
with the reason `plan_stale` if the classification, current HEAD, or target commit has changed.

### Surfaces

The CLI and MCP use one planner and accept the same request, so the same repository state produces the
same classification and reasons on both. The CLI may then confirm and execute. MCP returns the plan
only and never executes a branch switch (ADR-0002).

Each repository is planned on its own; one repository's result never changes another's. This document
uses ADR-0002's spelling for classifications. JSON output writes them in snake_case
(`blocked_dirty`), as #281 lists them and as ADR-0014 does for prune categories.

## Consequences

### Positive

- Every case in [#283][i283] has one outcome that can be tested from a table.
- A preview names the branch, commit, and upstream that will exist afterwards.
- No path through the workflow discards local changes, ignored files, or detached commits.

### Negative

- It is stricter than Git. Operators must attach a detached HEAD themselves, and must name a remote
  where `checkout.defaultRemote` would have chosen one.
- The planner needs signals RepoKeeper does not collect today: operations in progress, paths that
  differ between HEAD and the target, and untracked or ignored collisions.
- Not fetching means a recently pushed branch is reported as missing until the next fetch, and a
  branch deleted on the remote can still be used as a source.

### Neutral

- Reason codes become part of the JSON contract once a command emits them.

## Alternatives Considered

### 1. Follow Git's own branch guessing

**Rejected because:** the result would depend on each machine's Git configuration, and
`checkout.defaultRemote` is the guess among remotes that ADR-0002 forbids.

### 2. Use the primary remote to break ties

**Rejected because:** forks commonly carry the same branch names with different commits. The wrong
choice is easy to miss and sets the wrong upstream.

### 3. Allow leaving a detached HEAD when its commit is reachable

**Rejected for now because:** no work would be lost, but a detached HEAD is often deliberate, such as
a pinned tag or a bisect. A later ADR can add an option if the block proves too strict.

### 4. Treat any untracked file as dirty

**Rejected because:** `blocked-untracked-conflict` could then never be reached, and harmless stray
files would block most switches.

### 5. Fetch before planning

**Rejected because:** a plan must be free of side effects, and fetching belongs to sync
([ADR-0003](0003-sync-policy-and-execution-modes.md)).

## Links

- Refines: [ADR-0002: Branch Switch and Checkout Workflow Boundaries](0002-branch-switch-workflow.md)
- Surfaces: [ADR-0001: MCP server](0001-mcp-server.md), [ADR-0017: Retire the TUI](0017-retire-the-tui.md)
- Reason-code precedent: [ADR-0014](0014-local-branch-prune-safety-classification.md)
- Policy issue: [#283][i283]. Implementation: [#281][i281] (planner), [#280][i280] (CLI)

[i280]: https://github.com/skaphos/repokeeper/issues/280
[i281]: https://github.com/skaphos/repokeeper/issues/281
[i283]: https://github.com/skaphos/repokeeper/issues/283
