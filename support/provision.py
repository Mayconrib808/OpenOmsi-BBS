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
PUBLIC_VERIFIER=ROOT/'console-verifier.txt'


def cloud(path):
    account=os.environ['CLOUDFLARE_ACCOUNT_ID']
    token=os.environ['CLOUDFLARE_API_TOKEN']
    if not re.fullmatch('[a-f0-9]{32}',account) or not token:
        raise SystemExit('The existing Cloudflare integration is unavailable')
    url='https://api.cloudflare.com/client/v4/accounts/'+account+path
    req=request.Request(url,
        headers={'Authorization':'Bearer '+token,'Content-Type':'application/json'})
    try:
        with request.urlopen(req,timeout=35) as res:
            value=json.load(res)
    except error.HTTPError as e:
        try:
            codes=[int(item['code']) for item in json.load(e)['errors']]
        except Exception:
            codes=[]
        raise SystemExit('Cloudflare HTTP '+str(e.code)+' on '+path+' (codes '+str(codes)+')') from None
    except Exception:
        raise SystemExit('Cannot reach the Cloudflare account API') from None
    if not value.get('success') or 'result' not in value:
        raise SystemExit('Cloudflare did not confirm '+path.split('?')[0])
    return value


def ensure_absent():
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


def prepare(work,digest):
    cfg=json.loads((ROOT/'wrangler.example.json').read_text())
    cfg.pop('assets')
    cfg.pop('d1_databases')
    cfg.update(name=NAME,main='inbox.mjs',workers_dev=True,preview_urls=False,
               vars={'ADMIN_KEY_SHA256':digest},
               durable_objects={'bindings':[{'name':'INBOX','class_name':'PlayerInbox'}]},
               migrations=[{'tag':'v1','new_sqlite_classes':['PlayerInbox']}])
    assert set(cfg)=={'main','name','compatibility_date','compatibility_flags','durable_objects','ratelimits',
                     'triggers','observability','workers_dev','preview_urls','vars','migrations'}
    for name in ('worker.mjs','inbox.mjs'):
        shutil.copyfile(ROOT/name,work/name)
    statements=[sql.strip() for sql in (ROOT/'schema.sql').read_text().split(';') if sql.strip()]
    (work/'embedded-schema.mjs').write_text('export const schema = '+json.dumps(statements))
    (work/'wrangler.json').write_text(json.dumps(cfg))


def main():
    digest=PUBLIC_VERIFIER.read_text().strip()
    if not re.fullmatch('[a-f0-9]{64}',digest):
        raise SystemExit('Missing console verifier')
    cli=shutil.which('wrangler')
    if not cli: raise SystemExit('Missing Wrangler')
    with tempfile.TemporaryDirectory() as folder:
        work=Path(folder)
        prepare(work,digest)
        domain=ensure_absent()
        print('Integration permissions and new resource names checked.',flush=True)
        result=subprocess.run([cli,'deploy'],cwd=work,env=dict(os.environ,WRANGLER_SEND_METRICS='false'),
                              stdout=subprocess.PIPE,stderr=subprocess.STDOUT,timeout=120)
        if result.returncode!=0:
            codes=re.findall(r'code:\s*([0-9]{3,8})',result.stdout.decode(errors='ignore'))
            raise SystemExit('Dedicated deployment failed. Cloudflare codes '+str(codes))
        print('Confirmed dedicated Worker with its own SQLite namespace',flush=True)
        print('SUPPORT_ORIGIN='+domain,flush=True)


if __name__=='__main__':
    main()
