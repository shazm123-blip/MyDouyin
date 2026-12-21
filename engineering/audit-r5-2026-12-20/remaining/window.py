"""Time the real CatalogWindow implementation in disposable Release packages."""
import argparse
from pathlib import Path
import shutil
import statistics
import subprocess
import tempfile

here = Path(__file__).resolve().parent
root = here.parents[2]
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--baseline", type=Path, default=root / "build.noindex/remaining-r5/before")
parser.add_argument("--current", type=Path, default=root)
parser.add_argument("--rounds", type=int, default=7)
args = parser.parse_args()
if args.rounds < 1:
    parser.error("Provide a positive round count")


def build(tree, package):
    base = tree / "apple/MyDouyinKit"
    shutil.copytree(base / "Sources", package / "Sources")
    shutil.copy2(base / "Package.swift", package)
    shutil.copytree(base.parent / "MyDouyinCore.xcframework", package.parent / "MyDouyinCore.xcframework")
    tests = package / "Tests/MyDouyinKitTests"
    tests.mkdir(parents=True)
    shutil.copy2(here / "window.swift.txt", tests / "Window.swift")
    command = ["swift", "test", "--package-path", package, "-c", "release", "--filter", "measureLaunchWindow"]
    subprocess.run(command, check=True, stdout=subprocess.DEVNULL)
    return [*command, "--skip-build"]


with tempfile.TemporaryDirectory() as tmp:
    samples = {}
    jobs = []
    for label, tree in [("before", args.baseline), ("after", args.current)]:
        jobs.append((label, build(tree, Path(tmp) / label / "MyDouyinKit")))
    for i in range(args.rounds):
        for label, command in jobs if i % 2 == 0 else jobs[::-1]:
            lines = subprocess.check_output(command, text=True, stderr=subprocess.STDOUT).splitlines()
            result = {name: float(value) for line in lines if line.startswith("WINDOW ")
                      for _, name, value in [line.split()]}
            if set(result) != {"home", "many", "short", "list"}:
                raise RuntimeError(lines[-8:])
            for name, value in result.items():
                samples.setdefault((label, name), []).append(value)
    for (label, name), values in samples.items():
        print("WINDOW", label, name, "us", *(f"{v:.3f}" for v in values), "median", round(statistics.median(values), 3))
