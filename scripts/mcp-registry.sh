#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# mcp-registry.sh
#
# Everything RepoKeeper does with the MCP registry, shared by the release
# workflow and the publish-only MCP Registry workflow so the two cannot drift.
#
#   mcp-registry.sh install <bin-dir>          install the pinned mcp-publisher
#   mcp-registry.sh stamp   <server.json> <version>
#   mcp-registry.sh publish <server.json>      needs MCP_REGISTRY_KEY (hex)
#   mcp-registry.sh is-published <server.json> <version>   one check, exit 0/1
#   mcp-registry.sh verify  <server.json> <version>         retries, then fails
#
# The server name, and the DNS domain that proves ownership of its namespace,
# are read from server.json: io.skaphos/repokeeper is authenticated through
# skaphos.io.

set -euo pipefail

# Pinned deliberately: @latest would make publishing non-reproducible and
# could break it when upstream changes. Bump on purpose.
#
# The package is cmd/publisher, not cmd/mcp-publisher. The binary names itself
# mcp-publisher and upstream ships it under that name, but the import path never
# carried the prefix: every release through v2.0.2 failed to install it.
MCP_PUBLISHER_MODULE="github.com/modelcontextprotocol/registry/cmd/publisher@v1.8.21"
MCP_REGISTRY_API="https://registry.modelcontextprotocol.io/v0/servers"

die() {
	echo "::error title=MCP registry::$*" >&2
	exit 1
}

server_name() {
	jq --exit-status --raw-output '.name' "$1" || die "$1 has no name"
}

# io.skaphos/repokeeper -> skaphos.io: the namespace is the reversed domain.
namespace_domain() {
	local namespace="${1%%/*}"
	awk -F. '{ for (i = NF; i > 0; i--) printf "%s%s", $i, (i > 1 ? "." : "") }' <<<"$namespace"
}

cmd_install() {
	local bin_dir="${1:?usage: install <bin-dir>}"
	mkdir -p "$bin_dir"
	GOBIN="$bin_dir" go install "$MCP_PUBLISHER_MODULE"
	mv "$bin_dir/publisher" "$bin_dir/mcp-publisher"
}

cmd_stamp() {
	local file="${1:?usage: stamp <server.json> <version>}"
	local version="${2:?usage: stamp <server.json> <version>}"
	local tmp
	tmp="$(mktemp)"
	# Fail loudly on a server.json with no packages rather than stamping around
	# it. `.packages[].version = $v` is unsafe two ways: a missing key makes jq
	# abort mid-write, and an empty array succeeds while silently leaving every
	# package version unstamped, publishing an entry whose package points at a
	# tag that was never built.
	#
	# The registry rejects a "version" field on OCI packages: the version must
	# be the image tag in "identifier" (ghcr.io/skaphos/repokeeper:2.1.1). Any
	# tag or digest already on the identifier is replaced, without touching a
	# registry host's port (only a ":" after the last "/" is a tag). Other
	# package types keep a "version" field.
	jq --exit-status --arg v "$version" '
		def untagged: split("@")[0] | sub(":[^/]*$"; "");
		if ((.packages // []) | length) == 0 then
			error("server.json declares no packages; refusing to stamp an entry MCP clients cannot run")
		else
			.version = $v
			| .packages |= map(
				if .registryType == "oci" then
					.identifier = (.identifier | untagged) + ":" + $v | del(.version)
				else
					.version = $v
				end)
		end
	' "$file" >"$tmp"
	[ -s "$tmp" ] || die "stamping produced an empty server.json"
	mv "$tmp" "$file"
	echo "$file stamped to $version"
}

cmd_publish() {
	local file="${1:?usage: publish <server.json>}"
	[ -n "${MCP_REGISTRY_KEY:-}" ] || die "MCP_REGISTRY_KEY is not set; nothing was published."
	# The key is the hex Ed25519 seed whose public half is in the domain's
	# v=MCPv1 TXT record. Pass it through the environment, not argv, so it
	# never appears in a process listing.
	local domain
	domain="$(namespace_domain "$(server_name "$file")")"
	MCP_PRIVATE_KEY="$MCP_REGISTRY_KEY" mcp-publisher login dns --domain "$domain"
	mcp-publisher publish "$file"
}

# registry_serves reports whether the registry serves exactly this name and
# version. It asks for that version directly
# (GET /v0/servers/{name}/versions/{version}, 404 when absent) rather than
# searching: search is paginated (30 per page), so a version on a later page
# would look unpublished. The name's "/" must be sent as %2F. The response
# wraps the entry as {"server": {...}, "_meta": {...}}.
registry_serves() {
	local name="$1" version="$2" url body
	url="$MCP_REGISTRY_API/$(jq --raw-output --null-input --arg s "$name" '$s | @uri')/versions/$(jq --raw-output --null-input --arg s "$version" '$s | @uri')"
	body="$(curl --silent --fail "$url" || true)"
	jq --exit-status --arg n "$name" --arg v "$version" \
		'.server.name == $n and .server.version == $v' <<<"$body" >/dev/null 2>&1
}

# is-published checks once, for skipping a publish that already happened.
cmd_is_published() {
	local file="${1:?usage: is-published <server.json> <version>}"
	local version="${2:?usage: is-published <server.json> <version>}"
	registry_serves "$(server_name "$file")" "$version"
}

cmd_verify() {
	local file="${1:?usage: verify <server.json> <version>}"
	local version="${2:?usage: verify <server.json> <version>}"
	local name attempt
	name="$(server_name "$file")"
	for attempt in 1 2 3 4; do
		if registry_serves "$name" "$version"; then
			echo "Registry serves $name $version."
			return 0
		fi
		echo "Attempt $attempt: registry does not yet serve $name $version; retrying."
		sleep $((attempt * 15))
	done
	die "$name is not serving $version."
}

main() {
	local command="${1:-}"
	shift || true
	case "$command" in
	install) cmd_install "$@" ;;
	stamp) cmd_stamp "$@" ;;
	publish) cmd_publish "$@" ;;
	is-published) cmd_is_published "$@" ;;
	verify) cmd_verify "$@" ;;
	*)
		echo "usage: $0 {install|stamp|publish|is-published|verify} ..." >&2
		exit 2
		;;
	esac
}

main "$@"
