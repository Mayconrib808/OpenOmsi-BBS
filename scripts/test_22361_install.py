"""One real updater invocation over a running old Setup, in an isolated Windows fixture."""
import argparse
import ctypes
from ctypes import wintypes
import hashlib
import zipfile
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import uuid
from build_runtime_2203 import embedded_payload

def windows():
    user=ctypes.WinDLL('user32',use_last_error=True)
    callback=ctypes.WINFUNCTYPE(wintypes.BOOL,wintypes.HWND,wintypes.LPARAM)
    user.EnumWindows.argtypes=[callback,wintypes.LPARAM]
    user.GetWindowThreadProcessId.argtypes=[wintypes.HWND,ctypes.POINTER(wintypes.DWORD)]
    user.GetClassNameW.argtypes=[wintypes.HWND,wintypes.LPWSTR,ctypes.c_int]
    user.PostMessageW.argtypes=[wintypes.HWND,wintypes.UINT,wintypes.WPARAM,wintypes.LPARAM]
    found=[]
    @callback
    def visit(hwnd,_):
        cls=ctypes.create_unicode_buffer(128);pid=wintypes.DWORD()
        user.GetClassNameW(hwnd,cls,len(cls));user.GetWindowThreadProcessId(hwnd,ctypes.byref(pid))
        if cls.value=='OpenOmsiBBSSetup':found.append((hwnd,pid.value))
        return True
    user.EnumWindows(visit,0)
    return user,found

def wait_until(predicate,seconds,message):
    deadline=time.monotonic()+seconds
    while time.monotonic()<deadline:
        value=predicate()
        if value:return value
        time.sleep(0.05)
    raise AssertionError(message)

class ProcessMemoryCounters(ctypes.Structure):
    _fields_ = [
        ('cb', wintypes.DWORD), ('PageFaultCount', wintypes.DWORD),
        ('PeakWorkingSetSize', ctypes.c_size_t), ('WorkingSetSize', ctypes.c_size_t),
        ('QuotaPeakPagedPoolUsage', ctypes.c_size_t), ('QuotaPagedPoolUsage', ctypes.c_size_t),
        ('QuotaPeakNonPagedPoolUsage', ctypes.c_size_t), ('QuotaNonPagedPoolUsage', ctypes.c_size_t),
        ('PagefileUsage', ctypes.c_size_t), ('PeakPagefileUsage', ctypes.c_size_t),
        ('PrivateUsage', ctypes.c_size_t),
    ]


def wait_with_memory(process, timeout):
    """Measure the actual updater (not Python or the reopened Setup)."""
    psapi = ctypes.WinDLL('psapi', use_last_error=True)
    query = psapi.GetProcessMemoryInfo
    query.argtypes = [wintypes.HANDLE, ctypes.POINTER(ProcessMemoryCounters), wintypes.DWORD]
    query.restype = wintypes.BOOL
    peak_working_set = peak_commit = samples = 0
    start = time.monotonic()
    while True:
        data = ProcessMemoryCounters()
        data.cb = ctypes.sizeof(data)
        if query(wintypes.HANDLE(int(process._handle)), ctypes.byref(data), data.cb):
            peak_working_set = max(peak_working_set, data.PeakWorkingSetSize)
            peak_commit = max(peak_commit, data.PeakPagefileUsage)
            samples += 1
        if process.poll() is not None:
            break
        if time.monotonic() - start >= timeout:
            raise subprocess.TimeoutExpired(process.args, timeout)
        time.sleep(0.05)
    assert samples and peak_working_set and peak_commit, 'actual updater memory could not be measured'
    return process.returncode, {
        'updater_peak_working_set_bytes': peak_working_set,
        'updater_peak_commit_bytes': peak_commit,
        'updater_memory_samples': samples,
        'updater_install_seconds': round(time.monotonic() - start, 2),
    }


def main():
    p=argparse.ArgumentParser();p.add_argument('candidate',type=Path);p.add_argument('--baseline',type=Path,required=True);p.add_argument('--existing-p18',action='store_true');a=p.parse_args()
    out=a.candidate.resolve();spec=json.loads((out/'coop-spec.json').read_text())
    report_stem='one-click-install-from-p18' if a.existing_p18 else 'one-click-install-from-p17'
    assert spec['prefix']=='Bridge-2.2.3.6.1/'
    assert 'app/hosts-p20/HostAgent.exe' in spec['files']
    previous=embedded_payload((a.baseline/'Atualizar-Bridge.exe').read_bytes())
    expected_setup=hashlib.sha256((out/'runtime/Setup.exe').read_bytes()).hexdigest()
    old=None;updater=None;target=None
    with tempfile.TemporaryDirectory(prefix='bridge-one-click-',dir=out.parent) as temporary:
        folder=Path(temporary);target=folder/'Bridge with spaces'
        # Reconstruct the real previously released runtime from its pinned
        # archive rather than modifying a copy of the new runtime.
        old_spec=json.loads((a.baseline/'coop-spec.json').read_text())
        archive=folder/'baseline.zip'
        with archive.open('wb') as dst:
            for part in old_spec['parts']:
                chunk=(a.baseline/'coop-assets'/(part['sha256']+'.bin')).read_bytes()
                assert len(chunk)==part['size'] and hashlib.sha256(chunk).hexdigest()==part['sha256']
                dst.write(chunk)
        digest=hashlib.sha256()
        with archive.open('rb') as src:
            for chunk in iter(lambda:src.read(1<<20),b''):digest.update(chunk)
        assert digest.hexdigest()==old_spec['sha256']
        target.mkdir()
        with zipfile.ZipFile(archive) as bundle:
            assert set(bundle.namelist())=={old_spec['prefix']+name for name in old_spec['files']}
            for name,expected in old_spec['files'].items():
                path=(target/name).resolve()
                assert path.is_relative_to(target)
                path.parent.mkdir(parents=True,exist_ok=True)
                with bundle.open(old_spec['prefix']+name) as src,path.open('wb') as dst:shutil.copyfileobj(src,dst,1<<20)
                assert hashlib.sha256(path.read_bytes()).hexdigest()==expected
        archive.unlink()
        for name,contents in previous.items():
            path=target/name;path.parent.mkdir(parents=True,exist_ok=True);path.write_bytes(contents)
        setup=target/'Setup.exe'
        changed_bytes=sum((target/name).stat().st_size for name,digest in spec['files'].items()
                          if (target/name).is_file() and old_spec['files'].get(name)!=digest)
        assert changed_bytes>0 and sum(p.stat().st_size for p in target.rglob('*') if p.is_file())>200<<20
        # Assert the shipped installer is actually x64, not just the unit tests.
        import struct
        pe=(out/'Atualizar-Bridge.exe').read_bytes()
        pe_offset=struct.unpack_from('<I',pe,0x3c)[0]
        assert struct.unpack_from('<H',pe,pe_offset+4)[0]==0x8664,'installer must be x64'
        del pe
        note=target/'company-user-setting.txt';note.write_text('preserve company preferences\n')
        cache=folder/'cache';roaming=folder/'roaming';cache.mkdir();roaming.mkdir()
        parts=cache/'OpenOmsi-BBS/Coop-0.3.41';parts.mkdir(parents=True)
        for part in (out/'coop-assets').glob('*.bin'):shutil.copy2(part,parts/part.name)
        ready=cache/'OpenOmsi-BBS/Updates'/('.bridge-handoff-'+uuid.uuid4().hex+'.signal')
        ready.parent.mkdir(parents=True)
        env=dict(os.environ,LOCALAPPDATA=str(cache),APPDATA=str(roaming))
        p18_migration = 'app/hosts-p20/HostAgent.exe' in spec['files']
        assert p18_migration
        if p18_migration:
            private = cache/'OpenOmsi-BBS'; private.mkdir(exist_ok=True)
            p17 = private/'HostAgent-P17.local.json'
            original_p17 = json.dumps(dict(server=str(target/'app/server-dinamico-p17/openomsi.exe'),use_custom_server=True,company=dict(protocol=17,openomsi_version='0.3.52',future_company='keep'),maps={'ci-map':dict(voice=False,voice_radio=False,voice_range=135,public_server=False,require_hardware_id=False,admin_password='ci-private-admin')},host_key='ci-key',room_id='ci-room',control_key='ci-control',control_port=27199,future_private='keep')).encode()
            p17.write_bytes(original_p17)
            # Exercise the standalone CompanyHost profile as well as the
            # embedded HostAgent profile. The two protocols keep their own
            # settings and a previous profile clone can survive interruption.
            old_company_profile = private/'company-original.json'
            old_company_bytes = json.dumps(dict(protocol=17,openomsi_version='0.3.52',company_id='ci-company',opaque_key='keep')).encode()
            old_company_profile.write_bytes(old_company_bytes)
            company_p17 = private/'CompanyHost-P17.local.json'
            company_p17_bytes = json.dumps(dict(server=str(target/'app/server-dinamico-p17/openomsi.exe'),use_custom_server=True,profile=str(old_company_profile),future_setting='keep')).encode()
            company_p17.write_bytes(company_p17_bytes)
            company_p18 = private/'CompanyHost-P18.local.json'
            company_p18_profile = private/'CompanyHost-P18.profile.json'
            p18 = private/'HostAgent-P18.local.json'
            original_p18 = None
            original_company_p18 = original_company_profile = None
            if a.existing_p18:
                marker = json.loads((target/'app/server-dinamico-p18/BBS-DYNAMIC-SERVER.json').read_bytes())
                current = json.loads(original_p17)
                current.update(server=str(target/'app/server-dinamico-p18/openomsi.exe'),
                               company=dict(protocol=18,openomsi_version=marker['openomsi_version'],future_company='existing-p18'),
                               host_key='existing-p18-key',future_private='existing-p18-private')
                current['maps']['ci-map']['voice_range'] = 240
                original_p18 = json.dumps(current, indent=2).encode()
                p18.write_bytes(original_p18)
                original_company_profile = json.dumps(dict(protocol=18,openomsi_version=marker['openomsi_version'],company_id='existing-p18-company',opaque_key='preserve')).encode()
                company_p18_profile.write_bytes(original_company_profile)
                original_company_p18 = json.dumps(dict(server=str(target/'app/server-dinamico-p18/openomsi.exe'),use_custom_server=True,profile=str(company_p18_profile),future_setting='preserve')).encode()
                company_p18.write_bytes(original_company_p18)

        try:
            old=subprocess.Popen([str(setup)],cwd=target,env=env)
            wait_until(lambda:any(pid==old.pid for _,pid in windows()[1]),30,'old Setup window did not open')
            updater=subprocess.Popen([str(out/'Atualizar-Bridge.exe'),'--target-dir',str(target),'--wait-setup',str(old.pid),'--reopen','--handoff-ready',str(ready)],cwd=out,env=env)
            wait_until(ready.exists,30,'actual updater never acknowledged startup')
            assert ready.read_text().strip()=='READY',ready.read_text()
            assert old.poll() is None,'updater closed Setup before acknowledgement was accepted'
            # Exercise the Windows CRLF form explicitly rather than relying on
            # this Python interpreter's platform-specific newline conversion.
            Path(str(ready)+'.accepted').write_bytes(b'ACCEPTED\r\n')
            code,memory=wait_with_memory(updater,300)
            install_log=(target/'app/setup-v1.1.3.log').read_text(errors='replace')
            assert code==0,f'first updater invocation failed: exit={code}\n{install_log[-6000:]}'
            assert 'automatic-update-install: <nil>' in install_log,f'updater exited without installing:\n{install_log[-6000:]}'
            old.wait(timeout=20)
            assert hashlib.sha256(setup.read_bytes()).hexdigest()==expected_setup,'old Setup was not replaced'
            for name,digest in spec['files'].items():
                actual=hashlib.sha256((target/name).read_bytes()).hexdigest()
                assert actual==digest,f'one-click update did not install exact managed file: {name}'
            assert note.read_text()=='preserve company preferences\n','unmanaged preferences changed'
            if p18_migration:
                assert p17.read_bytes()==original_p17, 'P17 settings changed during the actual updater'
                assert company_p17.read_bytes()==company_p17_bytes, 'P17 CompanyHost settings changed'
                assert old_company_profile.read_bytes()==old_company_bytes, 'previous CompanyHost profile changed'
                if a.existing_p18:
                    assert p18.read_bytes()==original_p18, 'existing P18 preferences changed during update'
                    assert company_p18.read_bytes()==original_company_p18, 'existing P18 CompanyHost settings changed'
                    assert company_p18_profile.read_bytes()==original_company_profile, 'existing P18 CompanyHost profile changed'
                else:
                    assert not p18.exists() and not company_p18.exists() and not company_p18_profile.exists(), 'P20 migration should not create legacy settings'
                p20 = private/'HostAgent-P20.local.json'
                company_p20 = private/'CompanyHost-P20.local.json'
                company_p20_profile = private/'CompanyHost-P20.profile.json'
                migrated=json.loads(p20.read_bytes())
                previous=json.loads(original_p18 if a.existing_p18 else original_p17)
                for field in ('maps','host_key','room_id','control_key','control_port','future_private'):
                    assert migrated[field]==previous[field], 'P20 migration lost '+field
                expected_company = dict(previous['company'], protocol=20, openomsi_version='0.3.64')
                assert migrated['company']==expected_company
                assert os.path.samefile(migrated['server'],target/'app/server-dinamico-p20/openomsi.exe')
                company_config = json.loads(company_p20.read_bytes())
                assert company_config['future_setting']==('preserve' if a.existing_p18 else 'keep')
                assert os.path.samefile(company_config['server'],target/'app/server-dinamico-p20/openomsi.exe')
                profile = Path(company_config['profile'])
                assert profile==company_p20_profile
                previous_profile=json.loads(original_company_profile if a.existing_p18 else old_company_bytes)
                assert json.loads(profile.read_bytes())==dict(previous_profile,protocol=20,openomsi_version='0.3.64')

            wait_until(lambda:bool(windows()[1]),30,'updated Setup was not reopened visibly')
            log=(target/'app/setup-v1.1.3.log').read_text(errors='replace')
            assert 'automatic-update-install: <nil>' in log or 'automatic-update automatic-update-install: <nil>' in log,log[-6000:]
            (out/(report_stem+'-test.json')).write_text(json.dumps({
                'status':'passed','actual_executable':'Atualizar-Bridge.exe',
                'invocations':1,'running_old_setup_replaced':True,
                'startup_acceptance_required':True,'coop_extraction_exercised':True,
                'windows_crlf_acceptance_tested':True,
                'full_previous_runtime_replaced_bytes':changed_bytes,
                'real_previous_release_fixture':True,'rollback_storage':'disk','updater_architecture':'amd64',
                'managed_files_verified':len(spec['files']),'p20_actual_updater_migration_tested':p18_migration,
                'existing_p18_preferences_preserved':a.existing_p18,
                'unmanaged_preferences_preserved':True,'setup_reopened':True,
                'setup_sha256':expected_setup,'windows_gameplay_tested':False,
                'standalone_company_profile_tested':True,**memory,
            },indent=2)+'\n')
            print('ONE-CLICK UPDATE PASSED: actual old Setup replaced on first invocation')
        finally:
            if target:
                log=target/'app/setup-v1.1.3.log'
                if log.exists():shutil.copy2(log,out/(report_stem+'-setup.log'))
            user,opened=windows()
            for hwnd,pid in opened:user.PostMessageW(hwnd,0x10,0,0)
            time.sleep(0.3)
            for proc in (updater,old):
                if proc and proc.poll() is None:proc.terminate();proc.wait(timeout=10)
            # Close only fixture Setup windows left by --reopen on this runner.
            for _,pid in opened:
                subprocess.run(['taskkill','/PID',str(pid),'/F'],capture_output=True)

if __name__=='__main__':main()
