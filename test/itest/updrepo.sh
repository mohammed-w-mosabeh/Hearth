#!/usr/bin/env bash
# usage: updrepo.sh DIR [break KIND | mend] -- small signed package sources that produce every
# reason of "Updates explained" (R6). Only for the test container: the
# packages install and serve nothing real. Needs gpg, dpkg-deb, apt-ftparchive.
#
# DIR/debs holds the versions to install first, DIR/www is served over HTTP:
#   main      Origin Itest: the updates
#   security  Label Debian-Security
#   back      NotAutomatic, like backports
#   next      another release, meant for a source that is switched off
# "break" damages the source called back in one way: expired, renamed, tampered,
# unsigned, gone or otherkey. "mend" puts it right again.
set -euo pipefail

out=${1:?"usage: updrepo.sh DIR"}
if [ -n "${2:-}" ]; then
	d=$out/www/back/dists/trixie-backports
	export GNUPGHOME=$out/key
	[ -e "$out/good" ] || cp "$d/InRelease" "$out/good"
	rm -f "$d"/{In,}Release
	plain() { gpg --batch --quiet --decrypt "$out/good" 2>/dev/null; }
	signed() { gpg --batch --quiet --clearsign "$@" --output "$d/InRelease"; }
	case $2 in
	mend) cp "$out/good" "$d/InRelease" ;;
	break) case $3 in
		expired) plain | sed 's/^Date: .*/&\nValid-Until: Tue, 01 Jan 2019 00:00:00 UTC/' | signed ;;
		renamed) plain | sed 's/^Suite: .*/Suite: oldstable-backports/; s/^Codename: .*/Codename: other-backports/' | signed ;;
		tampered) sed 's/^Label: .*/Label: Other/' "$out/good" >"$d/InRelease" ;;
		unsigned) plain >"$d/Release" ;;
		gone) ;;
		otherkey)
			gpg --batch --quiet --passphrase '' --quick-gen-key 'other <other@example.invalid>' ed25519 sign never 2>/dev/null || true
			plain | signed --local-user other@example.invalid
			;;
		*) exit 2 ;;
		esac ;;
	*) exit 2 ;;
	esac
	touch -d "@$(($(date +%s) + RANDOM % 1000))" "$d"/*Release 2>/dev/null || true
	exit
fi
rm -rf "$out"
mkdir -p "$out"/{debs,www,key,build}
export GNUPGHOME=$out/key
chmod 700 "$GNUPGHOME"
gpg --batch --quiet --passphrase '' --quick-gen-key 'itest <itest@example.invalid>' ed25519 sign never 2>/dev/null
gpg --export >"$out/itest.gpg"

# deb DIR NAME VERSION [control line]...
deb() {
	local dir=$1 name=$2 version=$3 b=$out/build/p
	shift 3
	rm -rf "$b"
	mkdir -p "$b/DEBIAN" "$b/usr/share/doc/$name" "$dir"
	{
		printf 'Package: %s\nVersion: %s\nArchitecture: all\nMaintainer: itest <itest@example.invalid>\n' "$name" "$version"
		printf 'Section: misc\nPriority: optional\nInstalled-Size: %s\nHomepage: https://example.invalid/%s\n' "$((${version%%[!0-9]*} * 1000))" "$name"
		[ $# = 0 ] || printf '%s\n' "$@"
		printf 'Description: test package %s\n' "$name"
	} >"$b/DEBIAN/control"
	{
		printf '%s (%s) trixie; urgency=medium\n\n  * Version %s fixes CVE-2099-%s.\n  * <img src=x onerror=alert(1)>\n\n -- itest <itest@example.invalid>  Wed, 01 Jan 2099 00:00:0%s +0000\n\n' "$name" "$version" "$version" "1234${version%%[!0-9]*}" "${version%%[!0-9]*}"
		[ "${version%%[!0-9]*}" = 1 ] || printf '%s (1.0) trixie; urgency=medium\n\n  * First version.\n\n -- itest <itest@example.invalid>  Tue, 01 Jan 2098 00:00:00 +0000\n' "$name"
	} >"$b/changelog"
	if [ "$name" = upd-adds ] && [ "$version" != 1.0 ]; then
		printf 'upd-adds (%s) trixie; urgency=medium\n\n  The settings file moved. <b>Read this</b>.\n\n -- itest <itest@example.invalid>  Wed, 01 Jan 2099 00:00:00 +0000\n' "$version" | gzip -9n >"$b/usr/share/doc/$name/NEWS.Debian.gz"
	fi
	if [ "$name" = upd-plain ]; then # its update restarts this service
		mkdir -p "$b/usr/lib/systemd/system"
		printf '[Service]\nExecStart=/bin/sleep infinity\n' >"$b/usr/lib/systemd/system/upd-plain.service"
	fi
	gzip -9n <"$b/changelog" >"$b/usr/share/doc/$name/changelog.Debian.gz"
	local c=$out/www/changelogs/main/${name:0:1}/$name
	mkdir -p "$c"
	mv "$b/changelog" "$c/${name}_$version"
	dpkg-deb --root-owner-group --build "$b" "$dir/${name}_${version}_all.deb" >/dev/null
}

# index REPO SUITE LABEL [Release field]... -- the package list and its signature
index() {
	local repo=$1 suite=$2 label=$3 d=$out/www/$1/dists/$2
	shift 3
	mkdir -p "$d/main/binary-amd64" "$d/main/binary-all"
	(cd "$out/www/$repo" && apt-ftparchive packages pool) >"$out/build/Packages"
	# A phased update carries its share in the list.
	awk '/^Package: /{p=$2} {print} /^Version: /&&p=="upd-phased"{print "Phased-Update-Percentage: 1"}' "$out/build/Packages" >"$d/main/binary-amd64/Packages"
	: >"$d/main/binary-all/Packages"
	sign "$repo" "$suite" "$label" "$@"
}

sign() {
	local repo=$1 suite=$2 label=$3 d=$out/www/$1/dists/$2 o=()
	shift 3
	for f in "$@"; do o+=(-o "APT::FTPArchive::Release::$f"); done
	rm -f "$d"/{Release,InRelease}
	(cd "$d" && apt-ftparchive -o APT::FTPArchive::Release::Origin=${ORIGIN:-Itest} -o "APT::FTPArchive::Release::Label=$label" \
		-o "APT::FTPArchive::Release::Suite=$suite" -o "APT::FTPArchive::Release::Codename=$suite" \
		-o APT::FTPArchive::Release::Architectures=amd64 -o APT::FTPArchive::Release::Components=main "${o[@]}" release .) >"$out/build/Release"
	{ cat "$out/build/Release"; [ -z "${CHANGELOGS:-}" ] || echo "Changelogs: $CHANGELOGS"; } >"$d/Release"
	gpg --batch --quiet --clearsign --output "$d/InRelease" "$d/Release"
	rm "$d/Release"
}

old=$out/debs
for p in plain sec held pinned removes phased back next hand gone; do deb "$old" "upd-$p" 1.0; done
deb "$old" upd-adds 1.0
deb "$old" upd-rival 1.0
deb "$old" upd-mid 1.0
deb "$old" upd-blocked 1.0 'Depends: upd-mid (>= 1.0)'

pool=$out/www/main/pool
mkdir -p "$out/www/main"
cp -a "$old" "$pool"
rm "$pool"/upd-{hand,gone}_1.0_all.deb
for p in plain held pinned phased; do deb "$pool" "upd-$p" 2.0; done
deb "$pool" upd-newlib 1.0
deb "$pool" upd-adds 2.0 'Depends: upd-newlib'
deb "$pool" upd-removes 2.0 'Conflicts: upd-rival'
deb "$pool" upd-mid 2.0 'Depends: upd-absent (>= 3)'
deb "$pool" upd-blocked 2.0 'Depends: upd-mid (>= 2.0)'
deb "$out/www/security/pool" upd-sec 1.1
deb "$out/www/back/pool" upd-back 2.0
deb "$out/www/next/pool" upd-next 2.0
export CHANGELOGS=http://127.0.0.1:8199/changelogs/@CHANGEPATH@
index main trixie Itest
index security trixie-security Debian-Security
CHANGELOGS="" index back trixie-backports Itest NotAutomatic=yes ButAutomaticUpgrades=yes
CHANGELOGS="" index next forky Itest
# Two releases of "Debian" at once, for sources that do not belong together.
deb "$out/www/debt/pool" upd-trixie 1.0
deb "$out/www/debf/pool" upd-forky 1.0
cp "$out"/www/deb[tf]/pool/*.deb "$old/"
ORIGIN=Debian CHANGELOGS="" index debt trixie Debian
ORIGIN=Debian CHANGELOGS="" index debf forky Debian
rm -rf "$out/build"
