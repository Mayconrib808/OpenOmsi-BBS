"""First installation of the dedicated OpenOmsi support service.

The existing updater, relay, DNS settings and all other services are outside
this operation. Abort if any component already exists, even after a partial
deployment. The runner never receives the console's authentication key.
"""
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
from urllib import request, error

NAME='openomsi-bbs-central'
ROOT=Path(__file__).resolve().parent
DB_NAME=NAME+'-inbox'
PUBLIC_VERIFIER=ROOT/'console-verifier.txt'


def cloud(path, data=None):
    account=os.environ['CLOUDFLARE_ACCOUNT_ID']
    token=os.environ['CLOUDFLARE_API_TOKEN']
    if not re.fullmatch('[a-f0-9]{32}',account) or not token:
        raise SystemExit('The existing Cloudflare integration is unavailable')
    url='https://api.cloudflare.com/client/v4/accounts/'+account+path
    req=request.Request(url, data=json.dumps(data).encode() if data else None,
        headers={'Authorization':'Bearer '+token,'Content-Type':'application/json'})
    try:
        with request.urlopen(req,timeout=35) as res:
            value=json.load(res)
    except error.HTTPError as e:
        raise SystemExit('Cloudflare HTTP '+str(e.code)+' on '+path.split('?')[0]) from None
    except Exception:
        raise SystemExit('Cannot reach the Cloudflare account API') from None
    if not value.get('success') or 'result' not in value:
        raise SystemExit('Cloudflare did not confirm '+path.split('?')[0])
    return value


def ensure_absent():
    existing=cloud('/d1/database?name='+DB_NAME)
    if existing['result']:
        raise SystemExit('A support database already exists. No existing database was modified.')
    scripts=cloud('/workers/scripts')
    if not isinstance(scripts['result'],list) or any(s.get('id')==NAME for s in scripts['result']):
        raise SystemExit('The support service name is not available')
    meta=scripts.get('result_info') or {}
    if meta.get('total_count',len(scripts['result']))!=len(scripts['result']):
        raise SystemExit('Cannot confirm the service name is unused')
    subdomain=cloud('/workers/subdomain')['result']['subdomain']
    if not re.fullmatch('[a-z0-9-]{1,63}',subdomain):
        raise SystemExit('No existing workers.dev subdomain')
    return 'https://'+NAME+'.'+subdomain+'.workers.dev'


def main():
    digest=PUBLIC_VERIFIER.read_text().strip()
    if not re.fullmatch('[a-f0-9]{64}',digest):
        raise SystemExit('Missing console verifier')
    cli=shutil.which('wrangler')
    if not cli: raise SystemExit('Missing Wrangler')
    cfg=json.loads((ROOT/'wrangler.example.json').read_text())
    cfg.pop('assets')
    cfg.update(name=NAME,workers_dev=True,preview_urls=False,vars={'ADMIN_KEY_SHA256':digest})
    assert cfg['main']=='worker.mjs'
    assert set(cfg)=={'main','name','compatibility_date','compatibility_flags','d1_databases','ratelimits',
                     'triggers','observability','workers_dev','preview_urls','vars'}
    with tempfile.TemporaryDirectory() as folder:
        work=Path(folder)
        shutil.copyfile(ROOT/'worker.mjs',work/'worker.mjs')
        shutil.copyfile(ROOT/'schema.sql',work/'schema.sql')
        domain=ensure_absent()
        print('Integration permissions and new resource names checked.',flush=True)
        created=cloud('/d1/database',{'name':DB_NAME})['result']
        if created.get('name')!=DB_NAME or not re.fullmatch('[0-9a-f-]{36}',created.get('uuid','')):
            raise SystemExit('The creation result requires inspection')
        print('New dedicated database created.',flush=True)
        cfg['d1_databases']=[{'binding':'DB','database_name':DB_NAME,'database_id':created['uuid']}]
        (work/'wrangler.json').write_text(json.dumps(cfg))
        for command in [['d1','execute',DB_NAME,'--remote','--file=schema.sql','--yes'],['deploy']]:
            result=subprocess.run([cli,*command],cwd=work,env=dict(os.environ,WRANGLER_SEND_METRICS='false'),
                                  stdout=subprocess.PIPE,stderr=subprocess.STDOUT,timeout=120)
            if result.returncode!=0:
                codes=re.findall(r'code:\s*([0-9]{3,8})',result.stdout.decode(errors='ignore'))
                raise SystemExit('Cloudflare '+command[0]+' failed. Check the dedicated service. Codes '+str(codes))
            print('Confirmed '+command[0],flush=True)
        print('SUPPORT_ORIGIN='+domain,flush=True)


if __name__=='__main__':
    main()
