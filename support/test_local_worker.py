"""Run the complete API and static assets under the local Workers runtime.

Only an ephemeral local D1 is used. Never read account credentials or contact
a production support endpoint, even when a real wrangler.json is present.
"""
from contextlib import closing
import json
import hashlib
import sys
import os
from pathlib import Path
import secrets
import shutil
import signal
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parent


def local_check():
    cli=shutil.which('wrangler')
    if not cli:
        raise RuntimeError('Missing Wrangler 4 in PATH')
    with tempfile.TemporaryDirectory() as tmp:
        work=Path(tmp)
        key=secrets.token_hex(32)
        dedicated='--dedicated' in sys.argv
        if dedicated:
            from provision import prepare
            prepare(work,hashlib.sha256(key.encode()).hexdigest())
        else:
            shutil.copytree(ROOT/'public',work/'public')
            for name in ['schema.sql','worker.mjs']:
                shutil.copyfile(ROOT/name,work/name)
            config=json.loads((ROOT/'wrangler.example.json').read_text())
            config['d1_databases'][0]['database_id']='00000000-0000-4000-8000-000000000001'
            (work/'wrangler.json').write_text(json.dumps(config))
            (work/'.dev.vars').write_text('ADMIN_KEY='+key+'\n')
        env={k:v for k,v in os.environ.items() if k in ('PATH','LANG','SYSTEMROOT','TMPDIR','TEMP','TMP')}
        env.update(HOME=tmp,CI='true',WRANGLER_SEND_METRICS='false')
        if not dedicated:
            subprocess.run([cli,'d1','execute','DB','--local','--file=schema.sql'],
                       cwd=work,env=env,timeout=45,check=True)
        with closing(socket.socket()) as sock:
            sock.bind(('127.0.0.1',0))
            port=sock.getsockname()[1]
        origin='http://127.0.0.1:'+str(port)
        opener=urllib.request.build_opener(urllib.request.ProxyHandler({}))

        def api(path,token=None,data=None,method='GET',expected=200):
            headers={'Content-Type':'application/json'}
            if token: headers['Authorization']='Bearer '+token
            request=urllib.request.Request(origin+path,data=json.dumps(data).encode() if data else None,
                                           headers=headers,method=method)
            try:
                response=opener.open(request,timeout=3)
            except urllib.error.HTTPError as e:
                response=e
            with response:
                assert response.status==expected,(method,path,response.status)
                assert 'no-store' in response.headers['Cache-Control']
                assert 'frame-ancestors' in response.headers['Content-Security-Policy']
                raw=response.read()
                assert key.encode() not in raw
                return json.loads(raw) if path.startswith('/v1/') else raw

        with (work/'dev.log').open('w') as log:
            proc=subprocess.Popen([cli,'dev','--local','--ip','127.0.0.1','--port',str(port)],
                                  cwd=work,env=env,stdout=log,stderr=subprocess.STDOUT,start_new_session=True)
            try:
                for _ in range(100):
                    if proc.poll() is not None:
                        raise RuntimeError('The local Worker stopped during startup')
                    try:
                        html=api('/',expected=404 if dedicated else 200)
                        break
                    except urllib.error.URLError:
                        time.sleep(0.2)
                else:
                    raise TimeoutError('The local Worker did not start')
                if dedicated:
                    api('/admin.js',expected=404)
                else:
                    assert b'Central do jogador' in html
                    assert b'Exportar' in html and b'openomsi.support.v1' in api('/admin.js')
                    assert b'--amber:' in api('/admin.css')
                api('/v1/admin',expected=401)
                assert api('/v1/admin',key)['totals']['total']==0
                owner=secrets.token_hex(32)
                data=dict(id=secrets.token_hex(16),version='2.2.3.6',kind='idea',locale='pt',
                          title='Aviso de teste',body='Sinalizar a parada',stage='',code='')
                assert api('/v1/items',owner,data,'POST')['status']=='review'
                first=api('/v1/admin?kind=idea',key)['items'][0]
                assert first['id']==data['id'] and 'owner_hash' not in first
                change=dict(revision=1,response='Incluída na atualização de teste.',status='shipped',release='2.2.3.7')
                api('/v1/admin/'+data['id'],key,change,'PATCH')
                path='/v1/items/'+data['id']
                api(path,secrets.token_hex(32),expected=404)
                assert api(path,owner)['response']==change['response']
                cleanup={'items':[{'id':data['id'],'revision':2}]}
                assert api('/v1/admin/closed',key,cleanup,'DELETE')['removed']==1
                assert api('/v1/admin',key)['totals']['total']==0
                assert api(path,owner)['release']=='2.2.3.7'
                api(path,owner,method='DELETE')
                assert api('/v1/admin',key)['totals']['total']==0
                print('Local Worker passed', 'private SQLite' if dedicated else 'D1', 'authentication, receipt, decision and deletion')
            except Exception:
                log.flush()
                print((work/'dev.log').read_text(errors='replace').replace(key,'<redacted>')[-1800:])
                raise
            finally:
                if proc.poll() is None:
                    os.killpg(proc.pid,signal.SIGTERM)
                proc.wait(timeout=15)


if __name__=='__main__':
    local_check()
