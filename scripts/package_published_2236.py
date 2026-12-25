"""Create a full extractable ZIP using only files from the published 2.2.3.6 build."""
import argparse
import hashlib
import io
import json
from pathlib import Path, PurePosixPath
import shutil
import struct
import subprocess
import zipfile

ROOT = Path(__file__).resolve().parents[1]
RELEASE = ROOT / 'build-support' / 'release2236'
PREFIX = 'Bridge-2.2.3.6/'
ZIPNAME = 'OpenOmsi-BBS-2.2.3.6.zip'
COMPONENTS = {
    'Setup.exe', 'HostAgent.exe', 'CompanyHost.exe',
    'PeDePeAdapter/openomsi.exe', 'app/OpenOMSI_BCS_Bridge.exe',
    'app/compat/Omsi.exe', 'app/compat/omsi-plugin-host32.exe',
}

def digest(data):
    return hashlib.sha256(data).hexdigest()

def stream_hash(stream):
    h = hashlib.sha256()
    while data := stream.read(1024 * 1024):
        h.update(data)
    return h.hexdigest()

def file_hash(path):
    with path.open('rb') as f:
        return stream_hash(f)

def read_json(path):
    return json.loads(path.read_text(encoding='utf-8-sig'))

def safe_name(name):
    p = PurePosixPath(name)
    return (not p.is_absolute() and p.as_posix() == name and
            all(part not in ('', '.', '..') and '\\' not in part and ':' not in part
                for part in p.parts))

def embedded_payload(data):
    """Read the existing embedded archive. Never modify an executable."""
    pos = 0
    while (pos := data.find(b'PK\x05\x06', pos)) >= 0:
        try:
            _, _, _, _, _, size, offset, comment = struct.unpack_from('<4s4H2IH', data, pos)
            start = pos - size - offset
            if start >= 0 and data[start:start + 4] == b'PK\x03\x04':
                with zipfile.ZipFile(io.BytesIO(data[start:pos + 22 + comment])) as z:
                    if len(z.namelist()) == 7 and set(z.namelist()) == COMPONENTS:
                        return {name: z.read(name) for name in COMPONENTS}
        except (ValueError, struct.error, zipfile.BadZipFile):
            pass
        pos += 4
    raise ValueError('Exact embedded Bridge payload not found')

def package(approved, out, extracted):
    info = read_json(RELEASE / 'publication.json')
    for name, expected in info['evidence_files_sha256'].items():
        assert file_hash(approved / name) == expected, name
    report = read_json(approved / 'build-report.json')
    spec = read_json(approved / 'coop-spec.json')
    assert info['version'] == report['version'] == '2.2.3.6'
    assert report['source_commit'] == info['candidate_commit']
    assert spec['prefix'] == PREFIX and len(spec['files']) == 372
    assert len(spec['parts']) == 35 and spec['sha256'] == info['coop_archive_sha256']
    installer = (approved / 'Atualizar-Bridge.exe').read_bytes()
    assert len(installer) == info['installer_size'] and digest(installer) == info['installer_sha256']
    payload = embedded_payload(installer)
    assert {k: digest(v) for k, v in payload.items()} == report['components_sha256']
    assert digest(payload['Setup.exe']) == info['setup_sha256']
    assert set(payload).isdisjoint(spec['files'])
    managed = dict(spec['files'], **report['components_sha256'])
    assert len(managed) == 379 and all(safe_name(n) for n in managed)
    assert len({n.casefold() for n in managed}) == len(managed)
    out.mkdir(parents=True, exist_ok=False)
    target = out / ZIPNAME
    with target.open('wb') as f:
        for part in spec['parts']:
            p = approved / 'coop-assets' / (part['sha256'] + '.bin')
            assert p.stat().st_size == part['size'] and file_hash(p) == part['sha256']
            with p.open('rb') as src:
                shutil.copyfileobj(src, f, 1024 * 1024)
    assert target.stat().st_size == spec['size'] and file_hash(target) == spec['sha256']
    extras = {
        'docs/SHA256.txt': ('# Automatic Bridge update\n' +
            ''.join(f'{managed[n]}  {n}\n' for n in sorted(managed))).encode(),
        'docs/PATCH-PLAYER-SHA256.txt': ('# Automatic Bridge update\n' +
            ''.join(f'{managed[n]}  {n}\n' for n in sorted(payload))).encode(),
        'docs/CHANGELOG-2.2.3.6.md': (ROOT / 'docs/releases/2.2.3.6.md').read_bytes(),
        'LEIA-ME-2.2.3.6.txt': (
            'OpenOmsi BBS - 2.2.3.6\n\n'
            '1. Clique com o botão direito no ZIP e selecione Extrair tudo.\n'
            '2. Abra a pasta extraída Bridge-2.2.3.6.\n'
            '3. Execute Setup.exe nessa pasta. Não execute dentro do ZIP.\n'
            '4. Informe a instalação do OMSI 2 e configure o Bridge.\n'
            'Use Buscar atualizações para receber as próximas versões.\n'
            'O envio de diagnósticos é opcional e vem desativado.\n\n'
            'English: Extract the entire ZIP into a folder before running Setup.exe.\n'
            'Do not run Setup.exe directly from an archive manager.\n'
        ).encode('utf-8-sig'),
    }
    assert set(extras).isdisjoint(managed)
    with zipfile.ZipFile(target, 'a', compression=zipfile.ZIP_DEFLATED, compresslevel=6) as z:
        assert len(z.namelist()) == len(spec['files'])
        assert set(z.namelist()) == {PREFIX+n for n in spec['files']}
        for name, data in sorted({**payload, **extras}.items()):
            entry = zipfile.ZipInfo(PREFIX + name, date_time=(2026, 12, 24, 0, 0, 0))
            entry.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(entry, data, compresslevel=6)
    expected = {PREFIX+n: sha for n, sha in managed.items()}
    expected.update({PREFIX+n: digest(v) for n, v in extras.items()})
    with zipfile.ZipFile(target) as z:
        assert len(z.namelist()) == len(expected) and set(z.namelist()) == set(expected)
        for name, sha in expected.items():
            assert safe_name(name)
            with z.open(name) as f:
                assert stream_hash(f) == sha, name
        # All names, bytes and CRCs have been verified before extracting.
        z.extractall(extracted)
    root = extracted / PREFIX
    setup = root / 'Setup.exe'
    assert file_hash(setup) == info['setup_sha256']
    subprocess.run([str(setup.resolve()), '--verify-activation'], cwd=root, check=True, timeout=120)
    subprocess.run([__import__('sys').executable, str(ROOT / 'scripts/test_2236_extraction.py'),
                    str(setup.resolve())], check=True, timeout=150)
    sha = file_hash(target)
    (out / (ZIPNAME + '.sha256')).write_text(f'{sha}  {ZIPNAME}\n', encoding='ascii')
    print(f'ZIP VERIFIED: {target.stat().st_size} bytes, {len(expected)} entries, SHA256 {sha}', flush=True)

if __name__ == '__main__':
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('approved', type=Path)
    p.add_argument('output', type=Path)
    p.add_argument('extracted', type=Path)
    a = p.parse_args()
    package(a.approved.resolve(), a.output.resolve(), a.extracted.resolve())
