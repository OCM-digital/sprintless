#!/usr/bin/env bash
# Fetches the editor Sprintless Coder is built on, Monaco, and packs what the
# website needs of it into web/monaco.zip, which is built into the server. Run
# it to move to another version of Monaco; the zip is kept in the repository,
# so nobody needs to run it to build Sprintless.
#
# Usage: dev/monaco.sh [version]
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION=${1:-0.58.0}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

curl -fsSL "https://registry.npmjs.org/monaco-editor/-/monaco-editor-$VERSION.tgz" | tar -xz -C "$work"
cd "$work/package"
# The editor as one script loads the rest by itself. It speaks English, so the
# other languages are left out.
rm -rf min/vs/nls
cp LICENSE ThirdPartyNotices.txt min/
echo "$VERSION" > min/VERSION
# The same files in the same order, with no dates, give the same zip every time.
(cd min && find . -type f | LC_ALL=C sort | TZ=UTC zip -q -9 -X -@ "$work/monaco.zip")
cd - >/dev/null
mv "$work/monaco.zip" web/monaco.zip
echo "web/monaco.zip holds Monaco $VERSION ($(du -h web/monaco.zip | cut -f1))"
