"""Compare the P2 and current public thumbnail paths in alternating order."""
import argparse
import json
import os
from pathlib import Path
import re
import statistics
import subprocess
import tempfile

here = Path(__file__).resolve().parent
root = here.parents[2]
parser = argparse.ArgumentParser()
parser.add_argument("--baseline", type=Path, default=root / "build.noindex/next-r5/before")
parser.add_argument("--rounds", type=int, default=7)
args = parser.parse_args()
if args.rounds < 1 or not (args.baseline / "internal/core/catalog.go").exists():
    parser.error("Pass a P2 source tree and positive round count")


def build(tree, out):
    target = tree / "internal/core/next_metrics_test.go"
    mapping = {"Replace": {str(target): str(here / "metrics_test.go.txt")}}
    overlay = out.with_suffix(".json")
    overlay.write_text(json.dumps(mapping))
    subprocess.run(["go", "test", "-c", "-overlay=" + str(overlay), "-o", out, "./internal/core"],
                   cwd=tree, check=True)
    return out, tree / "internal/core"


def run(config, quota):
    binary, cwd = config
    env = dict(os.environ, BENCH_RECEIPT=str(int(binary.name == "after")), BENCH_QUOTA=str(quota))
    proc = subprocess.run([binary, "-test.short", "-test.v", "-test.run=^TestNextCovers$"],
                          cwd=cwd, env=env, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    if proc.returncode:
        raise RuntimeError(proc.stdout)
    line = next(row.split("NEXT ")[1] for row in proc.stdout.splitlines() if "NEXT " in row)
    print(binary.name, "quota", quota, line, flush=True)
    return {k: float(v) for k, v in re.findall(r"(\w+)=([0-9.]+)", line)}


print(subprocess.check_output(["go", "version"], text=True).strip(), "rounds", args.rounds)
with tempfile.TemporaryDirectory() as tmp:
    base = Path(tmp).resolve()
    runs = [build(args.baseline.resolve(), base / "before"), build(root, base / "after")]
    for binary, cwd in runs:
        trace = subprocess.check_output([binary, "-test.short", "-test.v", "-test.run=^TestNextAttribution$"],
                                        cwd=cwd, text=True)
        for line in trace.splitlines():
            if "CREDIT " in line:
                print(binary.name, "CREDIT", line.split("CREDIT ")[1])
    for flag in (0, 1):
        results = {c: [] for c in runs}
        for i in range(args.rounds):
            for c in runs if i % 2 == 0 else runs[::-1]:
                results[c].append(run(c, flag))
        for config, rows in results.items():
            print("MEDIAN", config[0].name, "quota", flag, " ".join(
                f"{k}={statistics.median(row[k] for row in rows):.12g}" for k in rows[0]))
