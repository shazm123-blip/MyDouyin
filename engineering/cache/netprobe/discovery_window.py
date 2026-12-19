"""Export isolated discovery windows with independent core and process counters."""
import argparse
import csv
from pathlib import Path
import sys

PHASES = ("warm", "screen", "ready", "open", "enter", "repeat", "fast", "refill")
HEADER = ("layout mode phase screen total_items new_unique offset target_from_offset visible_page_requests "
          "cover_attempts decoded has_more elapsed_ms tcp_bytes page_bytes thumbnail_bytes page_files "
          "thumbnail_files logical_writes diskio_byteswritten").split()


def rows(layout, path):
    data = {}
    for line in path.read_text().splitlines():
        if line.startswith(("DISCOVERY_STEP ", "DISCOVERY_DELTA ", "DISCOVERY_IO ")):
            tag, key, *fields = line.split()
            if (tag, key) in data:
                raise ValueError(f"{layout} duplicate {tag} {key}")
            data[tag, key] = fields
    for mode in (["hongguo"] if layout == "wide" else ["hongguo", "fanqie"]):
        previous = 0
        for phase in PHASES:
            key = mode + "_" + phase
            step = data["DISCOVERY_STEP", key]
            counters = list(map(int, data["DISCOVERY_DELTA", key]))
            writes = list(map(int, data["DISCOVERY_IO", key]))
            n, total, new, offset, target, requests, attempts, hits = map(int, step[:8])
            expected = {"warm": 0, "screen": 1, "fast": 4}.get(phase, 3) * n
            if (n <= 0 or target != expected or total != previous + new or hits != attempts
                    or (total < offset + target and step[8] != "false")
                    or (phase != "warm" and (counters[1] or counters[3]))
                    or (phase in ("open", "repeat") and (any(counters) or requests or new))):
                raise ValueError(f"{layout} failed {key}: {step}, {counters}")
            previous = total
            if phase in ("screen", "ready", "warm"):
                step[5] = ""  # Startup does not use the visible cursor callback.
            yield [layout, mode, phase, *step, *counters, *writes]


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for layout in ("mac", "mobile", "wide"):
        parser.add_argument(layout, type=Path)
    records = [row for layout, path in vars(parser.parse_args()).items() for row in rows(layout, path)]
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(HEADER)
    writer.writerows(records)
