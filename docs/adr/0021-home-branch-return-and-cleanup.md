# ADR-0021: Home Branch Return and Cleanup

**Status:** Proposed
**Date:** 2026-12-16
**Author:** Shawn Stratton
**Supersedes:** the Initial Scope of [ADR-0002](0002-branch-switch-workflow.md) (single-repository switching)

## Context

[ADR-0002](0002-branch-switch-workflow.md) makes branch switching a separate plan -> confirm ->
execute workflow. Its first target was switching one repository to a branch the operator names, with
"return selected repositories to their default branch" as a possible later batch workflow.

The need turned out to be the batch workflow ([#427][i427]). After feature work, many repositories sit
on finished topic branches, with more finished branches and linked worktrees beside them. Switching
one repository to any branch is already served by `git switch`. The branch to return to is not always
the default branch, so it has to be configurable.

Existing data does not answer "which branch is home":

- `registry.Entry.Branch` is the branch to clone, not a home setting. `scan` leaves it empty, `add`
  stores `--branch`, the MCP add tool stores the branch the clone checked out, and `export` writes the
  checked-out branch into its bundle, which `import` then keeps.
- `resolveBaseBranchName` (`internal/engine/prune.go`) falls back to the upstream of the checked-out
  branch. On a pushed topic branch, that is the topic branch itself.
- `defaults.main_branch` is always filled in with `main`, so an operator's choice cannot be told apart
  from the default.

ADR-0002 also leaves open which classification wins when several apply, when a detached HEAD or dirty
worktree blocks, and how an upstream is chosen and shown.

## Decision

RepoKeeper gets one workflow that returns each selected repository to its home branch and then,
optionally, cleans up. Arbitrary branch switching is not planned. ADR-0002's workflow separation,
safety defaults, classification names, and interface boundaries still apply.

### Home branch resolution

The first level that is set decides the home branch:

| # | Level | Source reported in the plan |
| --- | --- | --- |
| 1 | An input for this run | `run` |
| 2 | `home_branch` on the repository's registry entry | `repository` |
| 3 | A matching rule in `return_home.rules` | `rule` |
| 4 | `return_home.branch` | `workspace` |
| 5 | The remote's default branch | `remote_default` |

- A level that is set is final. If its branch does not exist in a repository, that repository is
  blocked. Resolution never falls through to a lower level.
- Two or more matching rules are fine when they name the same branch. When they name different
  branches, the home branch is unresolved (`home_rule_conflict`) and the plan lists the rules. Rule
  order never matters.
- Level 5 reads `refs/remotes/<remote>/HEAD` for `origin`, or for the only remote when there is just
  one. If there is no such remote, or that ref is missing or points at a ref that does not exist, the
  home branch is unresolved.
- The checked-out branch, its upstream, `registry.Entry.Branch`, `defaults.main_branch`, and
  `branch_policy.base_branch` are never used.

An unresolved home branch is reported and the repository is skipped.

### Configuration

These are machine-local operator settings, so they belong in `.repokeeper.yaml`
([ADR-0005](0005-config-vs-repo-metadata-ownership.md)), never in `.repokeeper-repo.yaml`. The values
shown are the defaults, apart from the example rule:

```yaml
return_home:
  branch: ""                  # empty = use the remote's default branch
  rules:
    - local_selector: "team=platform"
      branch: "develop"
  cleanup:
    branches: false
    worktrees: false
    branch_categories: ["safe_to_prune"]
    worktree_categories: ["safe_to_remove"]
    min_age_days: 7           # 0 = no minimum
```

The per-repository setting is a new optional `home_branch` field on the registry entry, set with
`edit`. It applies to that checkout only.

`local_selector` uses the `--local-selector` syntax and matches machine-local labels only. Labels from
`.repokeeper-repo.yaml` do not match, so a change pulled into a repository cannot change what
RepoKeeper does to it.

An input for one run may replace the branch or any cleanup setting, under the same validation.

Validation fails closed. Loading the config fails when:

- `return_home` contains an unknown key;
- a branch is not a valid Git branch name, or is a glob;
- a rule has no branch, or its selector is empty or does not parse;
- two rules have the same selector and different branches;
- `min_age_days` is negative;
- a category is unknown, or is `keep` or `needs_review`;
- `worktrees` is true before worktree cleanup exists ([#397][i397]).

An invalid `home_branch` on a registry entry makes only that repository unresolved (`home_invalid`).
Defaults are seeded before the file is read, so an explicit `false`, `0`, or `[]` is kept, as
[ADR-0015](0015-branch-retention-and-protection-policy.md) requires for `branch_policy`.

### Home branch and base branch

The two answer different questions and never feed each other. The home branch is where a checkout
returns to. The base branch (`branch_policy.base_branch`, ADR-0015) is what counts as merged. A
repository whose home is `develop` still has its branches judged against its base.

Cleanup must use a base branch that does not depend on what is checked out. `resolveBaseBranchName`
does not guarantee that today, so cleanup must not execute until it does.

### Finding the home branch in a repository

Planning reads local refs only and does not fetch. The first matching row applies.

| Local branch | Remotes that have the branch | Result |
| --- | --- | --- |
| exists | any | use the local branch |
| absent | the remote that level 5 resolved it from | create a tracking branch from that remote |
| absent | exactly one | create a tracking branch from that remote |
| absent | two or more | `needs-review` (`ambiguous_remote`) |
| absent | none | `blocked-missing-target` (`target_not_found`) |

An ambiguous result lists the candidate remotes, sorted by name. Nothing breaks the tie, including the
primary remote and `checkout.defaultRemote`.

A created branch starts at the remote-tracking ref's commit and tracks that ref, whatever
`branch.autoSetupMerge` says. An existing local branch is used as it is: its upstream is never changed,
and it is never fast-forwarded, rebased, or reset. The plan reports a missing or gone upstream, or that
the branch is behind. Updating it belongs to [#277][i277].

### Return classification

Each repository gets one classification. The first matching row sets it and its leading reason code.

| # | Condition | Classification | Reason code |
| --- | --- | --- | --- |
| 1 | The backend is unsupported, the repository is bare, HEAD has no commit, or a required check failed | `needs-review` | `unsupported_backend`, `no_worktree`, `head_unborn`, `inspection_failed` |
| 2 | The home branch is unresolved | `needs-review` | `home_unresolved`, `home_rule_conflict`, `home_invalid` |
| 3 | Finding the branch returned a classification | as found | as found |
| 4 | A merge, rebase, cherry-pick, revert, or bisect is in progress | `needs-review` | `operation_in_progress` |
| 5 | The home branch is already checked out | `switch-ready`, no action | `already_home` |
| 6 | HEAD is detached | `blocked-detached` | `head_detached` |
| 7 | Another worktree has the home branch checked out | `needs-review` | `checked_out_elsewhere` |
| 8 | Tracked files have staged, unstaged, or unmerged changes | `blocked-dirty` | `tracked_changes` |
| 9 | An untracked or ignored path would be overwritten | `blocked-untracked-conflict` | `untracked_conflict` |
| 10 | A tracking branch must be created | `needs-create-tracking` | `create_from_remote` |
| 11 | Otherwise | `switch-ready` | `local_branch` |

When the result is not executable, other blockers that also apply are listed after the leading reason,
in table order. Only `switch-ready` and `needs-create-tracking` are executable. No option overrides a
blocker, and nothing is stashed, merged, or discarded.

- **Detached:** this always blocks. The rationale names the commit and says whether any branch, tag, or
  remote-tracking ref contains it, because switching away could strand it.
- **Untracked files:** these block only on a collision. Ignored files count, because Git overwrites
  them without asking.

### Linked worktrees

Only a repository's main worktree is returned. A linked worktree is never switched; it is a cleanup
candidate, or it is left alone. `scan` registers a linked worktree outside its repository's directory
as a checkout of its own, so the workflow recognises these entries: the plan lists them under their
repository, and cleanup is planned once per repository. Selecting only a linked worktree plans nothing
and is reported (`linked_worktree`).

### Combining return and cleanup

Each repository has one plan, and its steps run in this order:

1. return to the home branch;
2. remove linked worktrees;
3. delete local branches.

**Classification looks ahead.** Cleanup is classified as the repository will be when that step runs.
The branch being left is judged like any other, and the home branch is kept as the current branch. A
branch held by a worktree that the plan removes counts as free only if the worktree policy hands it
over; otherwise it stays `keep`. The plan marks every item that depends on an earlier step.

**A blocked or failed return stops cleanup in that repository.** Its items are reported as skipped
(`return_blocked`). If a worktree is not removed, its branch is not deleted. A repository that is
already home goes straight to cleanup. Other repositories always continue.

**Settings only narrow what is removed.** The classifiers decide the category:
[ADR-0004](0004-prune-workflow-boundaries.md),
[ADR-0014](0014-local-branch-prune-safety-classification.md), and ADR-0015 for branches, and the ADR
planned in #397 for worktrees. This workflow then keeps only the configured categories that meet the
minimum age. An item that is too recent, or whose age is unknown, is kept and reported. Adding
`probably_safe` lets those branches be proposed, but ADR-0014 still requires confirming each one.

### Preview and execution

For each repository, the plan states:

- the current branch or detached commit, and the home branch with its source;
- the classification, ordered reason codes, and a readable rationale;
- the action: none, switch, or create and switch;
- for a creation, the branch name, source ref, source commit, and upstream;
- each proposed worktree and branch removal, listed separately, with its category, reason codes, and
  any step it depends on.

Rationales that rely on remote refs say they are as of the last fetch.

Execution needs explicit confirmation and does only what the plan lists. It re-checks each step just
before running it, and skips the step (`plan_stale`) if its classification or the commits involved
have changed.

### Surfaces

The CLI and MCP use one planner, so the same request and repository state give the same plan on both.
The CLI can confirm and execute. MCP returns the plan only: it never switches a branch, and it never
executes this workflow's cleanup.

This document uses ADR-0002's spelling for classifications. JSON output uses snake_case
(`blocked_dirty`), as ADR-0014 does for prune categories.

## Consequences

### Positive

- One reviewed plan takes a workspace from finished feature work to a clean state.
- The home branch never comes from the branch that happens to be checked out.
- With no configuration, no existing command changes, and a return removes nothing.

### Negative

- It is strict. A configured home branch that a repository lacks, a detached HEAD, or a dirty worktree
  each needs the operator, and also holds back cleanup there.
- A repository whose work merges into `develop` needs its base branch set too. Otherwise its merged
  branches are not recognised as merged.
- `refs/remotes/<remote>/HEAD` can be out of date after a remote renames its default branch.
- Minimum age uses the last commit, so a new branch with no commits of its own can look old.
- The planner needs signals RepoKeeper does not collect today: operations in progress, file
  collisions, and whether a checkout is a linked worktree.

### Neutral

- The config, registry, and reason codes gain new fields, which become contracts once they ship.

## Alternatives Considered

### 1. Reuse the base branch as the home branch

**Rejected because:** they answer different questions, and the current lookup can return the topic
branch that the workflow is meant to leave.

### 2. Fall through when a configured branch does not exist

**Rejected because:** a typo or an unusual repository would silently return to a branch nobody chose.

### 3. Let the first matching rule win

**Rejected because:** reordering or adding a rule could change where repositories land without any
warning. Reporting the conflict costs one config edit.

### 4. Run cleanup even when the return is blocked

**Rejected because:** a blocked repository usually has unfinished work, and the plan was made for a
state it never reached. The separate branch and worktree cleanup commands stay available.

### 5. Match rules on shared labels too

**Rejected for now because:** repository contents would then influence a local mutation. A separate
key can add it later.

## Links

- Partly supersedes and otherwise refines: [ADR-0002](0002-branch-switch-workflow.md)
- Branch deletion rules: [ADR-0004](0004-prune-workflow-boundaries.md),
  [ADR-0014](0014-local-branch-prune-safety-classification.md),
  [ADR-0015](0015-branch-retention-and-protection-policy.md)
- Config ownership: [ADR-0005](0005-config-vs-repo-metadata-ownership.md)
- Surfaces: [ADR-0001](0001-mcp-server.md), [ADR-0017](0017-retire-the-tui.md)
- Issues: [#427][i427] (workflow), [#283][i283] (target resolution), [#285][i285] (branch prune),
  [#397][i397] (worktrees), [#277][i277] (checkout updates)

[i277]: https://github.com/skaphos/repokeeper/issues/277
[i283]: https://github.com/skaphos/repokeeper/issues/283
[i285]: https://github.com/skaphos/repokeeper/issues/285
[i397]: https://github.com/skaphos/repokeeper/issues/397
[i427]: https://github.com/skaphos/repokeeper/issues/427
