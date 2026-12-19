"""Prepare and summarize one device/build/fixture playback acceptance run."""
import argparse
import csv
import math
import re
from pathlib import Path

SCENARIOS = ("cold", "next", "cross", "rapid")
TRIALS = 30
META = ("device", "build", "fixture")
TIMES = ("resolve_ms", "first_byte_ms", "frame_ms", "audio_ms", "old_close_ms")
FLAGS = ("black", "wrong", "double_audio")
FIELDS = (*META, "scenario", "trial", "result", *TIMES, *FLAGS, "wasted_bytes")


def check_labels(labels):
    if not all(re.fullmatch(r"[\w][\w.+-]*", label) for label in labels):
        raise ValueError("设备、构建和片源请使用简短代号，以字母或数字开头")


def template(path, device, build, fixture):
    check_labels((device, build, fixture))
    with path.open("x", encoding="utf-8", newline="") as f:
        writer = csv.DictWriter(f, fieldnames=FIELDS)
        writer.writeheader()
        for scenario in SCENARIOS:
            for trial in range(1, TRIALS + 1):
                writer.writerow(dict(device=device, build=build, fixture=fixture,
                                     scenario=scenario, trial=trial))


def validate(row):
    if None in row or None in row.values():
        raise ValueError("列数不匹配")
    if row["scenario"] not in SCENARIOS or row["trial"] not in map(str, range(1, TRIALS + 1)):
        raise ValueError("场景或试次无效")
    if row["result"] not in ("", "ok", "fail"):
        raise ValueError("result 仅允许 ok、fail 或空白")
    if row["scenario"] == "cold" and row["old_close_ms"]:
        raise ValueError("冷启动请留空 old_close_ms")
    for key in FLAGS:
        if row[key] not in ("", "0", "1"):
            raise ValueError(f"{key} 仅允许 0、1 或空白")
    for key in (*TIMES, "wasted_bytes"):
        value = row[key]
        if key in ("resolve_ms", "first_byte_ms") and value == "pre":
            continue
        if value and not value.isdecimal():
            raise ValueError(f"{key} 应为非负整数")


def summarize(rows):
    groups = {scenario: {} for scenario in SCENARIOS}
    labels = None
    for line, row in enumerate(rows, 2):
        try:
            validate(row)
            current = tuple(row[key] for key in META)
            check_labels(current)
            if labels is not None and labels != current:
                raise ValueError("不能混合设备、构建或片源")
            labels = current
            group = groups[row["scenario"]]
            if row["trial"] in group:
                raise ValueError("重复试次")
            group[row["trial"]] = row
        except ValueError as error:
            raise ValueError(f"第 {line} 行 {error}") from error
    if labels is None:
        raise ValueError("没有样本行")

    out = [" / ".join(labels)]
    ready = True
    for scenario, group in groups.items():
        rows = list(group.values())
        times = TIMES[:-1] if scenario == "cold" else TIMES
        recorded = [r for r in rows if r["result"]]
        failed = sum(r["result"] == "fail" for r in recorded)
        issues = {key: sum(r[key] == "1" for r in rows) for key in FLAGS}
        good = [r for r in recorded if r["result"] == "ok" and all(r[k] == "0" for k in FLAGS)]
        incomplete = TRIALS - sum(
            all(r[k] for k in (*FLAGS, "wasted_bytes")) and
            (r["result"] == "fail" or all(r[k] for k in times)) for r in recorded
        )
        if incomplete or failed or any(issues.values()):
            ready = False
        out.append(f"{scenario} {len(recorded)}/{TRIALS} fail={failed} incomplete={incomplete}")
        for key, count in issues.items():
            known = sum(bool(r[key]) for r in rows)
            out.append(f"  {key}={count if known else '-'} ({known}/{TRIALS})")
        waste = [int(r["wasted_bytes"]) for r in rows if r["wasted_bytes"]]
        out.append(f"  wasted_bytes={sum(waste) if waste else '-'} ({len(waste)}/{TRIALS})")
        for key in times:
            values = sorted(int(r[key]) for r in good if r[key].isdecimal())
            n = len(values)
            stats = ""
            if n:
                stats = " ".join(f"P{p}={values[math.ceil(n * p / 100) - 1]}" for p in (50, 95))
            out.append(f"  {key} n={n} {stats}".rstrip())
    return "\n".join(out), ready


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(required=True, dest="action")
    create = commands.add_parser("template")
    create.add_argument("path", type=Path)
    for key in META:
        create.add_argument("--" + key, required=True)
    commands.add_parser("summary").add_argument("path", type=Path)
    args = parser.parse_args()
    try:
        if args.action == "template":
            template(args.path, args.device, args.build, args.fixture)
            return 0
        with args.path.open(encoding="utf-8-sig", newline="") as f:
            reader = csv.DictReader(f, strict=True)
            if reader.fieldnames != list(FIELDS):
                raise ValueError("请保留原始模板表头")
            report, ready = summarize(reader)
        print(report)
        return 0 if ready else 1
    except (OSError, ValueError, csv.Error) as error:
        parser.error(str(error))


if __name__ == "__main__":
    raise SystemExit(main())
