"""Check the six Apple rate displays and solid-color ratios without launching either app."""
import json
from pathlib import Path
import re
import subprocess

root = Path(__file__).resolve().parents[2]
app = root / "apple/MyDouyinApp"
tv = root / "tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/theme/TvTheme.kt"


def from_hex(value):
    return [n / 255 for n in bytes.fromhex(value)]


def luminance(rgb):
    def linear(x):
        return x / 12.92 if x <= 0.04045 else ((x + 0.055) / 1.055) ** 2.4
    return sum(c * linear(x) for c, x in zip([0.2126, 0.7152, 0.0722], rgb))


def contrast(a, b):
    lo, hi = sorted([luminance(a), luminance(b)])
    return (hi + 0.05) / (lo + 0.05)


tokens = (app / "DesignSystem/ThemeTokens.swift").read_text()
ink = re.search(r'accentPillForeground[^}]+?Color\(hex: 0x([a-fA-F0-9]{6})\) : Color.white', tokens)[1]
colors = json.loads((app / "Resources/Assets.xcassets/AccentColor.colorset/Contents.json").read_text())
assert len(colors["colors"]) == 4
for item in colors["colors"]:
    scheme = [a["value"] for a in item.get("appearances", [])]
    comp = item["color"]["components"]
    assert item["color"]["color-space"] == "srgb" and float(comp["alpha"]) == 1
    fill = [float(comp[key]) for key in ("red", "green", "blue")]
    fg = ink if "dark" in scheme else "ffffff"
    ratio = contrast(fill, from_hex(fg))
    print("Apple", " ".join(scheme) or "default", fg, "%.2f" % ratio)
    assert ratio >= 4.5, (scheme, ratio)

palette = tv.read_text()
pills = re.findall(r'focusPillFill = Color\(0xFF(\w{6})\),\s+focusPillText = Color\(0xFF(\w{6})\)', palette)
assert len(pills) == 2
for bg, fg in pills:
    ratio = contrast(from_hex(bg), from_hex(fg))
    print("TV", bg, fg, "%.2f" % ratio)
    assert ratio >= 4.5, (bg, fg, ratio)

matches = [(file.name, i) for file in sorted(app.rglob("*.swift"))
           for i, line in enumerate(file.read_text().splitlines(), 1) if '"%.2gx"' in line]
print("Rate format", len(matches), "occurrences", matches)
print(subprocess.check_output(["swift", "-e", '''
import Foundation
for rate in [0.75, 1.0, 1.25, 1.5, 1.75, 2.0, 2.5, 3.0] {
    print(rate, String(format: "%.2gx", rate))
}
'''], text=True).strip())
