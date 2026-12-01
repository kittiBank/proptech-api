#!/usr/bin/env bash
# Generates code from api/openapi.yaml. Run with `task gen`; CI fails if the result differs from what's committed.
#   internal/gen/apitypes/types.gen.go  Go types (oapi-codegen, pinned in go.mod `tool`)
#   api/openapi.d.ts                    TypeScript types for proptech-web (openapi-typescript)
set -euo pipefail
cd "$(dirname "$0")/.."

OPENAPI_TYPESCRIPT_VERSION=7.13.0

go tool oapi-codegen -config oapi-codegen.yaml api/openapi.yaml
npx --yes "openapi-typescript@${OPENAPI_TYPESCRIPT_VERSION}" api/openapi.yaml -o api/openapi.d.ts
echo "generated: internal/gen/apitypes/types.gen.go, api/openapi.d.ts"
