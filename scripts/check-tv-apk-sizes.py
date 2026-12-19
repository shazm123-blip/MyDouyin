"""Compare the three local-sign release APKs with the same ABI in the audit build."""
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
# Local-sign Release, R8 and compressed JNI, Go 1.27.4 / NDK 27.3, before P3-17.
BASELINE = {"arm64-v8a": 15_608_453, "armeabi-v7a": 16_228_849, "universal": 26_127_224}


def check_sizes(directory, version):
    sizes = {}
    for abi, baseline in BASELINE.items():
        name = f"mydouyin-tv-{version}-{abi}.apk"
        size = (directory / name).stat().st_size
        if not size:
            raise SystemExit(f"Empty APK: {name}")
        sizes[abi] = size
        message = f"{name} {size / 2**20:.2f} MiB ({size / baseline - 1:+.1%})"
        print(("::warning::Review APK growth: " if size > baseline * 1.05 else "") + message)
    if max(sizes["arm64-v8a"], sizes["armeabi-v7a"]) >= sizes["universal"]:
        raise SystemExit("Expected both split APKs to be smaller than universal")


if __name__ == "__main__":
    check_sizes(ROOT / "build.noindex/android-tv", (ROOT / "mobile-version.txt").read_text().strip())
