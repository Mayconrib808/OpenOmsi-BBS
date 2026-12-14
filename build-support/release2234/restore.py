"""Restore immutable Bridge 2.x files from their existing content-addressed URLs."""
from concurrent.futures import ThreadPoolExecutor, as_completed
from hashlib import sha256
from pathlib import Path
import json, re, shutil, subprocess, sys

ORIGIN = 'https://openomsi-bbs-updates.maycongamesmaximo.workers.dev'
PACKAGES = Path('distribution/assets/packages')
HISTORY = json.loads(Path(__file__).with_name('history.json').read_text())
assert len(HISTORY) == 56
assets = {}

def include(h, ext, size):
    assert re.fullmatch('[0-9a-f]{64}', h) and 0 < size <= 25 * 1024**2
    assert assets.setdefault(h + ext, size) == size

for record in HISTORY:
    include(record['installer'], '.exe', record['size'])
    assert 1 <= len(record['parts']) <= 32
    for digest, length in record['parts']:
        include(digest, '.bin', length)
assert len(assets) == 676

def download(name):
    target = PACKAGES / name
    if not target.exists():
        temp = target.with_suffix('.download')
        subprocess.run(['curl','--fail','--silent','--show-error','--retry','4','--retry-all-errors',
                        '--max-time','150','--max-filesize',str(assets[name]),'-o',str(temp),
                        ORIGIN + '/packages/' + name],check=True)
        temp.replace(target)
    assert target.stat().st_size == assets[name], name
    assert sha256(target.read_bytes()).hexdigest() == target.stem, name

def restore():
    PACKAGES.mkdir(parents=True,exist_ok=True)
    available = shutil.disk_usage(PACKAGES).free
    missing = sum(size for name,size in assets.items() if not (PACKAGES/name).exists())
    print('Bytes available / required:',available,missing,flush=True)
    assert available >= missing + (900 << 20)
    with ThreadPoolExecutor(max_workers=6) as pool:
        for index, job in enumerate(as_completed([pool.submit(download,n) for n in assets]),1):
            job.result()
            if index % 50 == 0:
                print('Verified assets',index,flush=True)
    for record in HISTORY:
        combined = sha256()
        exe = (PACKAGES / (record['installer'] + '.exe')).read_bytes()
        for h, _ in record['parts']:
            assert h.encode() in exe
            combined.update((PACKAGES / (h + '.bin')).read_bytes())
        actual = combined.hexdigest()
        # Older receipts omitted the ZIP digest. Every verified installer
        # binds it in the embedded Coop distribution alongside the part IDs.
        assert actual.encode() in exe, record['version']
        if record['archive']:
            assert actual == record['archive'], record['version']
    print('Verified all 56 prior installers and 620 distinct Coop parts.')

if __name__ == '__main__':
    if sys.argv[1:] == ['--check-index']:
        print(len(assets), sum(assets.values()))
    else:
        restore()
