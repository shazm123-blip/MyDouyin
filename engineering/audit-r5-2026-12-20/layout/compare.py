"""Run identical WebVTT tests and alternate two locally compiled binaries."""
import argparse
import json
import re
import resource
import statistics
import subprocess
import tempfile
from pathlib import Path

here = Path(__file__).resolve().parent
root = here.parents[2]
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--baseline", type=Path, default=root / "build.noindex/ui-r5/before")
parser.add_argument("--rounds", type=int, default=7)
args = parser.parse_args()
if args.rounds < 1 or not (args.baseline / "internal/subutil/subutil.go").exists():
    parser.error("Pass --baseline <source tree> and a positive --rounds")


def build(tree, exe):
    package = tree / "internal/subutil"
    files = {str(package / "corpus_test.go"): str(here / "corpus_test.go.txt")}
    if tree != root:
        files[str(package / "subtitle_test.go")] = str(root / "internal/subutil/subtitle_test.go")
    overlay = exe.with_suffix(".json")
    overlay.write_text(json.dumps({"Replace": files}))
    subprocess.run(["go", "test", "-c", "-overlay=" + str(overlay), "-o", exe, "./internal/subutil"],
                   cwd=tree, check=True)
    out = subprocess.check_output([exe, "-test.v", "-test.run=^TestWebVTT"], text=True)
    return next(row.split("CORPUS ")[1] for row in out.splitlines() if "CORPUS " in row)


print(subprocess.check_output(["go", "version"], text=True).strip(), "rounds", args.rounds)
with tempfile.TemporaryDirectory() as tmp:
    binaries = [Path(tmp).resolve() / name for name in ("before", "after")]
    hashes = []
    for path, binary in zip([args.baseline.resolve(), root], binaries):
        data = build(path, binary)
        print(binary.name, data)
        hashes.append(data)
    if hashes[0] != hashes[1]:
        raise ValueError("changed subtitle output")
    groups = {}
    cpu = {}
    for i in range(args.rounds):
        for exe in (binaries if i % 2 == 0 else binaries[::-1]):
            start = resource.getrusage(resource.RUSAGE_CHILDREN)
            out = subprocess.check_output([exe, "-test.run=^$", "-test.bench=^BenchmarkWebVTT$",
                                           "-test.benchmem", "-test.benchtime=250x", "-test.cpu=1"], text=True)
            stop = resource.getrusage(resource.RUSAGE_CHILDREN)
            seconds = stop.ru_utime - start.ru_utime + stop.ru_stime - start.ru_stime
            cpu.setdefault(exe.name, []).append(seconds)
            print(exe.name, "test_process_cpu_seconds", round(seconds, 6))
            for line in out.splitlines():
                if not line.startswith("BenchmarkWebVTT/"):
                    continue
                print(exe.name, line, flush=True)
                values = {k: float(v) for v, k in re.findall(r"([0-9.]+) (ns/op|B/op|allocs/op)", line)}
                groups.setdefault((exe.name, line.split()[0]), []).append(values)
    if len(groups) != 6 or any(len(group) != args.rounds for group in groups.values()):
        raise ValueError("incomplete measurements")
    for name, times in cpu.items():
        print("MEDIAN", name, "test_process_cpu_seconds", round(statistics.median(times), 6))
    for key, group in groups.items():
        print("MEDIAN", *key, *(f"{k}={statistics.median(d[k] for d in group):.1f}" for k in group[0]))
