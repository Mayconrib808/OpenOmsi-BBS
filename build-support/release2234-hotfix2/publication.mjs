import {readFileSync,writeFileSync,mkdirSync,readdirSync,copyFileSync,cpSync,existsSync} from 'node:fs';
import {createHash,createPublicKey,verify} from 'node:crypto';
const origin='https://openomsi-bbs-updates.maycongamesmaximo.workers.dev';
const sha=b=>createHash('sha256').update(b).digest('hex');
const json=p=>JSON.parse(readFileSync(p,'utf8').replace(/^\uFEFF/,''));
const signed=readFileSync('build-support/release2234-hotfix2/stable.json');
const oldSigned=readFileSync('build-support/release2234-hotfix1/stable.json');
if(sha(readFileSync('build-support/release2234/history.json'))!=='6def84b0014ea0c86a694293be45792df69abfbc40132a082700d69ff39d28dc')throw Error('Historical index changed');
const info=json('build-support/release2234-hotfix2/publication.json');
const key=createPublicKey({key:Buffer.concat([Buffer.from('302a300506032b6570032100','hex'),Buffer.from('5xKCV4uIoc9e0/sGeF9s9+cd5m5rwPOdyqslWqxPRrs=','base64')]),format:'der',type:'spki'});
function decode(raw){const env=JSON.parse(raw),payload=Buffer.from(env.payload,'base64');if(!verify(null,payload,key,Buffer.from(env.signature,'base64')))throw Error('Invalid publisher signature');return JSON.parse(payload);}
const before=decode(oldSigned),release=decode(signed),rollback=decode(readFileSync('build-support/release2221-hotfix2/stable.json'));
if(before.schema!==1||before.version!=='2.2.3.4-hotfix.1'||before.sequence!==2026121401||before.installer.sha256!=='c51635566be8f09b4e8a092fffdd21c795abcaa4b6d4db6f3e1d2acb2ffd89ae')throw Error('Signed predecessor changed');
if(release.schema!==1||release.version!=='2.2.3.4-hotfix.2'||release.sequence!==2026121402||release.sequence<=before.sequence)throw Error('Invalid new release/sequence');
if(Object.keys(release.notes||{}).sort().join(',')!=='de,en,pt')throw Error('Legacy Setup rejects unsupported feed locales');
for(const lang of ['pt','en','de'])if(typeof release.notes[lang]!=='string'||release.notes[lang].length<70||!release.notes[lang].includes('0.3.60.1'))throw Error('Missing release notes '+lang);
const installer=release.installer;
if(info.version!==release.version||info.sequence!==release.sequence||info.previous_version!==before.version||info.previous_sequence!==before.sequence||installer.url!==origin+'/packages/'+installer.sha256+'.exe'||installer.sha256!==info.installer_sha256||installer.size!==info.installer_size||installer.size>25*1024*1024||installer.size<1000000)throw Error('Publication/signature/installer mismatch');
function collect(dir){
 const report=json(dir+'/build-report.json'),binary=readFileSync(dir+'/Atualizar-Bridge.exe');const hash=sha(binary);
 if(report.updater_sha256!==hash)throw Error('Corrupt immutable installer in '+dir);
 writeFileSync('distribution/assets/packages/'+hash+'.exe',binary);
 const parts=dir+'/coop-assets';
 if(existsSync(parts))for(const name of readdirSync(parts)){const buf=readFileSync(parts+'/'+name);if(name!==sha(buf)+'.bin'||buf.length>20*1024*1024)throw Error('Corrupt immutable Coop part '+name);writeFileSync('distribution/assets/packages/'+name,buf);}
}
async function getLive(){const r=await fetch(origin+'/stable.json',{headers:{'Cache-Control':'no-cache'},signal:AbortSignal.timeout(30000)});if(!r.ok)throw Error('Cannot retrieve live feed '+r.status);return Buffer.from(await r.arrayBuffer());}
function inspectCandidate(){
 const dir='approved-2234-hotfix2',report=json(dir+'/build-report.json'),spec=json(dir+'/coop-spec.json'),install=json(dir+'/one-click-install-test.json'),host=json(dir+'/native-p18-controls.json'),bin=readFileSync(dir+'/Atualizar-Bridge.exe');
 if(report.version!==release.version||report.sequence!==release.sequence||report.updater_sha256!==installer.sha256||report.installer_size!==installer.size||sha(bin)!==installer.sha256||bin.length!==installer.size||bin.subarray(0,2).toString()!=='MZ')throw Error('New installer/report mismatch');
 if(report.native_candidate_run!==info.native_run_id||report.native_candidate_commit!==info.native_source_commit||report.native_build_commit!==info.native_source_commit||report.desktop_launcher_commit!=='35e09aac7d451bfba21d54767f770f25d6ed9c97'||info.native_source_commit!=='4c4862528ce6d502c9808c508f6e3c2047eabbd2'||info.native_run_id!==49379512419||report.native_version!=='0.3.60.1-coop.18-candidate'||report.coop_protocol!==18||report.passenger_upstream_tag!=='v0.3.60.1'||report.upstream_commit!=='426053f53d7eee6cd670a175e8507aa4b2b0b5a4')throw Error('Full official 0.3.60.1 provenance invalid');
 for(const field of ['complete_hosts_unchanged','p14_server_unchanged','p15_server_unchanged','p16_hosts_unchanged','p16_server_unchanged','p18_host_ui_tested','windows_setup_activation_tested','stale_legacy_sha256_activation_tested','actual_updater_first_attempt_windows_tested','p17_hosts_unchanged','p17_server_unchanged','controls_profile_adapters_rebuilt','p18_hosts_rebuilt_from_source'])if(report[field]!==true)throw Error('Missing release regression '+field);
 if(install.status!=='passed'||install.invocations!==1||install.setup_reopened!==true||install.p18_actual_updater_migration_tested!==true||install.unmanaged_preferences_preserved!==true||host.status!=='passed'||host.large_inventory_tested!==true||host.save_reopen!==true||host.map_switch!==true)throw Error('Actual Windows update/host controls not verified');
 if(spec.sha256!==info.coop_archive_sha256||spec.sha256!==report.coop_archive_sha256||spec.prefix!=='Bridge-2.2.3.4-hotfix.2/')throw Error('New Coop manifest mismatch');
 const files=spec.files,game='OpenOmsi Coop 0.3.41/programa/';
 if(files[game+'openomsi.exe']!==info.native_game_sha256||files['app/server-dinamico-p18/openomsi.exe']!==files[game+'openomsi.exe']||files[game+'openomsi-launcher-app.exe']!==info.desktop_launcher_sha256||files[game+'openomsi-launcher.exe']!==info.desktop_launcher_cli_sha256)throw Error('Approved game/launcher bytes changed');
 for(const name of ['HostAgent.exe','CompanyHost.exe'])if(files['app/hosts-p18/'+name]!==report.p18_host_hashes[name])throw Error('Tested P18 host bytes changed '+name);
 const previousSpec=json('approved-2234-hotfix1/coop-spec.json');
 if(previousSpec.sha256!=='c748454d3e6d40bc6e9f4cc85679026c087e1f2c14a7b00370daec41f09251aa')throw Error('Incorrect baseline');
 const previous=previousSpec.files;
 const old=json('approved-2234-hotfix1/build-report.json');
 if(report.setup_sha256!==info.setup_sha256||report.components_sha256['Setup.exe']!==info.setup_sha256)throw Error('Setup hash mismatch');
 for(const [name,digest] of Object.entries(old.components_sha256)){
  if(!['Setup.exe','PeDePeAdapter/openomsi.exe','app/OpenOMSI_BCS_Bridge.exe'].includes(name)&&report.components_sha256[name]!==digest)throw Error('Legacy component changed '+name);
 }
 const changed=["app/hosts-p18/HostAgent.exe", "app/hosts-p18/CompanyHost.exe", "docs/HOST-PESSOAL-2.2.0.3.json", "app/server-dinamico-p18/BBS-DYNAMIC-SERVER.json", "OpenOmsi Coop 0.3.41/source/SOURCE-2.2.3.4.json", "OpenOmsi Coop 0.3.41/source/openomsi-2.2.3.4-source.tar.gz", "OpenOmsi Coop 0.3.41/source/BUILD-INFO.json", "OpenOmsi Coop 0.3.41/SHA256.json", "OpenOmsi Coop 0.3.41/CHANGELOG-2.2.3.4.md", "OpenOmsi Coop 0.3.41/programa/openomsi.exe", "OpenOmsi Coop 0.3.41/programa/bcs-assets/PassengerVoices/pt-BR/manifest.json", "OpenOmsi Coop 0.3.41/programa/bcs-assets/PassengerVoices/pt-BR/README.md", "app/server-dinamico-p18/openomsi.exe", "app/server-dinamico-p18/bcs-assets/PassengerVoices/pt-BR/manifest.json", "app/server-dinamico-p18/bcs-assets/PassengerVoices/pt-BR/README.md"],removed=["OpenOmsi Coop 0.3.41/programa/bcs-assets/PassengerVoices/pt-BR/ExitThanks_3.wav", "app/server-dinamico-p18/bcs-assets/PassengerVoices/pt-BR/ExitThanks_3.wav"];
 if(!report.p18_runtime_verified||!report.p18_digest_verified||!report.p18_bus_transfers_tested)throw Error('P18 runtime regression not verified');
 if(report.previous_installer_sha256!==before.installer.sha256||report.previous_coop_sha256!==previousSpec.sha256||old.updater_sha256!==before.installer.sha256)throw Error('Incorrect previous installer');
 if(Object.keys(files).length!==Object.keys(previous).length-removed.length)throw Error('Unexpected file inventory');
 for(const name of removed)if(!previous[name]||files[name])throw Error("Stale metallic clip "+name);
 for(const [name,hash] of Object.entries(previous))if(!removed.includes(name))if(!files[name]||changed.includes(name)===(files[name]===hash))throw Error('Unexpected runtime change '+name);
 if(info.native_game_sha256!=='c7a7b803bc035d59e2dcbeb0d39dcdb37bdc4282c05d35a0c8aa16d4d609f9fb')throw Error('P18 CLI verification would not match');
 const priorHash=createHash('sha256');
 for(const part of previousSpec.parts){
   const b=readFileSync('approved-2234-hotfix1/coop-assets/'+part.sha256+'.bin');
   if(sha(b)!==part.sha256||b.length!==part.size)throw Error('Previous Coop part corrupt');
   priorHash.update(b);
 }
 if(priorHash.digest('hex')!==previousSpec.sha256)throw Error('Previous Coop archive corrupt');
 const hash=createHash('sha256');let size=0;
 for(const part of spec.parts){const b=readFileSync(dir+'/coop-assets/'+part.sha256+'.bin');if(sha(b)!==part.sha256||b.length!==part.size||b.length>20*1024*1024)throw Error('New Coop part corrupt');hash.update(b);size+=b.length;}
 if(hash.digest('hex')!==spec.sha256||size!==spec.size)throw Error('New complete Coop archive corrupt');
 return {report,spec};
}
if(process.argv[2]==='predeploy'){
 const live=await getLive();if(!live.equals(oldSigned))throw Error('Predecessor changed during preparation');
 const endpoint='https://openomsi-bbs-directory.maycongamesmaximo.workers.dev/rooms/'+'0'.repeat(32)+'/capabilities';
 const response=await fetch(endpoint,{signal:AbortSignal.timeout(20000)});
 if(!response.ok||(await response.json()).supported_protocols.join()!=='6,7,14,15,16,17,18')throw Error('Directory must support P18 before stable publication');
}else if(process.argv[2]==='validate-signatures'){
 console.log('SIGNED PREFLIGHT VERIFIED: 2.2.3.4-hotfix.2, 0.3.60.1/P18, original trust key and compatible feed locales');
}else if(process.argv[2]==='inspect-candidate'){
 inspectCandidate();
 console.log('WINDOWS PACKAGE VERIFIED');
}else if(process.argv[2]==='prepare'){
 const live=await getLive();if(!live.equals(oldSigned))throw Error('Live feed changed from approved predecessor; refusing overwrite');
 const {report,spec}=inspectCandidate();
 mkdirSync('distribution/assets/packages',{recursive:true});
 for(const record of json('build-support/release2234/history.json')){
  if(!existsSync('distribution/assets/packages/'+record.installer+'.exe'))throw Error('Missing prior installer');
  for(const [h] of record.parts)if(!existsSync('distribution/assets/packages/'+h+'.bin'))throw Error('Missing prior part');
 }
 collect('approved-2234');
 collect('approved-2234-hotfix1');
 collect('approved-2234-hotfix2');
 writeFileSync('distribution/assets/stable.json',signed);
 for(const name of ['worker-assets.mjs','wrangler.jsonc'])copyFileSync('update-service/'+name,'distribution/'+name);
 for(const name of readdirSync('distribution/assets/packages'))if(!/^([a-f0-9]{64})\.(exe|bin)$/.test(name)||sha(readFileSync('distribution/assets/packages/'+name))!==name.slice(0,64))throw Error('Deployed immutable asset corrupt '+name);
 for(const h of [installer.sha256,before.installer.sha256,rollback.installer.sha256])if(!existsSync('distribution/assets/packages/'+h+'.exe'))throw Error('New or rollback installer missing');
 console.log('PUBLICATION READY',report.version,report.sequence,spec.parts.length,'new parts; all historical immutable assets retained');
}else if(process.argv[2]==='verify-live'){
 const live=await getLive();if(!live.equals(signed))throw Error('Live signed 2.2.3.4-hotfix.2 feed not published');
 const spec=json('approved-2234-hotfix2/coop-spec.json'),previous=json('approved-2234-hotfix1/coop-spec.json');
 const names=[installer.sha256+'.exe',before.installer.sha256+'.exe',rollback.installer.sha256+'.exe',...spec.parts.map(p=>p.sha256+'.bin'),...previous.parts.map(p=>p.sha256+'.bin')];
 for(let i=0;i<names.length;i+=4)await Promise.all(names.slice(i,i+4).map(async n=>{const r=await fetch(origin+'/packages/'+n,{headers:{'Cache-Control':'no-cache'},signal:AbortSignal.timeout(120000)});if(!r.ok||!r.headers.get('cache-control')?.includes('immutable')||sha(Buffer.from(await r.arrayBuffer()))!==n.slice(0,64))throw Error('Missing/corrupt live signed asset '+n);}));
 console.log('LIVE VERIFIED: Bridge 2.2.3.4-hotfix.2, official 0.3.60.1/P18 game and Launcher, complete new archive, previous P18 and rollback retained');
}else throw Error('Usage: validate-signatures | prepare | verify-live');
