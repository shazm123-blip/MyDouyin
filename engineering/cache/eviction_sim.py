"""Compare admission and eviction under a synthetic scan, without file I/O.

Units are equal-sized, low-priority objects. No prefetch, expiry, pinned
screens, index costs or native caches. This is not an app benchmark.
"""

from collections import OrderedDict, deque


def simulate(split, gate, save_window=False):
    cold, hot = OrderedDict(), OrderedDict()
    # Only rejected identities, without their content. Bounded even for a long scan.
    recent = deque(maxlen=256)
    writes = 0

    def visit(key, checkpoint=False):
        nonlocal writes
        if checkpoint and (key in hot or key in cold):
            return
        if key in hot:
            hot.move_to_end(key)
        elif key in cold:
            del cold[key]
            if split:
                hot[key] = None
                if len(hot) > 600:
                    cold[hot.popitem(last=False)[0]] = None
            else:
                cold[key] = None
        else:
            if gate and len(hot) + len(cold) >= 800:
                if not checkpoint and key not in recent:
                    recent.append(key)
                    return
                if key in recent:
                    recent.remove(key)
            if len(hot) + len(cold) + 1 > 900:
                while len(hot) + len(cold) + 1 > 750:
                    cold.popitem(last=False)
            cold[key] = None
            writes += 1

    def hits(start):
        return sum(k in hot or k in cold for k in range(start, start + 120))

    # Capacity 1,000. Visit 120 favorites twice, then scan 5,000 one-offs.
    for _ in range(2):
        for key in range(120):
            visit(key)
    for key in range(120, 5120):
        visit(key)
    # One departure, with the last window still available in memory.
    # Persist its missing objects without adding a second user visit.
    if save_window:
        for key in range(5000, 5120):
            visit(key, checkpoint=True)
    result = hits(0), writes, hits(5000)

    # Change interests. Each new group gets three separate visits.
    for start in range(5120, 5840, 120):
        for _ in range(3):
            for key in range(start, start + 120):
                visit(key)
    return (*result, sum(k in hot for k in range(120)), hits(5720))


if __name__ == "__main__":
    print("policy favorites writes recent old_still_protected latest")
    for name, split, gate, save_window in [
        ("LRU", False, False, False),
        ("SLRU", True, False, False),
        ("SLRU+admission", True, True, False),
        ("SLRU+admission+window", True, True, True),
    ]:
        print(name, *simulate(split, gate, save_window))
