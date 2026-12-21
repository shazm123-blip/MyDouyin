"""Measure unsigned .app directories and verify compressed TV libraries.
Example with Xcode's per-scheme -derivedDataPath set to freshIOS and freshMac:

python3 measure.py --app freshIOS/Build/Products/Release-iphoneos/MyMedia.app \
    --app freshMac/Build/Products/Release/MyMedia.app \
    --apk-dir tree/tv/android/app/build/outputs/apk/release \
    --libs tree/tv/android/app/src/main/jniLibs
"""
import argparse
from io import BytesIO
from pathlib import Path
from zipfile import ZipFile, ZIP_DEFLATED

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--app", type=Path, action="append", default=[])
parser.add_argument("--apk-dir", type=Path)
parser.add_argument("--libs", type=Path)
args = parser.parse_args()
if not (args.app or args.apk_dir) or bool(args.apk_dir) != bool(args.libs):
    parser.error("Pass at least one --app or both --apk-dir and --libs")


def mib(n):
    return round(n / 1048576, 2)


for path in args.app:
    files = [f for f in path.rglob("*") if f.is_file()]
    if not files or path.suffix != ".app":
        parser.error(f"Expected a populated .app directory at {path}")
    buf = BytesIO()
    with ZipFile(buf, "w", ZIP_DEFLATED, compresslevel=6) as package:
        for f in files:
            package.write(f, f.relative_to(path.parent))
    total = sum(f.stat().st_size for f in files)
    zipped = buf.tell()
    largest = sorted(((f.stat().st_size, f.name) for f in files), reverse=True)[:5]
    print(path.parent.name, len(files), total, zipped, mib(total), mib(zipped), largest)

if args.apk_dir:
    apks = sorted(args.apk_dir.glob("*.apk"))
    if not apks:
        parser.error(f"No APKs found in {args.apk_dir}")
    for path in apks:
        with ZipFile(path) as package:
            if package.testzip() is not None:
                raise ValueError(f"CRC failure in {path}")
            libs = [f for f in package.infolist() if f.filename.endswith("/libmydouyin_core.so")]
            if not libs:
                raise ValueError(f"No core library in {path}")
            for lib in libs:
                abi = Path(lib.filename).parent.name
                if abi not in ("arm64-v8a", "armeabi-v7a"):
                    raise ValueError(f"Unexpected ABI {abi}")
                expected = args.libs / abi / "libmydouyin_core.so"
                if expected.read_bytes() != package.read(lib):
                    raise ValueError(f"Packaged library differs from {expected}")
            zipped = path.stat().st_size
            total = sum(f.file_size for f in package.infolist())
            largest = sorted(((f.compress_size, f.filename, f.file_size)
                              for f in package.infolist()), reverse=True)[:3]
            print(path.name, zipped, mib(zipped), total, largest)
