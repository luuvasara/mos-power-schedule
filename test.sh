#!/bin/sh
# Runs the checks and tests in containers:  ./test.sh
# No test touches the real machine: made-up /sys and /proc, stand-ins for every program and for poweroff.
# BUILD_HOST=user@host runs it there over SSH; BUILD_WRAP goes before docker, ex. "flock -w 3600 /tmp/build.lock".
set -eu
cd "$(dirname "$0")"
golang=golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e
node=node:22-bookworm-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e
limits="--memory=1500m --memory-swap=1500m"
on() { # a command, here or on the build host
	if [ -n "${BUILD_HOST:-}" ]; then ssh "$BUILD_HOST" "${BUILD_WRAP:-} $1"; else sh -c "${BUILD_WRAP:-} $1"; fi
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# Go with jq and shellcheck, built once and then taken from the cache.
image=mos-power-schedule-test
printf 'FROM %s\nRUN apt-get update -qq && apt-get install -qq -y --no-install-recommends jq shellcheck\n' "$golang" >"$tmp/Dockerfile"
on "docker build -q $limits -t $image -" <"$tmp/Dockerfile" >/dev/null

# Each archive is made first: in a pipe a failed tar would go unnoticed.
# no settings.json in the repository: the defaults are in the program, and a file here could replace saved settings
root=
[ ! -f settings.json ] || root=settings.json
tar -cf "$tmp/src.tar" go.mod release_test.go page/plugin.config.js page/vite.config.js $root main.go main_test.go cron internal functions maintainer.json plugins build.sh test.sh
on "docker run --rm -i $limits $image sh -euc 'mkdir /w; cd /w; tar x
		gofmt -d . >&2
		test -z \"\$(gofmt -l .)\"
		go vet ./...
		GOARCH=arm64 go vet ./...
		shellcheck -S warning functions build.sh test.sh
		for f in maintainer.json plugins/*.json; do jq -e . \$f >/dev/null; done
		go test -race -p 2 -parallel 8 -count=1 -v ./...'" <"$tmp/src.tar"

# The page's own logic.
tar -cf "$tmp/page.tar" page/package.json page/src page/test
on "docker run --rm -i $limits $node sh -euc 'mkdir /w; cd /w; tar x; node --test page/test/*.test.js'" <"$tmp/page.tar"
