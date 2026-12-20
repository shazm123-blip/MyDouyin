"""Validate and export a pair of cold_batch.py --youtube-window logs to CSV."""
import argparse
import csv
from pathlib import Path
import sys

ROUTES = {"home", "music", "news", "courses", "sports", "live", "author", "author_news", "author_courses"}
PHASES = {"open": "open", "0": "enter", "1": "repeat", "fast": "fast", "2": "refill"}
FIELDS = ("layout route phase initial_items initial_more screen page_requests new_unique decoded attempts "
          "no_page_error after_more next_items related_items tcp_bytes page_bytes cover_bytes page_files cover_files").split()


def read(layout, path):
    data, meters = {}, {}
    for line in path.read_text().splitlines():
        if not line.startswith("YT_"):
            continue
        tag, key, *values = line.split()
        if tag == "YT_INCOMPLETE":
            raise ValueError(f"{layout} short window at {key}: {values}")
        if tag == "YT_MISSING":
            raise ValueError(f"{layout} missing {key}")
        if tag == "YT_STEP":
            key += "_" + values.pop(0)
        elif tag in ("YT_SEARCH", "YT_RELATED", "YT_COMMENTS"):
            values.insert(0, key)
            key = ""
        if tag == "YT_DELTA":
            meters[key] = list(map(int, values))
        else:
            data[tag, key] = values

    def row(route, phase, meter, *values):
        counts = meters[meter]
        if len(counts) != 5 or any(n < 0 for n in counts):
            raise ValueError(f"{layout} invalid counters at {meter}")
        if (phase != "open" and (counts[1] or counts[3])) or (phase == "repeat" and any(counts)):
            raise ValueError(f"{layout} unexpected transfer or write at {meter}")
        return [layout, route, phase, *values, *([""] * (11 - len(values))), *counts]

    if {k for tag, k in data if tag == "YT_OPEN"} != ROUTES:
        raise ValueError(f"{layout} incomplete run")
    for tag, route in data:
        if tag != "YT_OPEN":
            continue
        initial, more, screen = data[tag, route]
        available, has_more = int(initial), more == "true"
        for suffix, phase in PHASES.items():
            meter = route + "_" + suffix
            if phase == "open":
                yield row(route, phase, meter, initial, more, screen)
                continue
            size = screen
            fields = data["YT_STEP", meter]
            if fields[4] != "true" or fields[2] != fields[3]:
                raise ValueError(f"{layout} page or image error at {meter}")
            n = int(size)
            start = max(0, available - 2*n) if phase == "refill" else (n if phase == "fast" else 0)
            target = n * (3 if phase == "fast" else 2)
            required = start + n + target
            if (has_more and available < required) != (int(fields[0]) > 0):
                raise ValueError(f"{layout} unexpected refill at {meter}")
            # Items are merged by stable ID. A full 300-card buffer can slide.
            available += int(fields[1])
            has_more = fields[5] == "true"
            if int(fields[3]) < min(target, max(0, available - start - n)):
                raise ValueError(f"{layout} incomplete window at {meter}")
            yield row(route, phase, meter, initial, more, size, *fields)
    for route, tag in [("search", "YT_SEARCH"), ("detail", "YT_COMMENTS")]:
        count, more, next_count = data[tag, ""]
        related = data["YT_RELATED", ""][0] if route == "detail" else ""
        if int(count) <= 0 or more != "true" or int(next_count) <= 0 or related == "0":
            raise ValueError(f"{layout} incomplete client sample at {route}")
        yield row(route, "client", route, count, more, *([""] * 7), next_count, related)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mac", type=Path)
    parser.add_argument("mobile", type=Path)
    args = parser.parse_args()
    records = [*read("Mac", args.mac), *read("mobile", args.mobile)]
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(FIELDS)
    writer.writerows(records)
