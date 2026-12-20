#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
overlay=$(mktemp)
trap 'rm -f "$overlay"' EXIT
python3 - <<'PY' > "$overlay"
import json, pathlib
root = pathlib.Path.cwd()
print(json.dumps({"Replace": {
    str(root / "internal" / pkg / "audit_probe_test.go"):
    str(root / "engineering/audit-2026-12-20" / (test + "_test.go.txt"))
    for pkg, test in [("assetcache", "cache"), ("core", "catalog")]
}}))
PY
go test -overlay="$overlay" -count=1 -short -run '^TestAudit' -v ./internal/assetcache ./internal/core
