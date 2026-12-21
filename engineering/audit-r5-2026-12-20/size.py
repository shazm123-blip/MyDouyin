"""Compare TV native library sizes with the update implementation stubbed, outside the app."""
from pathlib import Path
import json
import os
import subprocess
import tempfile
import zlib

root = Path(__file__).resolve().parents[2]
core = root / 'internal/core'
script = root / 'scripts/build-android-tv-core.sh'


def deflated(data):
    enc = zlib.compressobj(6, zlib.DEFLATED, -15)
    return len(enc.compress(data) + enc.flush())


with tempfile.TemporaryDirectory() as tmp:
    tmp = Path(tmp)
    stub = (core/'update_applecore_stub.go').read_text()
    update = tmp/'smaller.go'
    update.write_text(stub[stub.index('package core'):stub.index('// DiagnosticsSnapshot')]
                      + stub[stub.index('func (c *Core) checkUpdate'):stub.index('func (c *Core) putDiagnosticsSnapshot')])
    overlay = tmp/'size.json'
    overlay.write_text(json.dumps({'Replace': {str(core/'update.go'): str(update)}}))
    # Pass the second mapping through a temporary go wrapper to preserve the
    # repository's runtime overlay for 32-bit TV devices.
    wrapper = tmp/'go-wrapper'
    wrapper.write_text("""#!/usr/bin/env python3
import json,os,sys,pathlib
args=sys.argv[1:]
if args[0]=='build':
    overlay=pathlib.Path(os.environ['SIZE_MAPPING'])
    mapping=json.loads(overlay.read_text())
    for i,arg in enumerate(args):
        if arg == '-overlay' or arg.startswith('-overlay='):
            src=args[i+1] if arg == '-overlay' else arg.split('=',1)[1]
            mapping['Replace'].update(json.loads(pathlib.Path(src).read_text())['Replace'])
            combined=overlay.with_name('merged.json')
            combined.write_text(json.dumps(mapping))
            args[i:i+(2 if arg == '-overlay' else 1)]=['-overlay='+str(combined)]
            break
    else:
        args.insert(1,'-overlay='+str(overlay))
os.execvp('go',['go']+args)
""")
    wrapper.chmod(0o700)
    for name in ('original','experiment'):
        env = os.environ.copy()
        if name == 'experiment':
            env.update(GO=str(wrapper), SIZE_MAPPING=str(overlay))
        subprocess.run(['bash', script, '--no-copy','--out', tmp/name], env=env, cwd=root, check=True)
    for abi in ('arm64-v8a','armeabi-v7a'):
        lib = Path(abi)/'libmydouyin_core.so'
        orig, trial = [(tmp/name/lib).read_bytes() for name in ('original','experiment')]
        print(abi,'original',len(orig),'trial',len(trial),'raw saved',len(orig)-len(trial),
              'deflate6 saved',deflated(orig)-deflated(trial))
        if orig == trial:
            raise RuntimeError('trial did not change the binary')
