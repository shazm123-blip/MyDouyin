"""Alternate real pre-P2 and working-copy Go binaries. No source replacements."""
from pathlib import Path
import argparse
import json
import re
import resource
import statistics
import subprocess
import tempfile

folder = Path(__file__).resolve().parent
root = folder.parents[2]
options = argparse.ArgumentParser()
options.add_argument('--baseline', type=Path, default=root / 'build.noindex/p2-r5/before')
options.add_argument('--rounds', type=int, default=7)
options.add_argument('--iterations', type=int, default=200, help='Operations per benchmark process')
options.add_argument('--tv-only', action='store_true', help='Repeat only the two TVBox CPU benchmarks')
args = options.parse_args()


def compile_test(tree, path):
    core = tree / 'internal/core'
    mapping = {str(core / 'r5_probe_test.go'): str(folder.parent / 'probe_test.go.txt'),
               str(core / 'p2_metrics_test.go'): str(folder / 'metrics_test.go.txt')}
    overlay = path.with_suffix('.json')
    overlay.write_text(json.dumps({'Replace': mapping}))
    subprocess.run(['go', 'test', '-c', '-overlay=' + str(overlay), '-o', path, './internal/core'],
                   cwd=tree, check=True)
    return (path, core)


def cpu():
    usage = resource.getrusage(resource.RUSAGE_CHILDREN)
    return (usage.ru_utime + usage.ru_stime) * 1000


def measure(config, name):
    exe, cwd = config
    if name.startswith('Benchmark'):
        command = ['-test.run=^$', '-test.bench=^' + name + '$', '-test.benchmem', f'-test.benchtime={args.iterations}x']
    else:
        command = ['-test.v', '-test.run=^' + name + '$']
    start = cpu()
    out = subprocess.check_output([exe, '-test.short', *command], text=True, cwd=cwd)
    cost = cpu() - start
    if name.startswith('Benchmark'):
        row = next(line for line in out.splitlines() if line.startswith('BenchmarkR5'))
        result = {unit: float(value) for value, unit in re.findall(r'([0-9.]+) (\w+/op)', row)}
        if 'ns/op' not in result or 'B/op' not in result:
            raise ValueError(row)
        result['cpu_ms'] = cost
    elif name.startswith('TestP2Tier'):
        row = next(line for line in out.splitlines() if 'TIER ' in line)
        result = {key: float(v) for key, v in re.findall(r'(\w+)=([0-9.]+)', row)}
        print(exe.name, name, next(line.split('DETAIL ')[1] for line in out.splitlines() if 'DETAIL ' in line))
    else:
        rows = [line.split(': ', 1)[-1] for line in out.splitlines() if 'freshDisplay=' in line]
        if len(rows) != 3:
            raise ValueError(out)
        for row in rows:
            print(exe.name, name, row)
        return
    print(exe.name, name, ' '.join(f'{k}={v:.3f}' for k, v in result.items()), flush=True)
    return result


if args.rounds < 1 or args.iterations < 1 or not (args.baseline / 'internal/core/catalog.go').is_file():
    options.error('Pass --baseline <checkout>, positive --rounds and positive --iterations')
print(subprocess.check_output(['go', 'version'], text=True).strip(), 'rounds', args.rounds, 'iterations', args.iterations)
with tempfile.TemporaryDirectory() as tmp:
    work = Path(tmp).resolve()
    runs = [compile_test(args.baseline.resolve(), work / 'before.test'), compile_test(root, work / 'after.test')]
    cases = ['BenchmarkR5TV/advance=true', 'BenchmarkR5TV/advance=false']
    if not args.tv_only:
        for config in runs:
            measure(config, 'TestR5Trace')
        cases += ['BenchmarkR5Full/pack=true', 'TestP2Tier/distinct', 'TestP2Tier/same',
                  'TestP2Tier/overlap95', 'TestP2Tier/distinct32']
    for case in cases:
        pairs = {config: [] for config in runs}
        for i in range(args.rounds):
            for config in (runs if i % 2 == 0 else runs[::-1]):
                pairs[config].append(measure(config, case))
        for config, group in pairs.items():
            print('MEDIAN', config[0].name, case, ' '.join(
                f'{k}={statistics.median(row[k] for row in group):.3f}' for k in group[0]))
