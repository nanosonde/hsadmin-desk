#!/bin/sh
# Builds release binaries for all platforms in Docker and writes them, with
# SHA256SUMS and THIRD_PARTY_LICENSES.txt, to dist/.
#
# Usage: scripts/build.sh [version]   (default: git describe, else "dev")
set -eu

REPO_ROOT=$(cd "$(dirname "$0")/.." && pwd)
VERSION="${1:-$(git -C "$REPO_ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)}"
case "$VERSION" in
	*[!A-Za-z0-9._+-]*) echo "build: invalid version $VERSION" >&2; exit 1 ;;
esac

rm -rf "$REPO_ROOT/dist"
docker buildx build \
	--target dist \
	--build-arg "VERSION=$VERSION" \
	--output "type=local,dest=$REPO_ROOT/dist" \
	"$REPO_ROOT"
echo "build: wrote $REPO_ROOT/dist"
