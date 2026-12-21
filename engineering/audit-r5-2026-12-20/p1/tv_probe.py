"""Supplemental TV-profile smoke test. Leaves the original core test suite untouched.

Compile the production files selected by the TV build tags, the five P1 tests,
and exactly their existing fixture declarations in a temporary sibling package.
Run the regular suites separately; this does not test other providers.
"""
import json
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

root = Path(__file__).resolve().parents[3]
core = root / 'internal/core'
tags = 'coreheadless,tvcore'
package = json.loads(subprocess.check_output(
    ['go', 'list', '-json', '-tags', tags, './internal/core'], cwd=root, text=True))

helpers = {
    'core_test.go': ['func startCore('],
    'image_ssrf_test.go': ['func fakeImageDNS('],
    'catalog_test.go': ['func catalogEnv('],
    'mode_adapters_test.go': ['func swap['],
    'thumbnail_test.go': ['type thumbnailSource struct', 'func (a *thumbnailSource) Image(',
                          'func sampleThumb(', 'type repairSource struct', 'func (s *repairSource) freshCover('],
}
fixtures = ['''package core
import ("bytes"; "context"; "image"; "image/jpeg"; "net/netip"; "strings"; "sync/atomic"; "testing")
''']
for filename, declarations in helpers.items():
    src = (core / filename).read_text()
    for declaration in declarations:
        block = re.search('^' + re.escape(declaration) + r'.*?^\}', src, flags=re.M | re.S)
        if block is None:
            raise RuntimeError(f'Fixture changed: {filename} {declaration}')
        fixtures.append(block[0])

with tempfile.TemporaryDirectory(prefix='p1tv-', dir=root / 'internal') as tmp:
    dest = Path(tmp)
    for field in ['GoFiles', 'CgoFiles', 'EmbedFiles']:
        for name in package.get(field, []):
            (dest / name).parent.mkdir(exist_ok=True, parents=True)
            shutil.copyfile(core / name, dest / name)
    for name in ('poster_priority_test.go', 'image_test_helpers_test.go'):
        shutil.copyfile(core / name, dest / name)
    (dest / 'fixtures_test.go').write_text('\n'.join(fixtures) + '\n')
    print('TV Go files:', len(package['GoFiles']), 'tags:', tags, flush=True)
    subprocess.run(['go', 'test', '-short', '-race', '-count=3', '-tags', tags, '-v', '.'],
                   cwd=dest, check=True)
