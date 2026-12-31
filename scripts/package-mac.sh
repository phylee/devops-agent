#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/version.sh
(cd frontend && bun run build)
app="build/DevOps Agent.app"
mkdir -p "$app/Contents/MacOS" build/slices
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>DevOps Agent</string>
<key>CFBundleExecutable</key><string>DevOps Agent</string>
<key>CFBundleIdentifier</key><string>local.devopsagent.desktop</string>
<key>CFBundleShortVersionString</key><string>$VERSION</string>
<key>CFBundleVersion</key><string>$BUILD_NUMBER</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
for arch in arm64 amd64; do
  cpu="$arch"
  if [[ "$cpu" == amd64 ]]; then cpu=x86_64; fi
  CGO_ENABLED=1 GOARCH="$arch" CGO_CFLAGS="-arch $cpu" CGO_LDFLAGS="-arch $cpu -framework UniformTypeIdentifiers" go build -ldflags "$version_ldflags" -trimpath -tags desktop,production -o "build/slices/$arch" .
done
lipo -create build/slices/{arm64,amd64} -output "$app/Contents/MacOS/DevOps Agent"
codesign --force --options runtime --sign "${MAC_SIGN_IDENTITY:--}" "$app"
codesign --verify --strict "$app"
if [[ "${1:-}" == "--app-only" ]]; then exit 0; fi
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
ditto "$app" "$stage/DevOps Agent.app"
ln -s /Applications "$stage/Applications"
hdiutil create -ov -volname "DevOps Agent" -srcfolder "$stage" -format UDZO "build/DevOps-Agent.dmg"
if [[ -n "${MAC_NOTARY_PROFILE:-}" ]]; then
  xcrun notarytool submit "build/DevOps-Agent.dmg" --keychain-profile "$MAC_NOTARY_PROFILE" --wait
  xcrun stapler staple "build/DevOps-Agent.dmg"
fi
