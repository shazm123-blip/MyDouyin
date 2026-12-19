"""Run from the repository root. Instrument socket totals only in a disposable Go test build."""
import json
from pathlib import Path
import subprocess
import tempfile

root = Path.cwd()
here = Path(__file__).resolve().parent
with tempfile.TemporaryDirectory() as tmp:
    work = Path(tmp)
    proxy = root / 'internal/netproxy/proxy.go'
    source = proxy.read_text()
    dial = 'DialContext: (&net.Dialer{'
    assert source.count(dial) == 1 and source.count('}).DialContext,') == 1
    (work / 'proxy.go').write_text(source.replace(dial, 'DialContext: CountDial((&net.Dialer{')
                                   .replace('}).DialContext,', '}).DialContext),'))
    bili = root / 'internal/bili/client.go'
    source = bili.read_text()
    assert source.count(dial) == 1 and source.count('}).DialContext,') == 1
    (work / 'bili.go').write_text(source.replace(dial, 'DialContext: netproxy.CountDial((&net.Dialer{')
                                  .replace('}).DialContext,', '}).DialContext),'))
    overlay = {
        str(bili): str(work / 'bili.go'),
        str(proxy): str(work / 'proxy.go'),
        str(root / 'internal/netproxy/traffic.go'): str(here / 'traffic.go.in'),
        str(root / 'internal/core/traffic_test.go'): str(here / 'traffic_test.go.in'),
    }
    path = work / 'overlay.json'
    path.write_text(json.dumps({'Replace': overlay}))
    subprocess.run(['go', 'test', '-overlay', str(path), '-v', '-count=1', '-timeout=4m',
                    '-run', '^TestWarmupTraffic$', './internal/core'], check=True)
