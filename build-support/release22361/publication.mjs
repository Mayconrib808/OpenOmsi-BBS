import { statSync, readFileSync, writeFileSync, mkdirSync, readdirSync, copyFileSync, existsSync } from 'node:fs';
import { createHash, createPublicKey, verify } from 'node:crypto';

const origin = 'https://openomsi-bbs-updates.maycongamesmaximo.workers.dev';
const root = 'build-support/release22361';
const sha = bytes => createHash('sha256').update(bytes).digest('hex');
const json = path => JSON.parse(readFileSync(path, 'utf8').replace(/^\uFEFF/, ''));
const check = (ok, message) => { if (!ok) throw Error(message); };
const hashPattern = /^[a-f0-9]{64}$/;
const signed = readFileSync(root + '/stable.json');
const oldSigned = readFileSync('build-support/release2236/stable.json');
const info = json(root + '/publication.json');
const oldInfo = json('build-support/release2236/publication.json');
const key = createPublicKey({
  key: Buffer.concat([Buffer.from('302a300506032b6570032100', 'hex'), Buffer.from('5xKCV4uIoc9e0/sGeF9s9+cd5m5rwPOdyqslWqxPRrs=', 'base64')]),
  format: 'der', type: 'spki',
});
function decode(raw) {
  const envelope = JSON.parse(raw), payload = Buffer.from(envelope.payload, 'base64');
  check(verify(null, payload, key, Buffer.from(envelope.signature, 'base64')), 'Invalid official publisher signature');
  return JSON.parse(payload);
}
const before = decode(oldSigned), release = decode(signed);
const rollback = decode(readFileSync('build-support/release2221-hotfix2/stable.json'));
const installer = release.installer;
check(sha(readFileSync('build-support/release2234/history.json')) === '6def84b0014ea0c86a694293be45792df69abfbc40132a082700d69ff39d28dc', 'Historical index changed');
check(before.schema === 1 && before.version === '2.2.3.6' && before.sequence === 2026122401 &&
  before.installer.sha256 === 'e13d7c3c6c9a4e8b8586ab68b74a00e6cf4cbcf138365fd3e28ab4fecd02b507', 'Signed predecessor changed');
check(release.schema === 1 && release.version === '2.2.3.6.1' && release.sequence === 2026122501 &&
  release.sequence > before.sequence && info.version === release.version && info.sequence === release.sequence &&
  info.previous_version === before.version && info.previous_sequence === before.sequence, 'Version or sequence mismatch');
check(Object.keys(release.notes || {}).sort().join(',') === 'de,en,pt', 'Older Setup requires the three supported feed locales');
for (const lang of ['pt', 'en', 'de'])
  check(typeof release.notes[lang] === 'string' && release.notes[lang].length >= 70 && release.notes[lang].includes('0.3.64'), 'Missing release notes: ' + lang);
check(hashPattern.test(installer.sha256) && installer.sha256 === info.installer_sha256 &&
  installer.url === origin + '/packages/' + installer.sha256 + '.exe' &&
  installer.size === info.installer_size && installer.size >= 1000000 && installer.size <= 25 * 1024 ** 2,
  'Invalid signed installer');

function verifiedParts(dir, spec, binary) {
  check(Array.isArray(spec.parts) && spec.parts.length > 0 && Object.keys(spec.files).length > 0, 'Empty Coop archive');
  const complete = createHash('sha256');
  let size = 0;
  for (const part of spec.parts) {
    check(hashPattern.test(part.sha256) && Number.isSafeInteger(part.size) && part.size >= 1 && part.size <= 20 * 1024 ** 2, 'Invalid Coop part');
    const bytes = readFileSync(dir + '/coop-assets/' + part.sha256 + '.bin');
    check(bytes.length === part.size && sha(bytes) === part.sha256 && binary.includes(Buffer.from(part.sha256)), 'Coop part differs from installer pin: ' + part.sha256);
    complete.update(bytes);
    size += bytes.length;
  }
  check(hashPattern.test(spec.sha256) && complete.digest('hex') === spec.sha256 && size === spec.size && binary.includes(Buffer.from(spec.sha256)), 'Complete ZIP differs from installer pin');
  for (const digest of Object.values(spec.files)) check(hashPattern.test(digest) && binary.includes(Buffer.from(digest)), 'Unpinned Coop file');
}

function inspectCandidate() {
  const dir = 'approved-22361', previousDir = 'approved-2236';
  for (const [name, digest] of Object.entries(info.evidence_files_sha256))
    check(sha(readFileSync(dir + '/' + name)) === digest, 'Approved evidence differs: ' + name);
  const report = json(dir + '/build-report.json'), spec = json(dir + '/coop-spec.json');
  const nativePins = json(dir + '/candidate.json');
  for (const field of Object.keys(nativePins))
    check(info[field]===nativePins[field], 'Published build pin differs: '+field);
  const old = json(previousDir + '/build-report.json'), prior = json(previousDir + '/coop-spec.json');
  const bin = readFileSync(dir + '/Atualizar-Bridge.exe');
  const oldBin = readFileSync(previousDir + '/Atualizar-Bridge.exe');
  check(sha(oldBin) === before.installer.sha256 && prior.sha256 === oldInfo.coop_archive_sha256 &&
    old.updater_sha256 === before.installer.sha256, 'Wrong 2.2.3.6 baseline');
  verifiedParts(previousDir, prior, oldBin);
  check(report.version === release.version && report.sequence === release.sequence &&
    report.updater_sha256 === installer.sha256 && report.installer_size === installer.size &&
    sha(bin) === installer.sha256 && bin.length === installer.size &&
    bin.subarray(0, 2).toString() === 'MZ', 'Installer/report mismatch');
  check(report.previous_installer_sha256 === before.installer.sha256 && report.previous_coop_sha256 === prior.sha256 &&
    report.native_candidate_run === info.native_run_id &&
    report.native_candidate_commit === info.native_source_commit && report.native_build_commit === info.native_source_commit &&
    report.native_version === '0.3.64-coop.20-candidate' && report.protocol === 20 &&
    report.upstream_commit === '4bddcf56df08bd199c616ae46aaee86933abdfba' &&
    report.dynamic_p20_sha256 === info.native_game_sha256 &&
    report.native_client_sha256['openomsi.exe'] === info.native_game_sha256, 'Incorrect native provenance');
  check(report.generated_p20_pins === true && report.p18_hosts_unchanged === true && report.p18_server_unchanged === true && report.source_commit === info.candidate_commit &&
    report.support_origin === 'https://openomsi-bbs-central.maycongamesmaximo.workers.dev' && report.support_opt_in_default === false,
    'Unverified host, source or support destination');
  check(report.desktop_launcher_unchanged === false && info.launcher_sha256 !== oldInfo.launcher_sha256 && report.desktop_launcher_sha256 === info.launcher_sha256 &&
    report.desktop_launcher_commit === info.launcher_source_commit && report.desktop_launcher_run === info.launcher_run_id, 'Incorrect launcher provenance');
  for (const flag of ['complete_hosts_unchanged','p14_server_unchanged','p15_server_unchanged','p16_hosts_unchanged',
    'p16_server_unchanged','p17_hosts_unchanged','p17_server_unchanged','p18_hosts_unchanged','p18_server_unchanged','p20_host_ui_tested',
    'windows_setup_activation_tested','stale_legacy_sha256_activation_tested','actual_updater_first_attempt_windows_tested',
    'controls_profile_adapters_rebuilt','p20_hosts_rebuilt_from_source','p20_runtime_verified','p20_digest_verified',
    'p20_bus_transfers_tested','p20_managed_ports_tested','p20_encrypted_gateway_tested','p20_updater_migration_tested','setup_redesigned',
    'previous_runtime_migration_tested','existing_p18_preferences_tested','standalone_company_profile_tested',
    'setup_hotfix_cumulative_changelog_tested']) check(report[flag] === true, 'Missing candidate technical gate: ' + flag);
  // Actual game sessions are the owner's follow-up, not fabricated CI results.
  check(report.signed === false && report.paired_gameplay_tested === false && report.windows_gameplay_tested === false,
    'Candidate report must state the actual test/signing scope');
  const host = json(dir + '/native-p20-controls.json');
  check(host.status === 'passed' && host.large_inventory_tested === true && host.save_reopen === true && host.map_switch === true, 'Actual host regression missing');
  check(host.explicit_false_values === true && host.unrelated_config_preserved === true &&
    host.inventory_files >= 22000 && ['voice','voice_radio','voice_range','public_server','require_hardware_id','admin_password'].every(k=>host.fields.includes(k)), 'Incomplete host UI test');
  const migrated = json(dir + '/one-click-install-from-p17-test.json'), preserved = json(dir + '/one-click-install-from-p18-test.json');
  for (const result of [migrated, preserved])
    check(result.status === 'passed' && result.invocations === 1 && result.setup_reopened === true &&
      result.real_previous_release_fixture === true && result.standalone_company_profile_tested === true &&
      result.unmanaged_preferences_preserved === true && result.managed_files_verified === Object.keys(spec.files).length &&
      result.full_previous_runtime_replaced_bytes > 0 && result.updater_peak_working_set_bytes > 0, 'Actual updater regression missing');
  check(migrated.p20_actual_updater_migration_tested === true && preserved.p20_actual_updater_migration_tested === true && preserved.existing_p18_preferences_preserved === true, 'Missing P20 migration or P18 preservation test');
  check(spec.sha256 === info.coop_archive_sha256 && spec.sha256 === report.coop_archive_sha256 &&
    spec.prefix === 'Bridge-2.2.3.6.1/', 'Coop manifest mismatch');
  verifiedParts(dir, spec, bin);
  const game = 'OpenOmsi Coop 0.3.41/programa/', files = spec.files, previous = prior.files;
  check(files[game + 'openomsi.exe'] === info.native_game_sha256 &&
    files['app/server-dinamico-p20/openomsi.exe'] === info.native_game_sha256 &&
    files[game + 'openomsi-launcher-app.exe'] === info.launcher_sha256 &&
    files[game + 'openomsi-launcher.exe'] === info.cli_sha256 && info.cli_sha256 === report.cli_sha256 && files[game + 'openomsi-launcher.exe'] !== previous[game + 'openomsi-launcher.exe'], 'Game/launcher mismatch');
  for (const name of ['HostAgent.exe', 'CompanyHost.exe'])
    check(files['app/hosts-p20/' + name] === report.p20_host_hashes[name], 'P20 host hash mismatch');
  check(report.setup_sha256 === info.setup_sha256 && report.components_sha256['Setup.exe'] === info.setup_sha256, 'Setup hash mismatch');
  for (const [name, hash] of Object.entries(old.components_sha256))
    if (!['Setup.exe', 'PeDePeAdapter/openomsi.exe', 'app/OpenOMSI_BCS_Bridge.exe'].includes(name))
      check(report.components_sha256[name] === hash, 'Retained legacy component changed: ' + name);
  const allowed = new Set([
    game + 'openomsi.exe', game + 'openomsi-launcher-app.exe', game + 'openomsi-launcher.exe', game + 'steam_api64.dll',
    'docs/HOST-PESSOAL-2.2.0.3.json',
    'OpenOmsi Coop 0.3.41/CHANGELOG-2.2.3.4.md', 'OpenOmsi Coop 0.3.41/SHA256.json',
    'OpenOmsi Coop 0.3.41/source/BUILD-INFO.json', 'OpenOmsi Coop 0.3.41/source/SOURCE-2.2.3.4.json',
    'OpenOmsi Coop 0.3.41/source/openomsi-2.2.3.4-source.tar.gz',
  ]);
  check(Object.keys(previous).every(n=>Object.hasOwn(files,n)) && report.removed_voice_files.length===0,'Previous file removed');
  const newNames=Object.keys(files).filter(n=>!Object.hasOwn(previous,n)).sort();
  const contractPath='OpenOmsi Coop 0.3.41/source/launcher-settings-contract.txt';
  const expectedNames=[contractPath,...Object.keys(previous).filter(n=>/^app\/(server-dinamico|hosts)-p18\//.test(n)).map(n=>n.replace('-p18/','-p20/'))].sort();
  check(files[contractPath]===report.launcher_settings_contract_sha256 && files[contractPath]===info.settings_contract_sha256,'Unreviewed launcher settings contract');
  check(JSON.stringify(newNames)===JSON.stringify(expectedNames) && JSON.stringify(newNames)===JSON.stringify([...report.added_files].sort()),'Unexpected P20 inventory');
  for (const n of newNames)
    if (![contractPath,'app/server-dinamico-p20/openomsi.exe','app/server-dinamico-p20/steam_api64.dll','app/server-dinamico-p20/BBS-DYNAMIC-SERVER.json','app/hosts-p20/HostAgent.exe','app/hosts-p20/CompanyHost.exe'].includes(n))
      check(files[n]===previous[n.replace('-p20/','-p18/')],'Unexpected change of P20 shared asset: '+n);
  const changed = Object.keys(previous).filter(n => files[n] !== previous[n]).sort();
  check(JSON.stringify(changed) === JSON.stringify([...report.updated_files].sort()) &&
    changed.every(n => allowed.has(n) && hashPattern.test(files[n])), 'Unexpected component changes');
  check(spec.size<=768*1024**2 && spec.parts.length<=48,'P20 archive over scoped limit');
  return { report, spec, prior };
}

function collect(dir) {
  const report = json(dir + '/build-report.json'), spec = json(dir + '/coop-spec.json');
  const binary = readFileSync(dir + '/Atualizar-Bridge.exe'), digest = sha(binary);
  check(report.updater_sha256 === digest && report.installer_size === binary.length && binary.length <= 25 * 1024 ** 2, 'Corrupt retained installer');
  verifiedParts(dir, spec, binary);
  writeFileSync('distribution/assets/packages/' + digest + '.exe', binary);
  for (const part of spec.parts)
    copyFileSync(dir + '/coop-assets/' + part.sha256 + '.bin', 'distribution/assets/packages/' + part.sha256 + '.bin');
}
async function getLive() {
  const response = await fetch(origin + '/stable.json', { headers: { 'Cache-Control': 'no-cache' }, signal: AbortSignal.timeout(30000) });
  check(response.ok && response.headers.get('cache-control') === 'no-store', 'Cannot retrieve current signed feed');
  return Buffer.from(await response.arrayBuffer());
}
async function predeploy() {
  check((await getLive()).equals(oldSigned), 'Live predecessor changed: refusing to overwrite');
  const url = 'https://openomsi-bbs-directory.maycongamesmaximo.workers.dev/rooms/' + '0'.repeat(32) + '/capabilities';
  const response = await fetch(url, { signal: AbortSignal.timeout(20000) });
  check(response.ok && (await response.json()).supported_protocols.join() === '6,7,14,15,16,17,18,20', 'Directory protocol compatibility changed');
}
const command = process.argv[2];
if (command === 'validate-signatures') {
  console.log('Official Ed25519 signature and predecessor verified for 2.2.3.6.1');
} else if (command === 'inspect-candidate') {
  inspectCandidate();
  console.log('Exact technical Windows candidate verified; owner gameplay remains manual');
} else if (command === 'prepare') {
  await predeploy();
  const { spec } = inspectCandidate();
  mkdirSync('distribution/assets/packages', { recursive: true });
  for (const record of json('build-support/release2234/history.json')) {
    check(existsSync('distribution/assets/packages/' + record.installer + '.exe'), 'Missing historical installer');
    for (const [hash] of record.parts) check(existsSync('distribution/assets/packages/' + hash + '.bin'), 'Missing historical part');
  }
  for (const dir of ['approved-2234', 'approved-2234-hotfix1', 'approved-2234-hotfix2', 'approved-2235', 'approved-22351', 'approved-2236', 'approved-22361']) collect(dir);
  writeFileSync('distribution/assets/stable.json', signed);
  for (const name of ['worker-assets.mjs', 'wrangler.jsonc']) copyFileSync('update-service/' + name, 'distribution/' + name);
  for (const name of readdirSync('distribution/assets/packages'))
    check(/^([a-f0-9]{64})\.(exe|bin)$/.test(name) && sha(readFileSync('distribution/assets/packages/' + name)) === name.slice(0,64), 'Immutable asset corruption: ' + name);
  const folder = 'distribution/assets/packages/';
  const sizes = Object.fromEntries(readdirSync(folder).map(name => [name, statSync(folder + name).size]));
  writeFileSync('distribution/package-sizes.mjs', 'export default ' + JSON.stringify(sizes) + ';\n');
  for (const hash of [installer.sha256, before.installer.sha256, rollback.installer.sha256])
    check(existsSync('distribution/assets/packages/' + hash + '.exe'), 'New or rollback installer missing');
  console.log('PUBLICATION READY', release.version, release.sequence, spec.parts.length, 'parts; previous and historical immutable assets retained');
} else if (command === 'predeploy') {
  await predeploy();
} else if (command === 'verify-live') {
  check((await getLive()).equals(signed), 'Live signed 2.2.3.6.1 feed differs from approved manifest');
  const { spec, prior } = inspectCandidate();
  const names = [...new Set([installer.sha256 + '.exe', before.installer.sha256 + '.exe', rollback.installer.sha256 + '.exe',
    ...spec.parts.map(p => p.sha256 + '.bin'), ...prior.parts.map(p => p.sha256 + '.bin')])];
  for (let i = 0; i < names.length; i += 4)
    await Promise.all(names.slice(i, i + 4).map(async name => {
      const response = await fetch(origin + '/packages/' + name, { headers: { 'Cache-Control': 'no-cache' }, signal: AbortSignal.timeout(120000) });
      check(response.ok && response.headers.get('cache-control')?.includes('immutable') &&
        sha(Buffer.from(await response.arrayBuffer())) === name.slice(0, 64), 'Missing/corrupt live immutable asset: ' + name);
    }));
  for (const [hash, ext, size] of [[installer.sha256, '.exe', installer.size], [spec.parts[0].sha256, '.bin', spec.parts[0].size]]) {
    const offset = size - 8192, name = hash + ext;
    const response = await fetch(origin + '/packages/' + name, {
      headers: {Range: 'bytes=' + offset + '-', 'Accept-Encoding':'identity'}, signal: AbortSignal.timeout(30000)
    });
    const file = ext === '.exe' ? 'approved-22361/Atualizar-Bridge.exe' : 'approved-22361/coop-assets/' + name;
    check(response.status === 206 && response.headers.get('content-range') === 'bytes '+offset+'-'+(size-1)+'/'+size &&
      Buffer.from(await response.arrayBuffer()).equals(readFileSync(file).subarray(offset)), 'Incorrect live resume response for '+name);
  }
  console.log('LIVE VERIFIED: signed 2.2.3.6.1, complete new archive, 2.2.3.6 and rollback retained');
} else throw Error('Usage: validate-signatures | inspect-candidate | prepare | predeploy | verify-live');
