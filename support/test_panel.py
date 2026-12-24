"""Exercise the actual Worker routes, SQLite schema and browser UI with fictitious records."""
import json
import os
from pathlib import Path
import shutil
import subprocess
from urllib.request import Request, urlopen

from playwright.sync_api import sync_playwright, expect

ROOT = Path(__file__).resolve().parent
PICS = os.environ.get('PANEL_PREVIEWS')
CHROME = shutil.which('google-chrome') or shutil.which('chromium')


def exercise(browser, origin, key):
    page = browser.new_page(viewport={'width': 1380, 'height': 930}, locale='pt-BR')
    errors = []
    page.on('pageerror', lambda error: errors.append(str(error)))
    page.on('request', lambda request: errors.append('external request') if not request.url.startswith(origin + '/') else None)
    page.set_default_timeout(5000)
    by = page.locator
    page.goto(origin)
    if PICS:
        Path(PICS).mkdir(parents=True, exist_ok=True)
        page.screenshot(path=Path(PICS) / 'login.png')
    by('#key').fill('invalid')
    by('#enter').click()
    expect(by('#notice')).to_contain_text('inválida')
    expect(by('#desk')).to_be_hidden()
    by('#key').fill(key)
    by('#enter').click()
    expect(by('.entry')).to_have_count(6)
    expect(by('#title')).to_contain_text('cadeirantes')
    assert page.evaluate('localStorage.length + sessionStorage.length') == 0
    assert key not in page.content() and key not in page.url
    by('[data-value=planned]').click()
    by('#reply').fill('Aceitamos a ideia. Vamos testar o aviso no MAN NL/NG.')
    if PICS:
        page.screenshot(path=Path(PICS) / 'painel.png', full_page=True)
    by('#save').click()
    expect(by('#badge')).to_contain_text('Planejada')
    by('[data-value=doing]').click()
    by('#save').click()
    expect(by('#badge')).to_contain_text('Em desenvolvimento')
    by('[data-value=shipped]').click()
    by('#save').click()
    expect(by('#release')).to_be_focused()
    by('#release').fill('2.2.3.7')
    by('#save').click()
    expect(by('#badge')).to_contain_text('2.2.3.7')
    by('#sync').click()
    expect(by('#desk')).not_to_have_attribute('aria-busy','true')
    expect(by('#badge')).to_contain_text('2.2.3.7')
    by('[data-kind=fault]').click()
    expect(by('.entry')).to_have_count(1)
    expect(by('#diagnostic')).to_contain_text('connection')
    with page.expect_download() as downloading:
        by('#export').click()
    report = json.loads(downloading.value.path().read_bytes())
    assert report['kind'] == 'fault' and report['stage'] == 'multiplayer'
    assert {'seq','owner','owner_hash','secret','ip'}.isdisjoint(report) and key not in json.dumps(report)
    by('[data-kind=idea]').click()
    expect(by('.entry')).to_have_count(5)
    by('#search').fill('empresa')
    expect(by('.entry')).to_have_count(1)
    by('[data-value=declined]').click()
    by('#reply').fill('x')
    by('#save').click()
    expect(by('#reply')).to_be_focused()
    by('#reply').fill('A empresa já pode ser selecionada no perfil.')
    by('#save').click()
    expect(by('#badge')).to_contain_text('Recusada')
    by('#search').fill('')
    expect(by('.entry')).to_have_count(5)
    by('#filter').select_option('declined')
    expect(by('.entry')).to_have_count(2)
    by('#filter').select_option('')
    expect(by('.entry')).to_have_count(5)
    # Untrusted player text must remain text in the inbox, detail and export.
    data = dict(kind='idea', id='5'*32, title='<b>exemplo de texto</b>', version='2.2.3.6',
                body='<img src=x onerror="throw Error()">', stage='', code='',locale='pt')
    req = Request(origin+'/v1/items', data=json.dumps(data).encode(),
                  headers={'Authorization':'Bearer '+'a'*64,'Content-Type':'application/json'})
    with urlopen(req,timeout=5) as res:
        assert res.status==200
    by('#sync').click()
    expect(by('.entry')).to_have_count(6)
    by('.entry').first.click()
    assert by('#title').inner_text()==data['title'] and by('#message').inner_text()==data['body']
    expect(by('article img, .entry b')).to_have_count(0)
    page.set_viewport_size({'width':390,'height':844})
    by('#back').click()
    by('.entry').nth(1).click()
    expect(by('#title')).to_contain_text('cadeirantes')
    for width in [320,360,390,768,980,1280]:
        page.set_viewport_size({'width':width,'height':844})
        assert page.evaluate('document.documentElement.scrollWidth<=window.innerWidth'), width
        if PICS and width==390:
            page.screenshot(path=Path(PICS)/'mobile.png',full_page=True)
    by('#logout').click()
    expect(by('#desk')).to_be_hidden()
    assert not by('#reply').input_value() and by('#list').inner_text()==''
    assert not errors, errors
    print('PASS access, review, approval, version, export, refusal, search, filters, escaping, layout, logout')


def main():
    with subprocess.Popen(['node','local.mjs'],cwd=ROOT,stdout=subprocess.PIPE,text=True) as app:
        try:
            origin=app.stdout.readline().strip()
            key=app.stdout.readline().strip()
            assert origin.startswith('http://127.0.0.1:') and len(key)==64
            with sync_playwright() as pw:
                browser=pw.chromium.launch(executable_path=CHROME)
                try:
                    exercise(browser,origin,key)
                finally:
                    browser.close()
        finally:
            app.terminate()


if __name__=='__main__':
    main()
