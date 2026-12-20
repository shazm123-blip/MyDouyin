"""Join the cold_batch.py readbacks and the opt-in Renren guest test.
Redirect stdout to a CSV. Diagnostics and coverage totals go to stderr.
"""
import argparse
import base64
import csv
import json
import sys
from collections import Counter, defaultdict
from pathlib import Path
from urllib.parse import unquote


def apple(path, legacy=False):
    labels = defaultdict(list)
    local, fetch, rank = {}, {}, {}
    counts = None
    newest, matched = {}, {}
    raw_empty = False
    verified = False
    rx_tx = []
    for line in path.read_text().splitlines():
        if line.startswith(("COLD_OMITTED", "COLD_MISSING")):
            raise ValueError(f"{path}: {line}")
        if line == "COLD_READBACK_WRITES 0 0":
            verified = True
        if line.startswith("COLD_TCP_RX_TX "):
            rx_tx.append(line.split()[1:])
        if line.startswith("COLD_LOCAL "):
            counts = list(map(int, line.split()[1:]))
        if line.startswith("AUDIT_NEWEST "):
            _, rid, day = line.split()
            newest[rid] = day
        if line.startswith("AUDIT_MATCH "):
            _, rid, size = line.split()
            matched[rid] = int(size)
        if line.startswith("AUDIT_BILI "):
            _, rid, reason = line.split()
            if rid in rank:
                raise ValueError(f"{path}: duplicate rank {rid}")
            rank[rid] = reason
        if line == "AUDIT_XM 0 0 0 0":
            raw_empty = True
        if not line.startswith(("AUDIT_LABEL ", "COLD_ENTRY ", "AUDIT_FETCH ")):
            continue
        tag, mode, channel, query, *data = line.split()
        key = mode, channel, unquote(query)
        if tag == "AUDIT_LABEL":
            if data:
                labels[key].append(base64.b64decode(data[0], validate=True).decode())
            continue
        table = local if tag == "COLD_ENTRY" else fetch
        if key in table:
            raise ValueError(f"{path}: duplicate {tag} {key}")
        table[key] = list(map(int, data))
    if (not legacy and not verified) or not counts or counts[::2] != counts[1::2] or len(rx_tx) < 6 or rx_tx[-5] != rx_tx[-1]:
        raise ValueError(f"{path}: incomplete directory, thumbnail or traffic verification")
    if fetch.keys() - local.keys() or labels.keys() - local.keys():
        raise ValueError(f"{path}: missing readback")
    # charts is also scheduled for the desktop layout without a separate tab.
    labels.setdefault(("fanqie", "charts", "-"), ["榜单"])
    for key, (n,) in local.items():
        mode, channel, query = key
        ms, seen = fetch.get(key, ("", ""))
        title = " / ".join(dict.fromkeys(labels[key]))
        if not title or (query != "-" and (mode, channel) != ("fanqie", "category") and seen == ""):
            raise ValueError(f"{path}: missing label or preparation sample {key}")
        if mode == "hongguo" and "&content=" in query:
            title = labels[mode, channel, query.split("&")[1]][0] + " · " + title
        day, equal = "", ""
        status = "ok" if n > 0 else "missing"
        if seen != "" and seen <= 0:
            status = "fetch_error" if seen < 0 else "empty"
        if (mode, channel) == ("bili", "hot") and query.startswith("rid="):
            reason = rank.pop(query[4:])
            if reason == "ok" and newest:
                day = newest[query[4:]]
                equal = matched.get(query[4:], 0)
                if n != equal:
                    raise ValueError(f"{path}: ranking identity mismatch {key}")
            if reason != "ok":
                status = reason
        if key == ("ximalaya", "rank", "board=14:346") and raw_empty:
            status = "upstream_empty"
        yield key, title, ms, seen, n, status, day, equal
    if rank:
        raise ValueError(f"{path}: unmatched rankings {rank}")


def renren(path):
    log = path.read_text()
    if "--- PASS: TestWarmRenrenDirectoryLive" not in log:
        raise ValueError(f"{path}: incomplete Renren verification")
    for line in log.splitlines():
        if "AUDIT_RR " in line:
            row = json.loads(line.split("AUDIT_RR ")[1])
            key = "renren", row["Channel"], unquote(row["Filter"]) or "-"
            yield key, row["Title"], row["Millis"], row["Fetched"], row["Local"], "ok", "", ""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for arg in ("mac", "mobile", "renren"):
        parser.add_argument(arg, type=Path)
    parser.add_argument("--earlier-mac", type=Path, help="Optional initial run recorded before adding file counters")
    parser.add_argument("--paused-mac", type=Path, help="Optional run with the prior challenge pause active")
    args = parser.parse_args()
    output = csv.writer(sys.stdout, lineterminator="\n")
    output.writerow(["profile", "mode", "channel", "filter", "title", "prepare_ms", "prepared", "local", "status", "newest_video_date", "matched_ids"])
    runs = [("mac", apple(args.mac)), ("mobile", apple(args.mobile)), ("go", renren(args.renren))]
    if args.paused_mac:
        runs.insert(0, ("mac_paused", apple(args.paused_mac)))
    if args.earlier_mac:
        runs.insert(0, ("mac_first", apple(args.earlier_mac, legacy=True)))
    for profile, rows in runs:
        statuses = Counter()
        unique = set()
        for key, title, ms, seen, n, status, day, equal in sorted(rows):
            if key in unique or (status == "ok" and n <= 0):
                raise ValueError(f"{profile}: inconsistent readback {key}")
            unique.add(key)
            statuses[status] += 1
            output.writerow([profile, *key, title, ms, seen, n, status, day, equal])
        print(profile, len(unique), dict(statuses), file=sys.stderr)


if __name__ == "__main__":
    main()
