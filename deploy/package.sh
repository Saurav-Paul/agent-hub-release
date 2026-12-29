#!/bin/bash
# Build what is handed to other people, without the source, into dist/:
#   dist/core/       one agent-hub program per kind of machine, SHA256SUMS, installation-guide.md
#   dist/interface/  the macOS app for this Mac's processor, SHA256SUMS, installation-guide.md
#
#   deploy/package.sh core | interface | all      (default: core)
#
# Give someone a whole folder. Its installation-guide.md tells their agent
# (or them) what to do with it. The guides are kept in deploy/package/.
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
WHAT="${1:-core}"
cd "$REPO"

# dist/ only ever holds packages. Someone may have installed into one by
# mistake; rebuilding would delete their data, so refuse.
for d in dist/core dist/interface; do
	for x in data bin config-backup agent-hub.log; do
		if [ -e "$d/$x" ]; then
			echo "$d/$x exists: something was installed into the package folder. Move it out before packaging." >&2
			exit 1
		fi
	done
done

if ! git diff --quiet HEAD -- . ':!dist'; then
	echo "note: uncommitted changes; the version will end in +" >&2
fi

core() {
	local out="$REPO/dist/core"
	rm -rf "$out"
	mkdir -p "$out"
	for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64; do
		os="${target%/*}" arch="${target#*/}"
		# -trimpath keeps this Mac's paths out; -s -w drops debug symbols.
		CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" \
			-o "$out/agent-hub-$os-$arch" ./cmd/agent-hub
	done
	(cd "$out" && shasum -a 256 agent-hub-* >SHA256SUMS)
	cp deploy/package/core/installation-guide.md "$out/"
	local version
	version="$("$out/agent-hub-$(go env GOOS)-$(go env GOARCH)" version)"
	echo "dist/core: $version, $(ls "$out" | wc -l | tr -d ' ') files"
}

interface() {
	[ "$(uname)" = Darwin ] || { echo "the app can only be built on a Mac" >&2; exit 1; }
	local out="$REPO/dist/interface" arch
	arch="$(uname -m)"
	[ "$arch" = x86_64 ] && arch=amd64
	(cd desktop && npm run build --silent)
	rm -rf "$out"
	mkdir -p "$out"
	# ditto keeps the app bundle's signature and permissions intact.
	ditto -c -k --keepParent desktop/src-tauri/target/release/bundle/macos/agent-hub.app "$out/agent-hub-macos-$arch.zip"
	(cd "$out" && shasum -a 256 agent-hub-* >SHA256SUMS)
	cp deploy/package/interface/installation-guide.md "$out/"
	echo "dist/interface: agent-hub-macos-$arch.zip"
}

case "$WHAT" in
core) core ;;
interface) interface ;;
all)
	# Not "core && interface": a function on the left of && runs without
	# errexit, so a failed build would carry on.
	core
	interface
	;;
*) echo "usage: $0 core | interface | all" >&2; exit 1 ;;
esac
