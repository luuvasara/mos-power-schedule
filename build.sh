#!/bin/sh
# Builds the plugin's .deb files in containers; the same commit gives the same bytes.
#   ./build.sh
# BUILD_HOST=user@host builds there over SSH; BUILD_WRAP goes before docker.
# Writes dist/power-schedule-VERSION-1+mos-plugin_ARCH.deb and its .md5, for amd64 and arm64.
set -eu
cd "$(dirname "$0")"
node=node:22-bookworm-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e
golang=golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e
limits="--memory=1500m --memory-swap=1500m"
# MOS reinstalls a plugin at boot only from a folder named by three numbers, and that
# name is the release tag: tag the release exactly as the version here.
version=$(sed -n "s/^ *version: '\([0-9]*\.[0-9]*\.[0-9]*\)',$/\1/p" page/plugin.config.js)
[ -n "$version" ] || { echo "page/plugin.config.js needs a version N.N.N" >&2; exit 1; }
epoch=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}
mkdir -p dist
tmp=$(mktemp -d dist/build.XXXXXX)
trap 'rm -rf "$tmp"' EXIT

on() { # a command, here or on the build host
	if [ -n "${BUILD_HOST:-}" ]; then ssh "$BUILD_HOST" "${BUILD_WRAP:-} $1"; else sh -c "${BUILD_WRAP:-} $1"; fi
}

# Each archive is made first: in a pipe a failed tar would go unnoticed.
tar -cf "$tmp/page-src.tar" plugins/power-schedule.json page/package.json page/package-lock.json page/plugin.config.js page/vite.config.js page/index.html page/src --transform='s,^images/power-schedule\.png$,page/public/icon.png,' images/power-schedule.png
on "docker run --rm -i $limits $node sh -euc 'mkdir /w; cd /w; tar x; cd page; npm ci --no-audit --no-fund >&2; npm run build >&2; tar c dist'" <"$tmp/page-src.tar" >"$tmp/page.tar"

for arch in amd64 arm64; do
	deb=power-schedule-$version-1+mos-plugin_$arch.deb
	tar -cf "$tmp/src.tar" LICENSE go.mod main.go internal cron -C "$tmp" page.tar
	on "docker run --rm -i $limits -e V=$version -e E=$epoch -e D=$deb -e A=$arch $golang sh -euc 'mkdir /w; cd /w; tar x
			mkdir -p root/DEBIAN root/usr/bin/plugins root/usr/share/doc/mos-power-schedule root/var/www/mos-plugins root/etc/cron.d
			CGO_ENABLED=0 GOARCH=\$A go build -p 2 -trimpath -buildvcs=false -ldflags=\"-s -w -buildid=\" -o root/usr/bin/plugins/mos-power-schedule . >&2
			tar -xf page.tar; cp -R dist/power-schedule root/var/www/mos-plugins/
			cp cron root/etc/cron.d/mos-power-schedule
			cp LICENSE root/usr/share/doc/mos-power-schedule/copyright
			printf \"%s\\n\" \"Package: mos-power-schedule\" \"Version: \$V-1+mos-plugin\" \"Architecture: \$A\" \"Maintainer: luuvasara <dev@localhost>\" \"Description: Power schedule for a MOS server\" >root/DEBIAN/control
			find root -type d -exec chmod 755 {} +
			find root -type f -exec chmod 644 {} +
			chmod 755 root/usr/bin/plugins/mos-power-schedule
			find root -exec touch -h -d @\$E {} +
			SOURCE_DATE_EPOCH=\$E DPKG_DEB_THREADS_MAX=1 dpkg-deb --root-owner-group -Zxz --build root \$D >&2
			cat \$D'" <"$tmp/src.tar" >"dist/$deb"
	(cd dist && md5sum "$deb" | awk '{print $1}' >"$deb.md5" && sha256sum "$deb")
done
