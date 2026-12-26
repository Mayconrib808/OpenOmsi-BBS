"""Validate and assemble 2.2.3.6.1 over the actual published 2.2.3.6 package."""
import sys
import re
from build_2234 import (Path, argparse, json, os, shutil, subprocess, tempfile, zipfile,
                        build, build_bridge_update, setup_resources, embedded_payload, EXPECTED,
                        ROOT, SRC, ORIGIN, COOP, sha, file_sha, js, run, write_distribution)

VERSION = '2.2.3.6.1'
NATIVE = '0.3.64-coop.20-candidate'
SEQUENCE = 2026122501
BASE_SHA = 'e13d7c3c6c9a4e8b8586ab68b74a00e6cf4cbcf138365fd3e28ab4fecd02b507'
BASE_COOP = '8d883326232c040016b6f679bce8d3816c3c3b2215f79ffaa316f6e7a2cf227e'
OLD_GAME = '35f00b80cee0e85d77db8b8d977299cda113753499ef42b9253f19dd29368fff'
UPSTREAM='4bddcf56df08bd199c616ae46aaee86933abdfba'
LAUNCHER = js(ROOT/'build-support/release22361/launcher.json')
PIN = js(ROOT/'build-support/release22361/candidate.json')  # exact successful builds, supplied after native verification


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--approved', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--native-run', type=int, required=True)
    parser.add_argument('--native-commit', required=True)
    parser.add_argument('--game-sha256', required=True)
    parser.add_argument('--launcher-sha256', required=True)
    parser.add_argument('--launcher-commit', required=True)
    parser.add_argument('--launcher-run', type=int, required=True)
    args = parser.parse_args()
    RUN, COMMIT, GAME = args.native_run, args.native_commit, args.game_sha256
    approved, out = args.approved.resolve(), args.output.resolve()
    out.mkdir(parents=True, exist_ok=False)
    (out/'candidate.json').write_text(json.dumps(PIN,indent=2)+'\n',encoding='utf-8')
    assert build.VERSION == VERSION
    assert subprocess.check_output(['go', 'version'], text=True).split()[2] == 'go1.23.2'
    origin = os.environ.get('OPENOMSI_SUPPORT_ORIGIN', '')
    assert origin == 'https://openomsi-bbs-central.maycongamesmaximo.workers.dev', 'Unverified or missing support destination'
    if origin and not re.fullmatch(r'https://(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?[.])+[a-z]{2,63}', origin):
        raise ValueError('Use an HTTPS hostname without credentials, port, path or query')
    support_flag = ' -X=main.supportOrigin=' + origin if origin else ''
    assert RUN == PIN['native_run_id'] and COMMIT == PIN['native_source_commit']
    assert args.launcher_run == PIN['launcher_run_id'] and args.launcher_commit == PIN['launcher_source_commit']
    assert all(PIN[k] == v for k,v in LAUNCHER.items())
    assert file_sha(ROOT/'build-support/release22361/launcher-settings-contract.txt') == LAUNCHER['settings_contract_sha256']
    assert file_sha(approved / 'build-report.json') == 'ed92ac6db2b64a24210a34535cb292f7f0ed51a86cc955c9ae3df6a9eef4d357'
    assert file_sha(approved / 'coop-spec.json') == '1562411be9715eef15a70162f2632a74ecd0b239fb64374123aae77de3e281c5'
    old, spec = js(approved / 'build-report.json'), js(approved / 'coop-spec.json')
    installer = (approved / 'Atualizar-Bridge.exe').read_bytes()
    assert old['version'] == '2.2.3.6' and old['sequence'] == 2026122401
    assert sha(installer) == old['updater_sha256'] == BASE_SHA
    assert spec['sha256'] == old['coop_archive_sha256'] == BASE_COOP
    payload = embedded_payload(installer)
    assert set(payload) == set(EXPECTED)
    assert all(sha(contents) == old['components_sha256'][name] for name, contents in payload.items())
    archive = out / 'approved-coop.zip'
    with archive.open('wb') as output:
        for part in spec['parts']:
            data = (approved / 'coop-assets' / (part['sha256'] + '.bin')).read_bytes()
            assert len(data) == part['size'] and sha(data) == part['sha256']
            output.write(data)
    assert archive.stat().st_size == spec['size'] and file_sha(archive) == BASE_COOP
    runtime = out / 'runtime'
    with zipfile.ZipFile(archive) as bundle:
        assert set(bundle.namelist()) == {spec['prefix'] + name for name in spec['files']}
        for name, digest in spec['files'].items():
            dest = (runtime / name).resolve()
            assert dest.is_relative_to(runtime) and not Path(name).is_absolute()
            dest.parent.mkdir(parents=True, exist_ok=True)
            with bundle.open(spec['prefix'] + name) as source, dest.open('wb') as target:
                shutil.copyfileobj(source, target, 1 << 20)
            assert file_sha(dest) == digest, name
    archive.unlink()
    for name, data in payload.items():
        target = runtime / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)


    p18 = runtime / 'app/server-dinamico-p18'
    server = runtime / 'app/server-dinamico-p20/openomsi.exe'
    assert file_sha(p18/'openomsi.exe') == file_sha(runtime / COOP / 'programa/openomsi.exe') == OLD_GAME
    native = ROOT / 'native'
    source = native / 'openomsi-source.tar.gz'
    assert file_sha(source) == PIN['native_source_sha256']
    assert file_sha(native / 'openomsi.exe') == GAME == PIN['native_game_sha256']
    assert (native / 'openomsi.exe').stat().st_size == PIN['native_game_size']
    assert file_sha(native / 'bbs_gateway_check.exe') == PIN['native_probe_sha256']
    assert GAME != OLD_GAME
    import tarfile
    with tarfile.open(source,'r:gz') as src:
        engine=json.load(src.extractfile('ENGINE_BASE.json'))
        assert engine['version']=='0.3.64' and engine['upstream_commit']==UPSTREAM and engine['protocol']==20
    changed, removed = set(), set()
    launcher = ROOT / 'launcher-candidate/openomsi-launcher-app.exe'
    assert file_sha(launcher) == args.launcher_sha256 == PIN['launcher_sha256']
    assert launcher.stat().st_size == PIN['launcher_size']
    launcher_path = COOP + '/programa/openomsi-launcher-app.exe'
    assert file_sha(runtime / launcher_path) == old['desktop_launcher_sha256']
    assert file_sha(launcher) != file_sha(runtime / launcher_path)
    shutil.copyfile(launcher, runtime / launcher_path)
    changed.add(launcher_path)
    cli = ROOT/'launcher-cli/openomsi-launcher.exe'
    cli_path = COOP+'/programa/openomsi-launcher.exe'
    assert file_sha(cli)==PIN['cli_sha256'] and cli.stat().st_size==PIN['cli_size']
    assert file_sha(cli)!=file_sha(runtime/cli_path)
    shutil.copyfile(cli,runtime/cli_path)
    changed.add(cli_path)
    shutil.copytree(p18, server.parent)
    for base in (COOP + '/programa/', 'app/server-dinamico-p20/'):
        # The official Redistributable may change in upstream. Pin the actual
        # source-tested DLL, while leaving every historical copy untouched.
        assert file_sha(native / 'steam_api64.dll') == PIN['steam_sha256']
        shutil.copyfile(native / 'steam_api64.dll', runtime / base / 'steam_api64.dll')
        shutil.copyfile(native / 'openomsi.exe', runtime / base / 'openomsi.exe')
        changed.update([base+'openomsi.exe',base+'steam_api64.dll'])
        voices = base + 'bcs-assets/PassengerVoices/pt-BR/'
        assert not (runtime / voices / 'ExitThanks_3.wav').exists()
        clips = js(runtime / voices / 'manifest.json')['clips']
        assert len(clips) == 7
        assert {x.name for x in (runtime / voices).glob('*.wav')} == {x['name'] for x in clips}
        for x in clips:
            assert file_sha(runtime / voices / x['name']) == x['sha256']
            assert file_sha(native/'pt-BR'/x['name']) == x['sha256']
    marker_path = server.parent / 'BBS-DYNAMIC-SERVER.json'
    marker = js(marker_path)
    marker.update(bridge_line=VERSION, source_commit=COMMIT, native_sha256=GAME,
                  openomsi_version='0.3.64', native_version=NATIVE, version=NATIVE, protocol=20,
                  upstream_commit=UPSTREAM)
    marker_path.write_text(json.dumps(marker, indent=2) + '\n')
    coop = runtime / COOP
    shutil.copyfile(source, coop / 'source/openomsi-2.2.3.4-source.tar.gz')
    contract_name=COOP+'/source/launcher-settings-contract.txt'
    shutil.copyfile(ROOT/'build-support/release22361/launcher-settings-contract.txt',runtime/contract_name)
    provenance = coop / 'source/SOURCE-2.2.3.4.json'
    meta = js(provenance)
    meta.update(bridge_version=VERSION, version=NATIVE, protocol=20, upstream_commit=UPSTREAM, source_commit=COMMIT, commit=COMMIT, run_id=RUN,
                native_sha256=GAME, source_sha256=file_sha(source), launcher_settings_contract_sha256=LAUNCHER['settings_contract_sha256'])
    provenance.write_text(json.dumps(meta, indent=2) + '\n')
    info_path = coop / 'source/BUILD-INFO.json'
    info = js(info_path)
    info.update(bridge_version=VERSION, version=NATIVE, protocol=20, upstream_commit=UPSTREAM, game_sha256=GAME, native_candidate_run=RUN,
                native_candidate_commit=COMMIT, native_build_commit=COMMIT, dynamic_p20_sha256=GAME, dynamic_p20_version=NATIVE, launcher_sha256=args.launcher_sha256, launcher_build_commit=args.launcher_commit, cli_sha256=PIN['cli_sha256'], cli_build_commit=PIN['cli_source_commit'])
    info_path.write_text(json.dumps(info, indent=2) + '\n')
    changes = coop / 'CHANGELOG-2.2.3.4.md'
    changes.write_bytes((ROOT / 'docs/releases/2.2.3.6.1.md').read_bytes() + b'\n' + changes.read_bytes())
    checksums = coop / 'SHA256.json'
    checksums.write_text(json.dumps({p.relative_to(coop).as_posix(): file_sha(p)
                                    for p in sorted(coop.rglob('*')) if p.is_file() and p != checksums}, indent=2) + '\n')
    changed.update(COOP + '/' + n for n in ('source/SOURCE-2.2.3.4.json', 'source/openomsi-2.2.3.4-source.tar.gz',
                   'source/BUILD-INFO.json', 'SHA256.json', 'CHANGELOG-2.2.3.4.md'))
    assert old['native_version'] == '0.3.60.1-coop.18-candidate' and old['protocol'] == 18
    env_native = dict(os.environ, GO111MODULE='off', CGO_ENABLED='0', GOTOOLCHAIN='local',
                      BRIDGE_VERIFY_P20=str(server), BRIDGE_P20_CHECK_BYTES=str(server),
                      OPENOMSI_GATEWAY_TEST_SERVER=str(server),
                      OPENOMSI_GATEWAY_TEST_PROTOCOL='20', OPENOMSI_GATEWAY_TEST_VERSION=NATIVE,
                      OPENOMSI_GATEWAY_TEST_P20_CLIENT=str(native/'bbs_gateway_check.exe'),
                      OPENOMSI_GATEWAY_TEST_MANAGED_PORTS='1',
                      OPENOMSI_GATEWAY_TEST_PYTHON=sys.executable)
    sources = [*build.TEST_COMMON, 'process_teststub_test.go', 'company_host_process_windows.go',
               'openomsi_probe_windows.go', *build.TEST_FILES]
    run(['go','test','-count=1','-timeout=5m','-v','-run=^Test(P20StartupContract|P20StartupWithoutExecutingGame|CompanyGatewayOfficialRuntime)$',
         *sources], cwd=SRC, env=env_native, timeout=360)
    # The isolated test copy must never be added to the distribution.
    for copy in server.parent.glob('OpenOmsi_BBS_Dedicated_*.exe'):
        assert file_sha(copy) == GAME
        copy.unlink()
    host_dir = runtime / 'app/hosts-p20'
    shutil.copytree(runtime / 'app/hosts-p18',host_dir)
    env_host = dict(os.environ, GOOS='windows', GOARCH='amd64', CGO_ENABLED='0',
                    GOTOOLCHAIN='local', GO111MODULE='off', GOEXPERIMENT='')
    host_hashes = {}
    for name in ('HostAgent.exe', 'CompanyHost.exe'):
        flags = '-s -w' + (' -H=windowsgui' if name == 'HostAgent.exe' else '')
        run(['go', 'build', '-trimpath', '-buildvcs=false', '-ldflags=' + flags,
             '-o', str(host_dir / name), *build.PROGRAMS[name]], cwd=SRC, env=env_host)
        host_hashes[name] = file_sha(host_dir / name)
    host_manifest = runtime / 'docs/HOST-PESSOAL-2.2.0.3.json'
    info = js(host_manifest)
    info['version'] = VERSION
    for item in list(info['files']):
        assert file_sha(runtime / item['path']) == item['sha256'], item['path']
        if item['path'].startswith(('app/hosts-p18/', 'app/server-dinamico-p18/')):
            newpath=item['path'].replace('-p18/','-p20/')
            if (runtime/newpath).is_file():
                info['files'].append(dict(item,path=newpath,sha256=file_sha(runtime/newpath)))
    host_manifest.write_text(json.dumps(info, indent=2) + '\n', encoding='utf-8')
    changed.add('docs/HOST-PESSOAL-2.2.0.3.json')
    new_names={p.relative_to(runtime).as_posix() for folder in (server.parent,host_dir)
               for p in folder.rglob('*') if p.is_file()}
    new_names.add(contract_name)
    assert not new_names & spec['files'].keys()
    files = {name:file_sha(runtime / name) for name in set(spec['files']) | new_names}
    actual_changed = {k for k,h in files.items() if k in spec['files'] and spec['files'][k] != h}
    assert not removed and not any(n.lower().endswith(('.wav', '.mp3', '.ogg')) for n in actual_changed)
    assert actual_changed <= changed, actual_changed - changed
    assert not any(n.startswith(('app/server-dinamico-','app/hosts-')) for n in actual_changed)
    changed = actual_changed
    prefix = 'Bridge-' + VERSION + '/'
    archive = out / 'coop.zip'
    with zipfile.ZipFile(archive, 'w', zipfile.ZIP_DEFLATED, compresslevel=6) as bundle:
        for name in sorted(files):
            bundle.write(runtime / name, prefix + name)
    assert archive.stat().st_size <= 768 << 20
    sizes = [(runtime / n).stat().st_size for n in files]
    assert max(sizes) <= 256 << 20 and sum(sizes) <= 2048 << 20, (max(sizes), sum(sizes))
    parts, partdir = [], out / 'coop-assets'
    partdir.mkdir()
    with archive.open('rb') as archive_stream:
        while data := archive_stream.read(16 << 20):
            digest = sha(data)
            (partdir / (digest + '.bin')).write_bytes(data)
            parts.append(dict(sha256=digest, size=len(data)))
    new_spec = dict(files=files, parts=parts, prefix=prefix, sha256=file_sha(archive), size=archive.stat().st_size)
    archive.unlink()
    (out / 'coop-spec.json').write_text(json.dumps(new_spec, indent=2) + '\n')
    write_distribution(new_spec)

    run(['python', str(ROOT / 'scripts/test_complete_host_ui.py'), str(host_dir), '--protocol', '20', '--large-inventory',
         '--server', str(server), '--report', str(out / 'native-p20-controls.json')])
    assert js(out / 'native-p20-controls.json')['status'] == 'passed'
    env = dict(os.environ, GOOS='windows', GOARCH='386', GO386='sse2', CGO_ENABLED='0', GO111MODULE='on', GOTOOLCHAIN='local', GOEXPERIMENT='')
    pinned = ['PeDePeAdapter/openomsi.exe', 'app/OpenOMSI_BCS_Bridge.exe', 'app/compat/Omsi.exe', 'app/compat/omsi-plugin-host32.exe']
    # Both real entry points use the same digest-verified compatibility logic.
    # Rebuild with the new known identity; preserve the two legacy compatibility
    # binaries byte-for-byte.
    adapters = pinned[:2]
    for name in adapters:
        flags = '-s -w' + support_flag + (' -H=windowsgui' if name == 'PeDePeAdapter/openomsi.exe' else '')
        run(['go', 'build', '-trimpath', '-buildvcs=false', '-ldflags=' + flags,
             '-o', str(runtime / name), *build.PROGRAMS[name]], cwd=SRC, env=dict(env, GO111MODULE='off'))
        payload[name] = (runtime / name).read_bytes()
    with tempfile.TemporaryDirectory(prefix='bbs-2234-') as folder:
        work = Path(folder)
        for name in build.PROGRAMS['Setup.exe']:
            shutil.copy2(SRC / name, work / name)
        shutil.copy2(SRC / 'setup_changelog_hotfix1_test.go', work / 'setup_changelog_hotfix1_test.go')
        (work / 'go.mod').write_text('module openomsi-bbs/setup\n\ngo 1.23.2\n')
        resources = setup_resources.prepare(work, SRC / 'resources')
        run(['go', 'test', '-count=1', '-run=Test2236ChangelogIncludesOnlyUnseenReleases', '.'],
            cwd=work, env=env, timeout=120)
        flags = '-s -w -H=windowsgui' + ' -X=main.bundledPluginHostSHA256=' + sha(payload['app/compat/omsi-plugin-host32.exe'])
        flags += support_flag
        flags += ' -X=main.activationPinnedRuntimeSHA256=' + ':'.join(sha(payload[n]) for n in pinned)
        flags += ' -X=main.bridgeUpdateOrigin=' + ORIGIN + ' -X=main.bridgeUpdateSequence=' + str(SEQUENCE)
        run(['go', 'build', '-trimpath', '-buildvcs=false', '-ldflags=' + flags, '-o', str(runtime / 'Setup.exe'), '.'], cwd=work, env=env)
        setup_resources.verify_executable(runtime / 'Setup.exe', resources)
    run([sys.executable, str(ROOT / 'scripts/test_2236_extraction.py'), str(runtime / 'Setup.exe')], timeout=120)
    run([str(runtime / 'Setup.exe'), '--verify-activation'], cwd=runtime, timeout=90)
    stale = runtime / 'docs/SHA256.txt'
    stale.write_text(old['components_sha256']['Setup.exe'] + '  Setup.exe\n' + ''.join(old['components_sha256'][n] + '  ' + n + '\n' for n in pinned))
    run([str(runtime / 'Setup.exe'), '--verify-activation'], cwd=runtime, timeout=90)
    stale.unlink()
    game_path = runtime / COOP / 'programa/openomsi.exe'
    with game_path.open('r+b') as stream:
        stream.seek(64); original = stream.read(1); stream.seek(64); stream.write(bytes([original[0] ^ 1]))
    assert subprocess.run([str(runtime / 'Setup.exe'), '--verify-activation'], cwd=runtime, timeout=90).returncode != 0
    with game_path.open('r+b') as stream:
        stream.seek(64); stream.write(original)
    for folder in (runtime / COOP / 'programa', server.parent):
        run([str(folder / 'openomsi.exe'), '--self-test'], cwd=folder, timeout=90)
    try:
        run([str(runtime / 'Setup.exe'), '--gui-smoke'], cwd=runtime,
            env=dict(os.environ, BRIDGE_SETUP_PREVIEWS=str(out / 'setup-previews')), timeout=120)
    finally:
        setup_log = runtime / 'app/setup-v1.1.3.log'
        if setup_log.exists():
            shutil.copyfile(setup_log, out / 'setup-smoke.log')
            print((out / 'setup-smoke.log').read_text(encoding='utf-8', errors='replace')[-4000:])
    payload['Setup.exe'] = (runtime / 'Setup.exe').read_bytes()
    embedded = SRC / 'bridge_update_payload.zip'
    assert not embedded.exists()
    try:
        with zipfile.ZipFile(embedded, 'w', zipfile.ZIP_DEFLATED, compresslevel=9) as bundle:
            for name, data in sorted(payload.items()):
                bundle.writestr(name, data)
        flags = '-s -w -H=windowsgui -X=main.bridgeUpdateOrigin=' + ORIGIN + ' -X=main.bridgeUpdateSequence=' + str(SEQUENCE)
        run(['go', 'build', '-trimpath', '-buildvcs=false', '-ldflags=' + flags, '-o', str(out / 'Atualizar-Bridge.exe'), *build_bridge_update.UPDATER_SOURCES],
            cwd=SRC, env=dict(env, GOARCH='amd64', GO111MODULE='off'))
    finally:
        embedded.unlink(missing_ok=True)
    installer = (out / 'Atualizar-Bridge.exe').read_bytes()
    assert embedded_payload(installer) == payload and len(installer) <= 25 << 20
    assert all(sha(payload[n]) == old['components_sha256'][n] for n in payload if n not in [*adapters, 'Setup.exe'])
    run(['python', str(ROOT / 'scripts/test_22361_install.py'), str(out), '--baseline', str(approved)], timeout=520)
    run(['python', str(ROOT / 'scripts/test_22361_install.py'), str(out), '--baseline', str(approved), '--existing-p18'], timeout=520)
    migrated = js(out / 'one-click-install-from-p17-test.json')
    preserved = js(out / 'one-click-install-from-p18-test.json')
    assert migrated['p20_actual_updater_migration_tested'] and preserved['p20_actual_updater_migration_tested'] and preserved['existing_p18_preferences_preserved']
    for test in (migrated, preserved):
        assert test['standalone_company_profile_tested'] and test['updater_memory_samples'] > 0
        assert test['updater_peak_working_set_bytes'] > 0 and test['updater_peak_commit_bytes'] > 0

    assert old['upstream_commit'] == '426053f53d7eee6cd670a175e8507aa4b2b0b5a4'
    assert all(origin.encode('ascii') in payload[name] for name in [*adapters, 'Setup.exe'])
    assert all(m['invocations']==1 and m['setup_reopened'] and m['status']=='passed'
               for m in (migrated, preserved))
    report = dict(upstream_commit=UPSTREAM,
                  complete_hosts_unchanged=True, p14_server_unchanged=True, p15_server_unchanged=True,
                  p16_hosts_unchanged=True, p16_server_unchanged=True, p17_hosts_unchanged=True,
                  p17_server_unchanged=True, p18_hosts_unchanged=True, p18_server_unchanged=True, p20_host_ui_tested=True, p20_hosts_rebuilt_from_source=True,
                  windows_setup_activation_tested=True, stale_legacy_sha256_activation_tested=True,
                  actual_updater_first_attempt_windows_tested=True, controls_profile_adapters_rebuilt=True,
                  setup_hotfix_cumulative_changelog_tested=True,
                  native_version=NATIVE, protocol=20, coop_protocol=20,
                  windows_gameplay_tested=False,
                  support_origin=origin, support_opt_in_default=False,
                  source_commit=os.environ.get('GITHUB_SHA', ''), previous_version=old['version'])
    report.update(native_candidate_commit=COMMIT, native_build_commit=COMMIT, native_candidate_run=RUN,
                  native_client_sha256={'openomsi.exe': GAME}, dynamic_p20_sha256=GAME,
                  native_source_sha256=file_sha(source), native_source_tree=PIN['native_source_tree'], generated_p20_pins=True, removed_voice_files=sorted(removed),
                  updated_files=sorted(changed), added_files=sorted(new_names), version=VERSION, sequence=SEQUENCE, previous_installer_sha256=BASE_SHA,
                  previous_coop_sha256=BASE_COOP, updater_sha256=sha(installer), installer_size=len(installer),
                  setup_sha256=sha(payload['Setup.exe']), components_sha256={n:sha(b) for n,b in payload.items()},
                  coop_archive_sha256=new_spec['sha256'], p20_host_hashes=host_hashes,
                  p20_runtime_verified=True, p20_digest_verified=True, p20_bus_transfers_tested=True, p20_managed_ports_tested=True, p20_encrypted_gateway_tested=True,
                  desktop_launcher_unchanged=False, cli_sha256=PIN['cli_sha256'], cli_run_id=PIN['cli_run_id'], cli_source_commit=PIN['cli_source_commit'], launcher_settings_contract_sha256=LAUNCHER['settings_contract_sha256'], desktop_launcher_sha256=args.launcher_sha256, desktop_launcher_commit=args.launcher_commit, desktop_launcher_run=args.launcher_run, signed=False, paired_gameplay_tested=False, previous_runtime_migration_tested=True, existing_p18_preferences_tested=True, p20_updater_migration_tested=True, setup_redesigned=True, standalone_company_profile_tested=True,
                  updater_measurements={name: {key: value for key, value in report.items() if key.startswith('updater_')}
                                        for name, report in [('migration', migrated), ('preservation', preserved)]})
    (out / 'build-report.json').write_text(json.dumps(report, indent=2) + '\n')
    print('Verified Windows candidate', VERSION, report['updater_sha256'], len(parts), 'parts')


if __name__ == '__main__':
    main()
