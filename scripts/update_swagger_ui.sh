#!/usr/bin/env bash
# Vendors Swagger UI (swagger-ui-dist) into the binary for /docs. Bump VERSION to update; the npm
# integrity hash is verified so a tampered download fails. Run: ./scripts/update_swagger_ui.sh
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION=5.36.0
DEST=internal/platform/apidocs/swaggerui
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

meta=$(curl -fsSL "https://registry.npmjs.org/swagger-ui-dist/${VERSION}")
tarball=$(printf '%s' "$meta" | python3 -c 'import json,sys; print(json.load(sys.stdin)["dist"]["tarball"])')
integrity=$(printf '%s' "$meta" | python3 -c 'import json,sys; print(json.load(sys.stdin)["dist"]["integrity"])')

curl -fsSL "$tarball" -o "$TMP/pkg.tgz"
actual="sha512-$(openssl dgst -sha512 -binary "$TMP/pkg.tgz" | base64 | tr -d '\n')"
if [ "$actual" != "$integrity" ]; then
  echo "integrity mismatch: want $integrity, got $actual" >&2
  exit 1
fi

tar -xzf "$TMP/pkg.tgz" -C "$TMP"
for f in swagger-ui-bundle.js swagger-ui.css favicon-32x32.png LICENSE; do
  cp "$TMP/package/$f" "$DEST/$f"
done
echo "$VERSION" > "$DEST/VERSION"
echo "swagger-ui-dist $VERSION -> $DEST"
