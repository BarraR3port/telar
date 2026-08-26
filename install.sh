#!/bin/sh
# Rebuilds telar from this checkout and puts it on the PATH.
set -e

cd "$(dirname "$0")"
bin=${TELAR_BIN:-$HOME/.local/bin/telar}

go test ./... >/dev/null || {
	echo "the engine tests failed:"
	go test ./...
	exit 1
}

# The app's own suite, which is not go test: it holds the rule that keeps the window up, and the
# only machine that can run it is one with Xcode. `TELAR_SKIP_APP_TESTS=1` is the way past it while
# iterating on the engine, where it has nothing to say.
if [ -z "$TELAR_SKIP_APP_TESTS" ] && command -v xcodebuild >/dev/null 2>&1; then
	xcodebuild -project app/telar.xcodeproj -scheme telar -configuration Debug test \
		>/dev/null 2>&1 || {
		echo "the app's tests failed · xcodebuild -project app/telar.xcodeproj -scheme telar test"
		exit 1
	}
fi

go build -o "$bin" ./cmd/telar
echo "$("$bin" version) → $bin"

# A running daemon holds the binary it was started with: `telar status` is answered by the process
# and not by the file, so one left alone goes on reporting the version it launched with — and the
# board still shows it, which is the whole reason the version is printed there.
for pidfile in "$HOME"/.telar/*/daemon.pid; do
	[ -f "$pidfile" ] || continue
	kill -0 "$(cat "$pidfile")" 2>/dev/null || continue
	echo "still on the old build: $(basename "$(dirname "$pidfile")") · \`telar restart\` in that repository"
done
