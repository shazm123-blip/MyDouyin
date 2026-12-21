"""Run only the P2 regressions with the TV production files and catalog fixture.

Some unrelated, non-TV test files reference providers absent from tvcore.
This separate smoke test preserves the original unit suite and its result.
"""
import json
from pathlib import Path
import shutil
import subprocess
import tempfile

root = Path(__file__).resolve().parents[3]
core = root / 'internal/core'
tags = 'coreheadless,tvcore'
package = json.loads(subprocess.check_output(
    ['go', 'list', '-json', '-tags', tags, './internal/core'], cwd=root, text=True))
source = (core / 'catalog_test.go').read_text()
fixtures = '''package core
import ("context"; "fmt"; "sync/atomic"; "testing")
''' + source[source.index('type catalogFixture struct'):source.index('func TestCatalogSessionAndRestart')]
scratch = root / 'build.noindex'
scratch.mkdir(exist_ok=True)
with tempfile.TemporaryDirectory(prefix='p2tv-', dir=scratch) as tmp:
    dest = Path(tmp)
    for field in ['GoFiles', 'CgoFiles', 'EmbedFiles']:
        for name in package.get(field, []):
            (dest / name).parent.mkdir(exist_ok=True, parents=True)
            shutil.copyfile(core / name, dest / name)
    for name in ['catalog_tiers_test.go', 'catalog_tv_publication_test.go']:
        shutil.copyfile(core / name, dest / name)
    (dest / 'fixture_test.go').write_text(fixtures)
    print('TV files:', len(package['GoFiles']), 'tags:', tags, flush=True)
    subprocess.run(['go', 'test', '-short', '-race', '-count=3', '-tags', tags, '-v', '.'],
                   cwd=dest, check=True)
