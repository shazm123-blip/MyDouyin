"""Check a saved set of accessibility frames. See README for recapture instructions."""
import argparse
from itertools import combinations
import json
from pathlib import Path

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("capture", type=Path, nargs="?", default=Path(__file__).with_name("frames.json"))
data = json.loads(parser.parse_args().capture.read_text())
reader = ["返回", "添加书签", "更多阅读操作", "上一章", "下一章", "目录", "听书", "自动翻页", "排版"]
audio = ["上一集", "播放", "下一集", "前进 30 秒", "后退 15 秒", "定时关闭", "音频文稿", "专辑选集", "播放倍速", "AirPlay"]
video = ["返回", "更多播放操作", "播放", "快退 10 秒", "快进 10 秒"]
cases = {
    "reader narrow large": reader,
    "reader narrow short large": reader,
    "audio narrow large": audio,
    "audio narrow last": audio,
    "video narrow": video + ["上一集", "下一集", "播放倍速", "横屏全屏"],
    "video narrow short large": video,
    "video split large": video,
}
for case, buttons in cases.items():
    # Centered in the safe area of a 390 x 844 phone or an 834 x 1210 tablet.
    left, right, top, bottom = (163.5, 670.5, 0, 1210) if "split" in case else (35, 355, 0, 844)
    if "short" in case:
        top, bottom = 298.5, 558.5
    rows = data[case]
    by_label = {item["label"]: item for item in rows}
    required = buttons.copy()
    if not case.startswith("reader"):
        required.append("播放进度")
    if not case.startswith("audio"):
        prefix = "海上日出与山间来信：一段漫长旅程的开端，"
        title, = [name for name in by_label if name.startswith(prefix)]
        assert "第十二章 远方的灯塔与一封信" in title, (case, title)
        required.append(title)
    if case == "video narrow short large":
        required.append("1:10:00 / 3:00:00")
    if case.startswith("audio") or "上一集" in buttons:
        for name, enabled in (("上一集", "last" in case), ("下一集", "last" not in case)):
            assert by_label[name].get("enabled", True) == enabled, (case, name)
    for name in required:
        assert sum(item["label"] == name for item in rows) == 1, (case, name)
        x, y, w, h = by_label[name]["frame"]
        assert left <= x and x+w <= right and top <= y and y+h <= bottom, (case, name)
        if name in buttons:
            assert w >= 44 and h >= 44, (case, name, w, h)
        if name == "播放进度":
            assert w >= 120 and h > 0, (case, w)
    for a, b in combinations(required, 2):
        x, y, w, h = by_label[a]["frame"]
        u, v, p, q = by_label[b]["frame"]
        assert x+w <= u or u+p <= x or y+h <= v or v+q <= y, (case, a, b)
    print(case, len(buttons), "buttons passed")
