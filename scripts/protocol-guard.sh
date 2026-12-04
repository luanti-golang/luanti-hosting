#!/usr/bin/env bash
# Fails if MinProtocolVersion or MinRelayProtocolVersion went up between two
# commits. master deploys the manager straight to production, and a raised
# minimum makes it answer 426 to every agent or relay that has not updated yet
# (docs/architecture.md, "Protocols"). Raise a minimum only once no agent or
# relay speaks the old version any more, and say so in the commit message with
# [protocol-break]: CI passes ALLOW=1 for that.
#
#   scripts/protocol-guard.sh <old-rev> [new-rev]   new-rev defaults to HEAD
set -euo pipefail
cd "$(dirname "$0")/.."

old=${1:?usage: $0 <old-rev> [new-rev]}
new=${2:-HEAD}

# value of a "Name = N" constant in a file at a revision, empty if missing
constant() {
	git show "$1:$2" 2>/dev/null | sed -nE "s/^[[:space:]]*$3[[:space:]]*=[[:space:]]*([0-9]+).*/\1/p" | head -n1
}

failed=0
check() {
	local file=$1 name=$2 before after
	before=$(constant "$old" "$file" "$name")
	after=$(constant "$new" "$file" "$name")
	if [ -z "$after" ]; then
		echo "$name not found in $file at $new" >&2
		failed=1
	elif [ -n "$before" ] && [ "$after" -gt "$before" ]; then
		echo "$name raised from $before to $after: agents or relays still on $before would be locked out" >&2
		failed=1
	else
		echo "$name: ${before:-?} -> $after"
	fi
}

check agentapi/agentapi.go MinProtocolVersion
check agentapi/relayapi.go MinRelayProtocolVersion

if [ "$failed" = 1 ]; then
	if [ "${ALLOW:-}" = 1 ]; then
		echo "allowed ([protocol-break])" >&2
		exit 0
	fi
	exit 1
fi
