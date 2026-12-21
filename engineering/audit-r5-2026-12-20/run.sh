#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
overlay=$(mktemp)
trap 'rm -f "$overlay"' EXIT
python3 - <<'PY' > "$overlay"
import json, pathlib
r = pathlib.Path.cwd()
print(json.dumps({"Replace": {str(r/"internal/core/r5_probe_test.go"):str(r/"engineering/audit-r5-2026-12-20/probe_test.go.txt")}}))
PY
bin=$(mktemp -d)
trap 'rm -f "$overlay" "$bin/probe.test" && rmdir "$bin"' EXIT
go test -c -overlay="$overlay" -o "$bin/probe.test" ./internal/core
R5_RECEIPT=0 "$bin/probe.test" -test.short -test.run '^TestR5(Gate|Trace|Warm|Plan)$' -test.count=3 -test.v
echo "Emulated admission check + three-failure cutoff. ok still counts original HTTP responses."
R5_RECEIPT=1 "$bin/probe.test" -test.short -test.run '^TestR5Warm$' -test.count=3 -test.v
# Isolate globals and weak-reference cleanup between heap samples.
for distinct in true false; do
  for hot in 90 12 0; do
    for n in 1 2 3; do
      "$bin/probe.test" -test.short -test.run "^TestR5Heap$/^distinct-$distinct$/^hot-$hot$" -test.v
    done
  done
done
go test -short -overlay="$overlay" -run '^$' -bench '^BenchmarkR5' -benchmem -benchtime=200x -count=5 ./internal/core
