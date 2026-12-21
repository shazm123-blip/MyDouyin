"""Compare a clean f508d022 snapshot with the current Go sources on macOS."""
from pathlib import Path
import json
import os
import re
import resource
import statistics
import subprocess
import tempfile

folder = Path(__file__).resolve().parent
root = folder.parents[2]


def compile_test(source, dest):
    overlay = dest.with_suffix('.json')
    overlay.write_text(json.dumps({'Replace': {
        str(source / 'internal/core/p1_metrics_test.go'): str(folder / 'metrics_test.go.txt')
    }}))
    subprocess.run(['go', 'test', '-c', '-overlay=' + str(overlay), '-o', dest, './internal/core'],
                   cwd=source, check=True)


def cpu_ms():
    r = resource.getrusage(resource.RUSAGE_CHILDREN)
    return (r.ru_utime + r.ru_stime) * 1000


def measure(exe, source, mode):
    start = cpu_ms()
    text = subprocess.check_output([exe, '-test.short', '-test.run=^TestP1PosterMetrics$', '-test.v'],
                                   env=dict(os.environ, P1_CASE=mode), cwd=source / 'internal/core', text=True)
    cpu = cpu_ms() - start
    fields = next(line.split('MEASURE ')[1] for line in text.splitlines() if 'MEASURE ' in line)
    print(exe.name, mode, 'cpu_ms=%.2f' % cpu, fields)
    for line in text.splitlines():
        if 'twoPasses ' in line or 'demand hits=' in line:
            print(line.split(': ', 1)[1])
    return [cpu] + [float(n) for n in re.findall(r'=([\d.]+)', fields)]


with tempfile.TemporaryDirectory() as tmp:
    tmp = Path(tmp).resolve()
    baseline = tmp / 'before'
    baseline.mkdir()
    with (tmp / 'before.tar').open('wb') as out:
        subprocess.run(['git', 'archive', 'f508d022'], stdout=out, check=True, cwd=root)
    subprocess.run(['tar', '-xf', tmp / 'before.tar', '-C', baseline], check=True)
    pairs = [(tmp / 'baseline.test', baseline), (tmp / 'current.test', root)]
    for pair in pairs:
        compile_test(pair[1], pair[0])
    for mode in ('quota', 'hot'):
        data = {exe: [] for exe, _ in pairs}
        for i in range(7):
            for exe, source in (pairs if i % 2 == 0 else pairs[::-1]):
                data[exe].append(measure(exe, source, mode))
        for exe, samples in data.items():
            print('MEDIAN', mode, exe.name, *[round(statistics.median(col), 2) for col in zip(*samples)])
