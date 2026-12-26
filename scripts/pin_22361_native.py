"""Bind the candidate to the exact, successful native artifact chosen by CI."""
import hashlib
import json
from pathlib import Path
import re
import tarfile

ROOT = Path(__file__).resolve().parent.parent
pin = ROOT / 'build-support/release22361/candidate.json'
p = json.loads(pin.read_text(encoding='utf-8'))
def sha(path):
    with path.open('rb') as f:
        return hashlib.file_digest(f, 'sha256').hexdigest()
native = ROOT/'native'
game = native/'openomsi.exe'
probe = native/'bbs_gateway_check.exe'
cli = ROOT/'launcher-cli/openomsi-launcher.exe'
for path in (game, probe, native/'steam_api64.dll',cli):
    with path.open('rb') as f:
        assert f.read(2) == b'MZ', path
assert 1 << 20 < game.stat().st_size < 256 << 20
with tarfile.open(native/'openomsi-source.tar.gz','r:gz') as archive:
    engine=json.load(archive.extractfile('ENGINE_BASE.json'))
    assert engine['version']=='0.3.64' and engine['protocol']==20
    assert engine['upstream_commit']=='4bddcf56df08bd199c616ae46aaee86933abdfba'
p.update(native_game_sha256=sha(game),native_game_size=game.stat().st_size,
         native_probe_sha256=sha(probe),steam_sha256=sha(native/'steam_api64.dll'),
         native_source_sha256=sha(native/'openomsi-source.tar.gz'),
         cli_sha256=sha(cli),cli_size=cli.stat().st_size)
p['native_source_tree']=(native/'source-tree.txt').read_text().strip()
assert re.fullmatch('[0-9a-f]{40}',p['native_source_tree'])
pin.write_text(json.dumps(p,indent=2)+'\n',encoding='utf-8')
compat=ROOT/'source/openomsi_compatibility.go'
text=compat.read_text(encoding='utf-8')
assert text.count('const p20GameSHA256 = ""')==1 and text.count('const p20GameSize int64 = 0')==1
text=text.replace('const p20GameSHA256 = ""','const p20GameSHA256 = "'+p['native_game_sha256']+'"').replace(
    'const p20GameSize int64 = 0','const p20GameSize int64 = '+str(p['native_game_size']))
compat.write_text(text,encoding='utf-8')
