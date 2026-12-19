"""Export public route timings, keeping bridge samples distinct from UI checks.

python3 engineering/cache/summarize_guest_probe.py build.noindex/disk 2026-12-19
Reads {ios,mac}-{tabs,filters,actions1,actions}.log, all.log, after.log and net2.log.
"""
import csv
import sys
from collections import Counter, defaultdict
from pathlib import Path


def clean(route):
    # Match the labels in pages.csv, retaining provider order and indices.
    for key, label in [("-1", "全部"), ("0", "女频"), ("1", "男频")]:
        prefix = "category/" + key
        if route == prefix or route.startswith(prefix + "/"):
            return "category/" + label + route[len(prefix):]
    if route.startswith("charts/"):
        route = route.replace("/2/", "/阅读榜/", 1).replace("/1/", "/新书榜/", 1)
    return route


def export(logs, stamp):
    directory = Path(__file__).parent
    samples = []
    by_route = defaultdict(list)

    def record(origin, batch, site, route, stage, elapsed, count, status):
        if route.startswith(("=", "+", "-", "@")) or "://" in route:
            raise ValueError("unexpected route")
        limit = {"preview": 50, "repeat": 10}.get(stage, 1000)
        if status not in ("200", "成功"):
            result = "超时或传输失败" if status == "0" else "调用失败"
        elif count == "0":
            result = "空结果待核"
        elif float(elapsed) > limit:
            result = "超过参考线"
        else:
            result = "单次线内"
        samples.append([origin, batch, site, route, stage, elapsed, status, count, result])
        if stage in ("first", "next"):
            by_route[origin, site, clean(route) + ("/next" if stage == "next" else "")].append(len(samples) + 1)

    for device, prefix in (("iOS", "ios"), ("Mac", "mac")):
        for batch in ("tabs", "filters", "actions1", "actions"):
            logfile = logs / f"{prefix}-{batch}.log"
            if batch == "actions1" and not logfile.exists():
                continue
            data = logfile.read_text()
            if batch.startswith("actions") and "NATIVE\tcore\thealth\tfirst" not in data:
                raise ValueError(f"incorrect log {logfile}")
            if "NATIVE-END" not in data:
                raise ValueError(f"incomplete {device} {batch}")
            for line in data.splitlines():
                if line.startswith("NATIVE\t"):
                    _, site, route, stage, ms, n = line.split("\t")
                    record(device, batch, site, route, stage, ms, n, "异常" if int(n) < 0 else "成功")
    for batch in ("all", "after", "net2"):
        data = (logs / f"{batch}.log").read_text()
        if "\nPASS\n" not in data:
            raise ValueError(f"incomplete {batch}")
        for line in data.splitlines():
            if line.startswith("PAGE\t"):
                _, site, route, ms, code, n = line.split("\t")
                stage = "preview" if route.startswith("preview/") else "first"
                record("Go", batch, site, route, stage, ms, n, code)
            elif line.startswith("ENTRY\t"):
                _, key, stage, ms, n = line.split("\t")
                site, route = key.split("/", 1)
                record("Go", batch, site, route, "preview" if stage == "read" else stage, ms, n, "200")
            elif line.startswith("STREAM\t"):
                _, site, n, ms, total = line.split("\t")
                record("Go", batch, site, "search", "end" if n == "0" else "stream", ms, total, "200")

    with (directory / "pages.csv").open(encoding="utf-8-sig", newline="") as file:
        routes = list(csv.reader(file))[1:]
    coverage = []
    for device, site, kind, name, ref, *_ in routes:
        key = name.split(" ", 1)[0] if kind == "客户端频道" else name
        native = by_route.get((device, site, key), [])
        core = by_route.get(("Go", site, name), [])
        info = "、".join(samples[i-2][-1] for i in native)
        ui = "未连接" if device == "Android TV" else "待实测"
        coverage.append([device, site, kind, name, ref, info or "未测", " ".join(map(str, native)),
                         " ".join(map(str, core)), ui])
    # Fail closed before publishing a misleading UI checklist after an
    # interrupted export or a probe using an incompatible naming scheme.
    for platform in ("iOS", "Mac"):
        channels = [r for r in coverage if r[0] == platform and r[2] == "客户端频道"]
        if not channels or not all(r[6] for r in channels):
            raise ValueError(f"{platform} channel inventory changed, reconcile pages.csv")
    for table, header, rows in [
        ("samples", "层级 批次 平台 入口 阶段 毫秒 调用结果 数量 判定", samples),
        ("coverage", "端 平台 类型 入口 来源 桥接首访 桥接样本行 Go样本行 界面验收", coverage),
    ]:
        path = directory / f"guest-{table}-{stamp}.csv"
        with path.open("w", encoding="utf-8-sig", newline="") as out:
            writer = csv.writer(out, lineterminator="\n")
            writer.writerow(header.split())
            writer.writerows(rows)
        print(path.name, len(rows))
    for device in ("iOS", "Mac", "Android TV", "Go"):
        group = [r for r in samples if r[0] == device]
        print(device, len(group), Counter(r[-1] for r in group), "matched", sum(r[0] == device and bool(r[6]) for r in coverage))


if __name__ == "__main__":
    export(Path(sys.argv[1]), sys.argv[2])
