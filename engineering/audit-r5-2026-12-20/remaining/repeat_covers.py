"""Run the same five URLCache tests in fresh test processes and inspect shutdown logs."""
import argparse
from pathlib import Path
import re
import subprocess
import sys

root = Path(__file__).resolve().parents[3]
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--package", type=Path, default=root / "apple/MyDouyinKit")
parser.add_argument("--rounds", type=int, default=50)
args = parser.parse_args()
if args.rounds < 1:
    parser.error("Use a positive round count")
pattern = "imagePipelineClearDiskCache|cachedCoverPopulatesMemory|clearDiskCacheBlocks|prefetchedPostersSurvive|coverCacheSurvives"
command = ["swift", "test", "--package-path", args.package, "--filter", pattern]
for i in range(args.rounds):
    run = subprocess.run(command if i == 0 else [*command, "--skip-build"], text=True,
                         stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    if run.returncode or "5 tests in 0 suites passed" not in run.stdout or re.search("error-code=|Cache[.]db", run.stdout):
        print(run.stdout, file=sys.stderr)
        sys.exit(f"Failed at run {i + 1} of {args.rounds}")
print(f"PASS {args.rounds} processes x 5 tests, no Cache.db or error-code= log markers")
