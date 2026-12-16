#!/usr/bin/env bash
# Build a macOS installer for the bbs CLI: a universal (arm64 + amd64)
# binary in a .pkg that installs /usr/local/bin/bbs and /Applications/Bitbucket
# Setup.app (macos/BitbucketSetup.swift: enter the URL and an access token, check it, save it; install
# the Claude Code plugin), opened after a double-click install
# (macos/scripts/postinstall, which also moves the app back into place when
# Installer put it in "Bitbucket Setup.localized" next to an older bundle id), plus the bitbucket-cli skill as a Claude Code plugin
# in /usr/local/share/bitbucket-cli/claude-plugin. The .pkg is wrapped in a .dmg.
# The plugin and the bare skill also come out as bitbucket-cli-VERSION.plugin and
# bitbucket-cli-skill-VERSION.zip, for a manual upload to the Claude app.
# Needs Go and Xcode's swiftc; validates the plugin when claude is on PATH.
#
#   scripts/package-macos.sh [VERSION]
#
# The version comes from the VERSION file at the repository root. An argument
# or $VERSION overrides it, for test builds only (use scripts/release.sh for a
# release). A missing or empty VERSION file without an override is an error.
#
# Signing and notarization are used when available and skipped otherwise:
#   - the binary and the app are signed with the first "Developer ID
#     Application" identity in the keychain (override: APP_IDENTITY), the .dmg
#     too when it is notarized;
#   - the .pkg is signed with a "Developer ID Installer" identity (override:
#     INSTALLER_IDENTITY); without one it is unsigned;
#   - with TEAM_ID set, only that team's identities are used (identities of
#     other teams in the keychain are ignored);
#   - with NOTARY_PROFILE set (a `xcrun notarytool store-credentials` profile)
#     the .pkg and .dmg are notarized and stapled; this needs a signed .pkg.
#
# Build settings, from the environment (all optional; nothing company-specific is
# built in):
#   PKG_ID              installer/bundle id (default io.github.paulochang.bitbucket-cli)
#   PLUGIN_MARKETPLACE  the plugin's marketplace name (default bitbucket-cli-marketplace);
#                       the plugin id is bitbucket-cli@PLUGIN_MARKETPLACE (Info.plist BitbucketPluginID)
#   PLUGIN_OWNER        marketplace owner and plugin author name (default bitbucket-cli)
#   BITBUCKET_SERVER_URL  the Bitbucket server's https URL, offered by Bitbucket Setup when no
#                       login is saved (Info.plist BitbucketDefaultServerURL) and named in the
#                       plugin description and the installer README. Default empty: generic text.
#
# Output goes to dist/.
set -euo pipefail

cd "$(dirname "$0")/.."

VERSION="${1:-${VERSION:-}}"
if [[ -z "$VERSION" ]]; then
	if [[ ! -f VERSION ]]; then
		echo "error: no VERSION file and no version argument" >&2
		exit 2
	fi
	VERSION="$(tr -d '[:space:]' <VERSION)"
	if [[ -z "$VERSION" ]]; then
		echo "error: the VERSION file is empty" >&2
		exit 2
	fi
fi
PKG_ID="${PKG_ID:-io.github.paulochang.bitbucket-cli}"
PLUGIN_MARKETPLACE="${PLUGIN_MARKETPLACE:-bitbucket-cli-marketplace}"
PLUGIN_OWNER="${PLUGIN_OWNER:-bitbucket-cli}"
BITBUCKET_SERVER_URL="${BITBUCKET_SERVER_URL:-}"
PLUGIN_ID="bitbucket-cli@$PLUGIN_MARKETPLACE"
if [[ -n "$BITBUCKET_SERVER_URL" && ! "$BITBUCKET_SERVER_URL" =~ ^https://[^[:space:]\"\<\>\&\\]+$ ]]; then
	echo "error: BITBUCKET_SERVER_URL must be an https URL without spaces or quotes, got '$BITBUCKET_SERVER_URL'" >&2
	exit 2
fi
for v in PKG_ID PLUGIN_MARKETPLACE PLUGIN_OWNER; do
	[[ "${!v}" =~ ^[A-Za-z0-9._\ -]+$ ]] || { echo "error: $v has characters outside A-Z a-z 0-9 . _ - and space" >&2; exit 2; }
done
if [[ -n "$BITBUCKET_SERVER_URL" ]]; then
	SERVER_TEXT="Bitbucket Data Center ($BITBUCKET_SERVER_URL)"
	LOGIN_URL="$BITBUCKET_SERVER_URL"
else
	SERVER_TEXT="your Bitbucket Data Center"
	LOGIN_URL="https://bitbucket.example.com/git"
fi
DIST="dist"
BUILD="$DIST/build"
PKG="$DIST/bbs-$VERSION.pkg"
DMG="$DIST/bbs-$VERSION.dmg"
PLUGIN_ZIP="$DIST/bitbucket-cli-$VERSION.plugin"
SKILL_ZIP="$DIST/bitbucket-cli-skill-$VERSION.zip"

if [[ ! "$VERSION" =~ ^[0-9]+(\.[0-9]+)*$ ]]; then
	echo "error: version must be dotted numbers (e.g. 0.1.0), got '$VERSION'" >&2
	exit 2
fi

# The shipped skill must not link a file that is missing. Every relative
# markdown link without a URI scheme (resolved from the file that holds it) and every
# references/NAME.md path (from the skill root) has to exist. Runs before
# anything is built.
check_skill_links() { # $1 = the skill directory
	local src="$1" bad=0 f t
	while IFS= read -r f; do
		while IFS= read -r t; do
			t="${t%%#*}"
			case "$t" in "" | /*) continue ;; esac
			# A target with a URI scheme (https:, mailto:, attachment:) is not a file.
			[[ "$t" =~ ^[A-Za-z][A-Za-z0-9+.-]*: ]] && continue
			[[ -e "$(dirname "$f")/$t" ]] || { echo "error: $f links $t, which does not exist" >&2; bad=1; }
		done < <(grep -oE '\]\([^)[:space:]]+\)' "$f" | sed -E 's/^\]\(//; s/\)$//' || true)
		while IFS= read -r t; do
			[[ -e "$src/$t" ]] || { echo "error: $f names $t, which does not exist" >&2; bad=1; }
		done < <(grep -oE 'references/[A-Za-z0-9_.-]+\.md' "$f" | sort -u || true)
	done < <(find "$src" -name '*.md')
	return "$bad"
}
check_skill_links skill/bitbucket-cli || exit 1

# stamp_skill_version adds metadata.version to the frontmatter of the SHIPPED
# copy of SKILL.md, so the skill carries the release version. The copy in the
# repository has none (the VERSION file is the one place that names it).
stamp_skill_version() { # $1 = SKILL.md of the copy
	local tmp="$1.tmp"
	awk -v v="$VERSION" '
		NR == 1 && $0 != "---" { bad = "no frontmatter"; exit 1 }
		/^---$/ { n++; if (n == 2) { print "metadata:"; print "  version: \"" v "\"" } }
		/^metadata:/ && n == 1 { bad = "the repository copy already has metadata"; exit 1 }
		{ print }
		END { if (bad != "") { print "error: SKILL.md: " bad > "/dev/stderr"; exit 1 } if (n < 2) { print "error: SKILL.md: frontmatter is not closed" > "/dev/stderr"; exit 1 } }
	' "$1" >"$tmp" && mv "$tmp" "$1"
}

TEAM_ID="${TEAM_ID-}"
identity() { # $1 = policy flag ("-p codesigning" or ""), $2 = name prefix
	# Prints the SHA-1 of the first valid identity whose name starts with $2
	# (and ends in "(TEAM_ID)" when TEAM_ID is set). The hash, not the name,
	# because a renewed certificate keeps the same name and a name that
	# matches two identities is an error for codesign.
	# shellcheck disable=SC2086
	security find-identity -v $1 2>/dev/null |
		awk -v p="\"$2" -v t="(${TEAM_ID:-}" 'index($0, p) && index($0, t) { print $2; exit }'
}
describe() { # $1 = identity (hash or name) -> its name, for log lines
	security find-identity -v | awk -v h="$1" 'index($0, h) { sub(/^[^"]*"/, ""); sub(/"$/, ""); print; exit }'
}
APP_IDENTITY="${APP_IDENTITY-$(identity "-p codesigning" "Developer ID Application")}"
INSTALLER_IDENTITY="${INSTALLER_IDENTITY-$(identity "" "Developer ID Installer")}"
NOTARY_PROFILE="${NOTARY_PROFILE-}"

if [[ -n "$NOTARY_PROFILE" && ( -z "$INSTALLER_IDENTITY" || -z "$APP_IDENTITY" ) ]]; then
	echo "error: NOTARY_PROFILE is set, but notarizing needs both a Developer ID" >&2
	echo "       Application and a Developer ID Installer identity" >&2
	exit 1
fi

notarize() { # $1 = file
	echo "==> notarizing $1"
	xcrun notarytool submit "$1" --keychain-profile "$NOTARY_PROFILE" --wait
	xcrun stapler staple "$1"
}

rm -rf "$BUILD" "$PKG" "$DMG" "$PLUGIN_ZIP" "$SKILL_ZIP"
APP="$BUILD/root/Applications/Bitbucket Setup.app"
mkdir -p "$BUILD/root/usr/local/bin" "$APP/Contents/MacOS" "$APP/Contents/Resources" "$BUILD/dmg"

echo "==> building bbs $VERSION (arm64, amd64)"
for arch in arm64 amd64; do
	CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" \
		go build -trimpath -ldflags "-s -w" -o "$BUILD/bbs-$arch" ./cmd/bbs
done
BIN="$BUILD/root/usr/local/bin/bbs"
lipo -create -output "$BIN" "$BUILD/bbs-arm64" "$BUILD/bbs-amd64"
chmod 755 "$BIN"

echo "==> building Bitbucket Setup.app (arm64, x86_64)"
for arch in arm64 x86_64; do
	xcrun swiftc -parse-as-library -O -target "$arch-apple-macos15" \
		macos/BitbucketSetup.swift -o "$BUILD/setup-$arch"
done
lipo -create -output "$APP/Contents/MacOS/Bitbucket Setup" "$BUILD/setup-arm64" "$BUILD/setup-x86_64"
cp macos/AppIcon.icns "$APP/Contents/Resources/AppIcon.icns" # from macos/AppIcon.svg via scripts/make-icon.sh
cat >"$APP/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
	<key>CFBundleExecutable</key><string>Bitbucket Setup</string>
	<key>CFBundleIconFile</key><string>AppIcon</string>
	<key>CFBundleIdentifier</key><string>$PKG_ID.setup</string>
	<key>CFBundleName</key><string>Bitbucket Setup</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>$VERSION</string>
	<key>CFBundleVersion</key><string>$VERSION</string>
	<key>LSMinimumSystemVersion</key><string>15.0</string>
	<key>BitbucketPluginID</key><string>$PLUGIN_ID</string>
	<key>BitbucketDefaultServerURL</key><string>$BITBUCKET_SERVER_URL</string>
</dict></plist>
EOF

# The bitbucket-cli skill as a Claude Code plugin in a local (directory)
# marketplace. Bitbucket Setup registers it per user with `claude plugin`. Claude
# Code copies the plugin into ~/.claude/plugins/cache at install and update,
# so a newer .pkg takes effect only after `plugin update` (Bitbucket Setup's Update
# button). Both manifests carry $VERSION: `plugin update` compares versions.
echo "==> building the Claude Code plugin"
MKT="$BUILD/root/usr/local/share/bitbucket-cli/claude-plugin"
PLUGIN="$MKT/plugins/bitbucket-cli"
mkdir -p "$MKT/.claude-plugin" "$PLUGIN/.claude-plugin" "$PLUGIN/skills/bitbucket-cli"
cp -R skill/bitbucket-cli/. "$PLUGIN/skills/bitbucket-cli/" # SKILL.md plus references/
find "$PLUGIN/skills/bitbucket-cli" -name .DS_Store -delete
stamp_skill_version "$PLUGIN/skills/bitbucket-cli/SKILL.md"
DESC="Lets Claude use the bbs command: pull requests, code review, files, branches, commits and search on a $SERVER_TEXT."
cat >"$MKT/.claude-plugin/marketplace.json" <<EOF
{
  "name": "$PLUGIN_MARKETPLACE",
  "description": "The bbs CLI's Claude Code plugin, installed by the bbs macOS installer.",
  "owner": { "name": "$PLUGIN_OWNER" },
  "plugins": [
    { "name": "bitbucket-cli", "source": "./plugins/bitbucket-cli", "version": "$VERSION", "description": "$DESC" }
  ]
}
EOF
cat >"$PLUGIN/.claude-plugin/plugin.json" <<EOF
{
  "name": "bitbucket-cli",
  "version": "$VERSION",
  "description": "$DESC",
  "author": { "name": "$PLUGIN_OWNER" }
}
EOF
if command -v claude >/dev/null; then
	claude plugin validate "$MKT" </dev/null >/dev/null || { claude plugin validate "$MKT" </dev/null; exit 1; }
	claude plugin validate "$PLUGIN" </dev/null >/dev/null || { claude plugin validate "$PLUGIN" </dev/null; exit 1; }
else
	echo "    claude not found: plugin manifests not validated"
fi

# The same skill for a manual upload to the Claude app (or claude.ai): the
# plugin as a .plugin zip (manifest at the root), and the bare skill as a zip
# holding bitbucket-cli/SKILL.md. -X leaves out extended attributes and uid/gid.
echo "==> building $PLUGIN_ZIP and $SKILL_ZIP"
(cd "$PLUGIN" && zip -X -q -r "$OLDPWD/$PLUGIN_ZIP" .claude-plugin skills)
(cd "$PLUGIN/skills" && zip -X -q -r "$OLDPWD/$SKILL_ZIP" bitbucket-cli)

# codesign refuses bundles with Finder info or resource forks ("detritus").
xattr -cr "$BUILD/root"
if [[ -n "$APP_IDENTITY" ]]; then
	echo "==> signing binary and app: $(describe "$APP_IDENTITY") [$APP_IDENTITY]"
	codesign --force --options runtime --timestamp -s "$APP_IDENTITY" "$BIN"
	codesign --force --options runtime --timestamp -s "$APP_IDENTITY" "$APP"
else
	echo "==> no Developer ID Application identity: binary and app stay ad-hoc signed"
	codesign --force -s - "$APP"
fi

echo "==> building $PKG"
sign_pkg=()
if [[ -n "$INSTALLER_IDENTITY" ]]; then
	echo "    signing: $(describe "$INSTALLER_IDENTITY") [$INSTALLER_IDENTITY]"
	sign_pkg=(--sign "$INSTALLER_IDENTITY" --timestamp)
else
	echo "    no Developer ID Installer identity: the .pkg is unsigned"
fi
# Extended attributes go into the payload as ._ AppleDouble entries, which
# Installer turns back into attributes (not files). Clear what can be cleared;
# com.apple.provenance can't be removed, so its ._ entries remain.
xattr -cr "$BUILD/root"
# pkgbuild makes an app relocatable by default: Installer would then update a
# copy found elsewhere on disk instead of installing to /Applications.
pkgbuild --analyze --root "$BUILD/root" "$BUILD/components.plist" >/dev/null
plutil -replace 0.BundleIsRelocatable -bool NO "$BUILD/components.plist"
pkgbuild --root "$BUILD/root" --install-location / \
	--component-plist "$BUILD/components.plist" --scripts macos/scripts \
	--identifier "$PKG_ID" --version "$VERSION" \
	${sign_pkg[@]+"${sign_pkg[@]}"} "$PKG"
[[ -n "$NOTARY_PROFILE" ]] && notarize "$PKG"

echo "==> building $DMG"
cp "$PKG" "$BUILD/dmg/Install bbs $VERSION.pkg"
cat >"$BUILD/dmg/README.txt" <<EOF
bbs $VERSION - command-line client for $SERVER_TEXT

Install
  Double-click "Install bbs $VERSION.pkg". It installs /usr/local/bin/bbs
  (one universal binary for Apple Silicon and Intel Macs) and the Bitbucket
  Setup app, which opens when the installation finishes.

  If macOS says the installer "can't be opened" or "Apple could not verify"
  it, click Done, then open System Settings > Privacy & Security, scroll
  down, click "Open Anyway" next to the installer's name, and open it again.

Set up
  1. Create an HTTP access token in Bitbucket: profile picture > Manage
     account > HTTP access tokens > Create token. Read permission is the
     minimum; add repository write to let bbs act on pull requests.
  2. In Bitbucket Setup (in Applications; it opens after installing), paste
     the token and click "Check", then "Save". It saves the token in your
     Keychain and shows who you are, the server version and where the token
     came from.

     In Terminal instead:
       bbs login --url $LOGIN_URL --token-stdin   (paste the token, then Ctrl-D)
       bbs check
  3. bbs help lists all commands.
  4. Using Claude Code? Click "Install" under Claude Code in Bitbucket Setup.
     It adds the bitbucket-cli plugin, which teaches Claude the bbs commands,
     to your Claude Code. Restart Claude Code to load it. After installing a
     newer bbs, click "Update" there.

     In Terminal instead:
       claude plugin marketplace add /usr/local/share/bitbucket-cli/claude-plugin
       claude plugin install $PLUGIN_ID

  If "bbs" is not found, open a new Terminal window. If "bbs" runs a
  different program, another one comes first on your PATH (for example
  ~/go/bin/bbs); see: which -a bbs

Uninstall
  claude plugin uninstall $PLUGIN_ID
  claude plugin marketplace remove $PLUGIN_MARKETPLACE
  sudo rm /usr/local/bin/bbs
  sudo rm -rf /usr/local/share/bitbucket-cli
  sudo rm -rf "/Applications/Bitbucket Setup.app"
  sudo pkgutil --forget $PKG_ID
  security delete-generic-password -s bitbucket-cli
  rm -rf ~/.config/bitbucket-cli
EOF
hdiutil create -quiet -volname "bbs $VERSION" -srcfolder "$BUILD/dmg" \
	-format UDZO -ov "$DMG"
# Gatekeeper assesses a signed disk image when it is opened, and rejects it
# if it isn't notarized; an unsigned one isn't assessed (only the .pkg is).
# So sign the image only when it will be notarized as well.
if [[ -n "$NOTARY_PROFILE" ]]; then
	codesign --force --timestamp -s "$APP_IDENTITY" "$DMG"
	notarize "$DMG"
fi

rm -rf "$BUILD"
echo "==> done"
ls -l "$PKG" "$DMG" "$PLUGIN_ZIP" "$SKILL_ZIP"
