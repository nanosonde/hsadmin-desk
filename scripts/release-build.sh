#!/bin/sh
# Cross-compiles hsadmin-desk for every release target and collects the
# third-party licenses. Runs inside the Go build container (see Dockerfile).
#
# Usage: scripts/release-build.sh <version> <output dir>
set -eu

VERSION="$1"
OUT="$2"
TARGETS="windows/amd64 windows/arm64 darwin/amd64 darwin/arm64 linux/amd64 linux/arm64"
export CGO_ENABLED=0

mkdir -p "$OUT"
mods=$(mktemp)
for t in $TARGETS; do
	os=${t%/*}
	arch=${t#*/}
	ext=""
	[ "$os" = windows ] && ext=".exe"
	name="hsadmin-desk_${VERSION}_${os}_${arch}${ext}"
	GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false \
		-ldflags "-s -w -buildid= -X main.version=$VERSION" \
		-o "$OUT/$name" ./cmd/hsadmin-desk
	echo "built $name"
	# Every module linked into this target, with its directory.
	GOOS=$os GOARCH=$arch go list -deps \
		-f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' \
		./cmd/hsadmin-desk >> "$mods"
done

lic="$OUT/THIRD_PARTY_LICENSES.txt"
{
	echo "hsadmin-desk $VERSION includes the following third-party software."
	echo
	echo "================================================================"
	echo "The Go programming language (standard library and runtime) $(go env GOVERSION)"
	echo "================================================================"
	cat "$(go env GOROOT)/LICENSE"
	sort -u "$mods" | while read -r path ver dir; do
		echo
		echo "================================================================"
		echo "$path $ver"
		echo "================================================================"
		found=""
		for f in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING* "$dir"/NOTICE*; do
			[ -f "$f" ] || continue
			cat "$f"
			found=1
		done
		if [ -z "$found" ]; then
			echo "release-build: no license file in $path $ver" >&2
			exit 1
		fi
	done
	for f in web/static/vendor/*.LICENSE.txt; do
		echo
		echo "================================================================"
		echo "$(basename "$f" .LICENSE.txt) (web/static/vendor, see VERSIONS)"
		echo "================================================================"
		cat "$f"
	done
} > "$lic"
rm -f "$mods"

cd "$OUT"
sha256sum hsadmin-desk_* THIRD_PARTY_LICENSES.txt > SHA256SUMS
cat SHA256SUMS
