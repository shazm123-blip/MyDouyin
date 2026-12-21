"""Compare projection updates and foreground reads against a checkout of the previous batch."""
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
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--baseline", type=Path, default=root / "build.noindex/remaining-r5/before")
parser.add_argument("--rounds", type=int, default=7)
args = parser.parse_args()
if args.rounds < 1 or not (args.baseline / "internal/core/catalog_disk.go").is_file():
    parser.error("Provide a baseline checkout and positive round count")


def compile_probe(tree, exe):
    target = tree / "internal/core/remaining_probe_test.go"
    overlay = exe.with_suffix(".json")
    overlay.write_text(json.dumps({"Replace": {
        str(target): str(here / "load_test.go.txt"),
        str(target.with_name("cover_metrics_test.go")): str(here.parent / "next/metrics_test.go.txt"),
    }}))
    subprocess.run(["go", "test", "-c", "-overlay=" + str(overlay), "-o", exe, "./internal/core"],
                   cwd=tree, check=True)
    return (exe, target.parent)


def measure(config, case):
    binary, directory = config
    covers = case in ("Covers", "Quota")
    test = "TestNextCovers" if covers else "TestRemaining" + case
    env = dict(os.environ, BENCH_RECEIPT="1", BENCH_QUOTA=str(int(case == "Quota")))
    log = subprocess.check_output([binary, "-test.v", "-test.short", "-test.run=^" + test + "$"],
                                  text=True, cwd=directory, stderr=subprocess.STDOUT, env=env)
    marker = "NEXT " if covers else "PROBE "
    row = next(line.split(marker)[1] for line in log.splitlines() if marker in line)
    print(binary.name, case, row, flush=True)
    return {key: float(value) for key, value in re.findall(r"(\w+)=([\d.]+)", row)}


print(subprocess.check_output(["go", "version"], text=True).strip(), "rounds", args.rounds)
with tempfile.TemporaryDirectory() as tmp:
    folder = Path(tmp).resolve()
    runs = [compile_probe(args.baseline.resolve(), folder/"before"), compile_probe(root, folder/"after")]
    for first, second in [runs, runs[::-1]]:
        cache = folder / ("cache-" + first[0].name)
        for (binary, directory), stage in [(first, "seed"), (second, "update"), (first, "read")]:
            env = dict(os.environ, REOPEN_ROOT=str(cache), REOPEN_STAGE=stage)
            subprocess.run([binary, "-test.short", "-test.run=^TestRemainingReopen$"], env=env,
                           cwd=directory, stdout=subprocess.DEVNULL, check=True)
        print("REOPEN", first[0].name, "->", second[0].name, "->", first[0].name, "PASS")
    for case in ("Publish", "Read", "Covers", "Quota"):
        samples = {config: [] for config in runs}
        for i in range(args.rounds):
            for config in runs if i % 2 == 0 else runs[::-1]:
                samples[config].append(measure(config, case))
        for config, rows in samples.items():
            print("MEDIAN", config[0].name, case, *(f"{k}={statistics.median(r[k] for r in rows):.12g}" for k in rows[0]))
