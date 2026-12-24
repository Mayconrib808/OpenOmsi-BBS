"""Serve synthetic packages locally, without using an account or touching the live release."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import time
from urllib.request import ProxyHandler, Request, build_opener

with tempfile.TemporaryDirectory() as folder:
    root = Path(folder)
    for name in ('worker-assets.mjs', 'wrangler.jsonc'):
        shutil.copyfile(Path(__file__).with_name(name), root / name)
    assets = root / 'assets' / 'packages'
    assets.mkdir(parents=True)
    data = os.urandom(2 * 1024**2 + 311)
    key = hashlib.sha256(data).hexdigest()
    for ext in ['bin', 'exe']:
        (assets / (key + '.' + ext)).write_bytes(data)
    sizes = {p.name: p.stat().st_size for p in assets.iterdir()}
    (root / 'package-sizes.mjs').write_text('export default ' + json.dumps(sizes) + ';')
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        port = sock.getsockname()[1]
    url = f'http://127.0.0.1:{port}'
    cli = build_opener(ProxyHandler({}))
    env = dict(PATH=os.environ['PATH'], HOME=folder, CI='true', WRANGLER_SEND_METRICS='false')
    proc = subprocess.Popen(['wrangler', 'dev', '--local', '--ip', '127.0.0.1', '--port', str(port)], cwd=folder, env=env)
    try:
        for attempt in range(60):
            try:
                with cli.open(url + '/health', timeout=2) as r:
                    if r.status == 200:
                        break
            except OSError:
                if proc.poll() is not None:
                    raise
            time.sleep(0.5)
        else:
            raise RuntimeError('Worker did not start')
        for ext in ['bin', 'exe']:
            target = url + '/packages/' + key + '.' + ext
            with cli.open(target, timeout=8) as r:
                assert r.status == 200 and r.read() == data
            for offset in [1, 65535, len(data) - 8192, len(data) - 1]:
                req = Request(target, headers={'Range': f'bytes={offset}-', 'Accept-Encoding': 'identity'})
                with cli.open(req, timeout=8) as r:
                    assert r.status == 206, (r.status, dict(r.headers))
                    assert r.headers['Content-Range'] == f'bytes {offset}-{len(data)-1}/{len(data)}'
                    assert 'immutable' in r.headers['Cache-Control']
                    assert r.read() == data[offset:]
            print('Full and resumed downloads verified for', ext)
    finally:
        proc.terminate()
        proc.wait(timeout=10)
