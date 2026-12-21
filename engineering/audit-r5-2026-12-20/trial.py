"""Measure two experimental fast paths using temporary Go overlays, without editing production files."""
import json
import pathlib
import re
import resource
import statistics
import subprocess
import tempfile

folder = pathlib.Path(__file__).resolve().parent
root = folder.parents[1]
core = root / "internal/core"


def variant(file, old, new, tmp, mapping):
    src = core / file
    body = src.read_text()
    if body.count(old) != 1:
        raise RuntimeError(f"{src.name} changed: review the experiment before repeating")
    dst = tmp / file
    dst.write_text(body.replace(old, new))
    mapping[str(src)] = str(dst)


def compile_test(tmp, trial):
    mapping = {str(core / "r5_probe_test.go"): str(folder / "probe_test.go.txt")}
    if trial:
        # Re-encode a copy. The private shelves still refresh on every request.
        variant("catalog_feed.go", "fingerprint = sha256.Sum256(encoded)", """
            copyForHash := p
            copyForHash.CachedAt = 0
            stable, marshalErr := json.Marshal(copyForHash)
            if marshalErr != nil { return }
            fingerprint = sha256.Sum256(append([]byte(key), stable...))
            """, tmp, mapping)
        feed = tmp / "catalog_feed.go"
        feed.write_text(feed.read_text().replace('import (', 'import (\n "encoding/json"', 1))
        # A late foreground join may still use the normal encoded entry.
        variant("catalog.go", "page = pack(result)", """
            skip := false
            if f.predicted {
                s.mu.Lock()
                skip = !f.promoted && (len(s.entries) >= 90 || (s.stats.Bytes+len(encoded))*5 > s.limit*4)
                s.mu.Unlock()
            }
            if !skip { page = pack(result) }
            """, tmp, mapping)
    overlay = tmp / "overlay.json"
    overlay.write_text(json.dumps({"Replace": mapping}))
    binary = tmp / ("trial.test" if trial else "base.test")
    subprocess.run(["go", "test", "-c", "-overlay=" + str(overlay), "-o", binary, "./internal/core"],
                   cwd=root, check=True)
    return binary


def cpu_ms():
    usage = resource.getrusage(resource.RUSAGE_CHILDREN)
    return (usage.ru_utime + usage.ru_stime) * 1000


def measure(binary, name):
    # Charge child user + system time. Includes per-process setup and shutdown.
    start = cpu_ms()
    data = subprocess.check_output([binary, "-test.short", "-test.run=^$", "-test.bench=^" + name + "$",
                                    "-test.benchmem", "-test.benchtime=200x"], cwd=core, text=True)
    cpu = cpu_ms() - start
    row = next(line for line in data.splitlines() if line.startswith("BenchmarkR5"))
    def value(unit):
        return float(re.search(r"([0-9.]+) " + unit, row)[1])
    print(binary.name, row, f"cpu_ms={cpu:.1f}")
    return value("ns/op"), value("B/op"), value("allocs/op"), cpu


with tempfile.TemporaryDirectory() as tmp:
    paths = [compile_test(pathlib.Path(tmp), trial) for trial in (False, True)]
    for name in ["BenchmarkR5TV/advance=true", "BenchmarkR5Full/pack=true"]:
        for_pair = {path: [] for path in paths}
        for i in range(7):
            for path in (paths if i % 2 == 0 else paths[::-1]):
                for_pair[path].append(measure(path, name))
        for path in paths:
            print("MEDIAN", name, path.name, *map(statistics.median, zip(*for_pair[path])))
