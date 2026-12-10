#!/usr/bin/env bash
# Runs the Sprintless server for `make up` and keeps it up to date while you
# work on it. The website is read from web/ as it is, and the open page
# reloads itself when it changes. When Go code or what is built into the
# binary changes, the server is built again and restarted; when the build
# fails, the server that runs stays and the error is shown.
#
# Without inotifywait (inotify-tools) the server runs once, without watching.
#
# Usage: dev/watch.sh <go command> <server arguments...>
set -uo pipefail
cd "$(dirname "$0")/.."

GO=${1:?the go command}
shift
BIN=dev/.bin/sprintless
export SPRINTLESS_WEB_DIR=web

build() { $GO build -o "$BIN.new" ./cmd/sprintless && mv "$BIN.new" "$BIN"; }

mkdir -p dev/.bin
build || exit 1

if ! command -v inotifywait >/dev/null; then
	echo "inotifywait is not installed, so the server is not restarted when Go code changes. Install inotify-tools to have it."
	exec "$BIN" server "$@"
fi

server=
watcher=
stop() {
	[ -n "$watcher" ] && kill "$watcher" 2>/dev/null
	[ -n "$server" ] && kill "$server" 2>/dev/null && wait "$server" 2>/dev/null
	exit 0
}
trap stop INT TERM

start() {
	"$BIN" server "$@" &
	server=$!
}
start "$@"

while true; do
	# Everything the binary is built from, except the website, which is read
	# from disk, and tests, which the server does not run.
	inotifywait -qq -r -e close_write,create,delete,move \
		--exclude '(_test\.go|\.swp|~|/\.#.*|/web/.*)$' \
		go.mod go.sum cmd internal templates &
	watcher=$!
	wait -n "$server" "$watcher"
	if ! kill -0 "$server" 2>/dev/null; then
		# The server stopped by itself, or `make down` stopped it.
		kill "$watcher" 2>/dev/null
		exit 0
	fi
	watcher=
	# An editor often writes a file in several steps; let it finish.
	sleep 0.3
	echo "Code changed; building the server again"
	if build; then
		kill "$server" 2>/dev/null
		wait "$server" 2>/dev/null
		start "$@"
	else
		echo "The build failed, so the server that runs stays. Fix the error and save again."
	fi
done
