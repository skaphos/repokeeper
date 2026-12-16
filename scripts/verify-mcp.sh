#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# verify-mcp.sh
#
# Sets up a disposable workspace for end-to-end verification of the RepoKeeper
# MCP server from Claude Code (or another MCP client).
#
# The reusable checklist lives in docs/mcp-setup.md ("Manual verification
# checklist"); recorded runs live in docs/mcp-verification-results.md.
#
# Usage:
#   ./scripts/verify-mcp.sh [--cleanup]
#
#   --cleanup   Delete the temporary workspace when the script exits.
#               By default the workspace is PRESERVED, because the generated
#               .mcp.json, test repos, and log path must outlive this script
#               for the client to start the MCP server against them.
#               (--keep is accepted as a no-op alias for the default.)
#
# Environment:
#   REPOKEEPER_BIN   Binary to verify. By default the script builds one from
#                    this checkout, so a stale repokeeper on PATH is never
#                    tested by accident.
#   TMPDIR           Parent directory for the workspace (default: /tmp).

set -euo pipefail

CLEANUP=false
case "${1:-}" in
    --cleanup) CLEANUP=true ;;
    --keep|"") ;;
    *) echo "usage: $0 [--cleanup]" >&2; exit 2 ;;
esac

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

TMP_DIR="$(mktemp -d -t repokeeper-mcp-verify-XXXXXX)"

if [[ "$CLEANUP" == "true" ]]; then
    trap 'rm -rf "$TMP_DIR"' EXIT
fi

echo "==> Creating isolated verification workspace at: $TMP_DIR"

if [[ -n "${REPOKEEPER_BIN:-}" ]]; then
    BIN="$(command -v "$REPOKEEPER_BIN")" || {
        echo "REPOKEEPER_BIN is not executable: $REPOKEEPER_BIN" >&2
        exit 1
    }
    # The client may start the server from another directory.
    [[ "$BIN" == /* ]] || BIN="$(cd "$(dirname "$BIN")" && pwd)/$(basename "$BIN")"
else
    BIN="$TMP_DIR/bin/repokeeper"
    echo "==> Building repokeeper from $REPO_ROOT"
    (cd "$REPO_ROOT" && go build -o "$BIN" .)
fi

REPOS="$TMP_DIR/repos"
REMOTES="$TMP_DIR/remotes"
CONFIG="$TMP_DIR/.repokeeper.yaml"
MCP_JSON="$TMP_DIR/.mcp.json"
LOG_FILE="$TMP_DIR/mcp.log"
mkdir -p "$REPOS" "$REMOTES"

# The scan root is the directory holding the config, so the bare remotes must
# be excluded or they would be registered alongside the checkouts.
cat > "$CONFIG" << EOF
apiVersion: skaphos.io/repokeeper/v1beta1
kind: RepoKeeperConfig
exclude:
  - "**/remotes/**"
defaults:
  main_branch: main
EOF

# Commit with an explicit identity and no signing so the fixtures do not depend
# on (or prompt through) the operator's global Git config.
fixture_commit() {
    local repo_path="$1" message="$2"
    git -C "$repo_path" add .
    git -C "$repo_path" \
        -c user.name="RepoKeeper Verify" \
        -c user.email="verify@repokeeper.local" \
        -c commit.gpgsign=false \
        commit -q -m "$message"
}

# alpha, beta, and gamma are checked out; delta exists only as a remote so
# add_repository has something to clone without network access.
for name in alpha beta gamma delta; do
    remote="$REMOTES/$name.git"
    seed="$TMP_DIR/seed/$name"
    git init -q --bare --initial-branch=main "$remote"
    git init -q --initial-branch=main "$seed"
    echo "# $name" > "$seed/README.md"
    if [[ "$name" == "alpha" ]]; then
        # Only alpha has repo metadata, so get_authoritative_paths and
        # get_related_repositories have one populated and one empty case.
        # A file:// repo_id is the remote path without the leading slash/.git.
        cat > "$seed/.repokeeper-repo.yaml" << EOF
name: Alpha
labels:
  kind: service
entrypoints:
  readme: README.md
paths:
  authoritative:
    - README.md
  low_value:
    - generated/
related_repos:
  - repo_id: "${REMOTES#/}/beta"
    relationship: depends-on
EOF
    fi
    fixture_commit "$seed" "Initial commit for $name"
    git -C "$seed" push -q "file://$remote" main
    if [[ "$name" != "delta" ]]; then
        git clone -q "file://$remote" "$REPOS/$name"
    fi
done

# Advance beta's remote after the clone: it only shows as "behind" once a sync
# has really fetched, which makes execute_sync observable.
echo "upstream change" >> "$TMP_DIR/seed/beta/README.md"
fixture_commit "$TMP_DIR/seed/beta" "Upstream change for beta"
git -C "$TMP_DIR/seed/beta" push -q "file://$REMOTES/beta.git" main
rm -rf "$TMP_DIR/seed"

echo "dirty change" >> "$REPOS/gamma/README.md"

# The MCP server refuses to start without a registry.
"$BIN" scan --config "$CONFIG"

cat > "$MCP_JSON" << EOF
{
  "mcpServers": {
    "repokeeper-verify": {
      "command": "$BIN",
      "args": ["mcp", "--config", "$CONFIG", "--log-file", "$LOG_FILE"]
    }
  }
}
EOF

cat << EOF

==> Verification environment
    Binary:         $BIN
$("$BIN" version | sed 's/^/                    /')
    Config file:    $CONFIG
    MCP config:     $MCP_JSON
    Server log:     $LOG_FILE (written once a client connects)

    repos/alpha     clean, has .repokeeper-repo.yaml (related to beta)
    repos/beta      remote is one commit ahead; shows as behind after a fetch
    repos/gamma     dirty worktree
    remotes/delta   not checked out; clone it with add_repository using
                    url  file://$REMOTES/delta.git
                    path $REPOS/delta

==> Next steps

1. Start Claude Code with only this server loaded:

     cd "$TMP_DIR" && claude --strict-mcp-config --mcp-config "$MCP_JSON"

2. Work through "Manual verification checklist" in docs/mcp-setup.md.

3. Record the results in docs/mcp-verification-results.md and post a summary
   on the GitHub issue or pull request that prompted the run.

EOF

if [[ "$CLEANUP" == "true" ]]; then
    echo "==> --cleanup was used: the workspace is removed as this script exits,"
    echo "    so the MCP config above will not work afterwards."
else
    echo "==> Workspace preserved. Delete it when finished:"
    echo "    rm -rf \"$TMP_DIR\""
fi
