'use strict'
;(() => {
  const $ = id => document.getElementById(id)
  const all = selector => document.querySelectorAll(selector)
  const steps = {review:'Em análise',planned:'Planejada',doing:'Em desenvolvimento',shipped:'Incluída',declined:'Recusada'}
  const actions = {review:'Em análise',planned:'Aceitar e planejar',doing:'Em desenvolvimento',shipped:'Incluir em versão',declined:'Recusar'}
  const stages = {activation:'Ativação',backup:'Backup',update:'Atualização',multiplayer:'Multiplayer',trip:'Preparação da viagem',launch:'Inicialização',config:'Configuração',game:'Simulador'}
  const codes = {permission:'Acesso negado',missing:'Arquivo ausente',timeout:'Tempo esgotado',connection:'Falha de conexão',invalid:'Dados inválidos',failure:'Falha na operação',exit:'Encerramento inesperado',
    disk_full:'Disco sem espaço',in_use:'Arquivo em uso',bad_image:'Binário incompatível',missing_runtime:'Biblioteca ausente',
    access_violation:'Violação de acesso à memória',no_memory:'Memória insuficiente',refused:'Conexão recusada'}
  const locales = {pt:'Português',en:'Inglês',de:'Alemão',fr:'Francês',es:'Espanhol',ru:'Russo'}
  const panel = document.querySelector('.workspace')
  const mobile = matchMedia('(max-width:950px)')
  const icon = id => {
    const svg = document.createElementNS('http://www.w3.org/2000/svg','svg')
    const use = document.createElementNS(svg.namespaceURI,'use')
    use.setAttribute('href','#'+id)
    svg.append(use)
    return svg
  }
  const date = (stamp,short=false) => new Date(stamp*1000).toLocaleString('pt-BR',short ?
    {day:'2-digit',month:'short'} : {dateStyle:'short',timeStyle:'short'})
  const label = x => x.kind==='idea'?'Sugestão':'Falha'
  const title = x => x.kind==='idea'?x.title:stages[x.stage]+' · '+codes[x.code]
  const number = x => '#'+x.id.slice(0,8).toUpperCase()
  const span = (text,style='') => {
    const node=document.createElement('span')
    node.className=style
    node.textContent=text
    return node
  }
  const badge = x => span(steps[x.status]+(x.release?' · v'+x.release:''),'badge '+x.status)
  let key='', items=[], current=null, choice='', kind='', dirty=false, saving=false, timer, searchTimer, pending
  let totals={}, lockedAt=0
  function flash(text,error=false) {
    clearTimeout(timer)
    $('notice').hidden=!text
    $('notice').className=error?'error':''
    $('notice').textContent=text
    timer=setTimeout(()=>$('notice').hidden=true,error?8500:3800)
  }
  function lock() {
    pending?.abort()
    clearTimeout(searchTimer)
    key=kind=choice=lastFilter=lastSearch=''
    items=[]
    current=null
    dirty=saving=false
    $('desk').hidden=$('logout').hidden=true
    $('access').hidden=false
    $('login').reset()
    for(const id of ['search','filter','reply','release']) $(id).value=''
    for(const id of ['summary','message','list','title','info','badge','number','diagnostic']) $(id).replaceChildren()
    panel.classList.remove('shown')
    $('key').focus()
    flash('')
  }
  function abandon() {
    if(saving) return false
    if(!dirty || confirm('Descartar a resposta que ainda não foi salva?')) {
      dirty=false
      return true
    }
    return false
  }
  async function api(url,data) {
    pending?.abort()
    const controller=pending=new AbortController()
    const timeout=setTimeout(()=>controller.abort('timeout'),15000)
    try {
      const res=await fetch('/v1/admin'+url,{
        signal:controller.signal,cache:'no-store',redirect:'error',credentials:'omit',
        method:data?'PATCH':'GET',
        headers:{authorization:'Bearer '+key,...(data?{'content-type':'application/json'}:{})},
        body:data?JSON.stringify(data):undefined
      })
      if(res.status===401) { lock(); flash('Chave inválida ou acesso encerrado.',true); return }
      if(!res.ok) {
        const errors={400:'Confira o texto e a versão informada.',409:'O pedido mudou ou foi excluído. Copie sua resposta e atualize a lista.',429:'Muitas consultas. Tente de novo em um minuto.',503:'A configuração do serviço ainda está incompleta.'}
        flash(errors[res.status]||'O servidor não conseguiu concluir a operação.',true)
        return
      }
      const value=await res.json()
      if(controller===pending&&!controller.signal.aborted) return value
    } catch {
      if(!controller.signal.aborted||controller.signal.reason==='timeout') flash('Sem confirmação do servidor. Verifique a conexão e atualize a lista.',true)
    } finally {
      clearTimeout(timeout)
      if(controller===pending) pending=null
    }
  }
  function counts() {
    const {total,waiting,doing,shipped}=totals
    $('summary').textContent=total+(total===1?' pedido':' pedidos')+'   ·   '+waiting+' em análise   ·   '+doing+' em desenvolvimento   ·   '+shipped+' em '+(shipped===1?'versão publicada':'versões publicadas')
  }
  function renderList() {
    $('list').replaceChildren()
    for(const x of items) {
      const row=document.createElement('button')
      row.className='entry'
      row.setAttribute('aria-current',String(current?.id===x.id))
      row.dataset.id=x.id
      const top=span('','entryHead'), name=span('',x.kind), subject=document.createElement('strong'), foot=span('','entryFoot')
      name.append(icon(x.kind),label(x))
      top.append(name,span(date(x.created,true)))
      subject.dir='auto'
      subject.textContent=title(x)
      foot.append(badge(x),span(number(x)))
      row.append(top,subject,foot)
      row.onclick=()=>{ if(abandon()) select(x,true) }
      $('list').append(row)
    }
  }
  function mark() {
    for(const b of all('#choices button')) b.setAttribute('aria-pressed',String(b.dataset.value===choice))
    const shipped=choice==='shipped', declined=choice==='declined'
    $('releaseLine').hidden=!shipped
    $('release').required=shipped
    $('reply').required=declined
    $('replyCaption').textContent=declined?'Motivo da recusa':'Resposta ao jogador'
    $('reply').placeholder=declined?'Explique o que impede a inclusão da ideia.':'Escreva uma mensagem que o jogador verá no Setup…'
    $('note').textContent=shipped?'Informe a versão que já foi publicada.':declined?'Explique sua decisão em pelo menos 5 caracteres.':'O jogador verá a decisão em Meus pedidos.'
    changed()
  }
  function changed() {
    $('count').textContent=$('reply').value.length+' / 1200'
    $('reply').setCustomValidity('')
    $('release').setCustomValidity('')
    dirty=!!current && (current.status!==choice||current.response!==$('reply').value||(choice==='shipped'&&current.release!==$('release').value))
    $('save').disabled=!dirty||saving
  }
  function select(x,open=false) {
    current=x
    $('blank').hidden=!!items.length
    $('detail').hidden=!x
    panel.classList.toggle('shown',!!x&&open)
    for(const row of all('.entry')) row.setAttribute('aria-current',String(row.dataset.id===x?.id))
    if(!x) return
    $('number').textContent=label(x)+'  '+number(x)
    $('title').textContent=title(x)
    $('badge').replaceChildren(badge(x))
    $('info').textContent=date(x.created)+'   ·   '+locales[x.locale]+'   ·   v'+x.version
    $('message').textContent=x.kind==='idea'?x.body:'Relatório automático autorizado pelo jogador. O Setup registrou a etapa da falha e o código de erro.'
    $('diagnostic').hidden=x.kind!=='fault'
    $('diagnostic').replaceChildren()
    if(x.kind==='fault') {
      for(const [name,value] of [['Etapa',x.stage],['Código',x.code]]) {
        const dt=document.createElement('dt'), dd=document.createElement('dd')
        dt.textContent=name; dd.textContent=value
        $('diagnostic').append(dt,dd)
      }
    }
    choice=x.status
    $('reply').value=x.response
    $('release').value=x.release
    $('controls').disabled=false
    mark()
    if(mobile.matches&&open) { window.scrollTo(0,0); $('title').focus({preventScroll:true}) }
  }
  async function load(more=false,retain=false) {
    if(saving) return
    const params=new URLSearchParams({kind,status:$('filter').value,q:$('search').value.trim()})
    if(more&&items.length) params.set('before',items.at(-1).seq)
    const selected=retain?current?.id:null
    const opened=panel.classList.contains('shown')
    $('desk').setAttribute('aria-busy','true')
    $('more').disabled=true
    $('controls').disabled=true
    const result=await api('?'+params)
    if(pending||saving) return
    $('desk').removeAttribute('aria-busy')
    $('more').disabled=$('controls').disabled=false
    if(!result) return
    flash('')
    $('access').hidden=true
    $('desk').hidden=$('logout').hidden=false
    $('key').value=''
    for(const b of all('nav button')) b.setAttribute('aria-pressed',String(b.dataset.kind===kind))
    totals=result.totals
    counts()
    items=more?items.concat(result.items):result.items
    $('more').hidden=!result.more
    renderList()
    if(!more) {
      document.querySelector('.inbox').scrollTop=0
      select(items.find(x=>x.id===selected)||items[0]||null,retain&&opened)
    }
  }
  $('login').onsubmit=async event=>{
    event.preventDefault()
    key=$('key').value.trim()
    $('key').value=''
    $('enter').disabled=true
    lockedAt=Date.now()
    await load()
    if($('desk').hidden) key=''
    $('enter').disabled=false
  }
  $('logout').onclick=()=>{if(abandon()) lock()}
  $('back').onclick=()=>{if(abandon()) { select(current,false); document.querySelector('.entry[aria-current=true]')?.focus() }}
  $('sync').onclick=()=>{if(abandon()) load(false,true)}
  $('more').onclick=()=>load(true)
  for(const b of all('nav button')) b.onclick=()=>{
    if(abandon()) { kind=b.dataset.kind; load() }
  }
  for(const [value,word] of Object.entries(steps)) {
    $('filter').add(new Option(word,value))
    const b=document.createElement('button')
    b.type='button'; b.dataset.value=value; b.textContent=actions[value]
    b.onclick=()=>{ choice=value; mark() }
    $('choices').append(b)
  }
  let lastFilter='', lastSearch=''
  $('filter').onchange=()=>{
    if(!abandon()) { $('filter').value=lastFilter; return }
    lastFilter=$('filter').value
    load()
  }
  $('search').oninput=()=>{
    clearTimeout(searchTimer)
    if(!abandon()) { $('search').value=lastSearch; return }
    lastSearch=$('search').value
    searchTimer=setTimeout(()=>load(),300)
  }
  $('reply').oninput=$('release').oninput=changed
  $('decision').onsubmit=async event=>{
    event.preventDefault()
    if(!dirty||!current||saving) return
    const response=$('reply').value.trim(), release=choice==='shipped'?$('release').value.trim():''
    if(choice==='declined'&&[...response].length<5) {
      $('reply').setCustomValidity('Explique a recusa em pelo menos 5 caracteres.')
      $('reply').reportValidity()
      return
    }
    if(choice==='shipped'&&!/^2\.\d{1,3}(?:\.\d{1,4}){1,3}(?:-hotfix\.\d{1,3})?$/.test(release)) {
      $('release').setCustomValidity('Informe uma versão publicada, como 2.2.3.6.')
      $('release').reportValidity()
      return
    }
    clearTimeout(searchTimer)
    saving=$('controls').disabled=true
    const previous=current
    const updated=await api('/'+previous.id,{revision:previous.revision,status:choice,response,release})
    saving=$('controls').disabled=false
    if(!updated) return
    const fields={review:'waiting',doing:'doing',shipped:'shipped'}
    if(fields[previous.status]) totals[fields[previous.status]]--
    if(fields[updated.status]) totals[fields[updated.status]]++
    counts()
    dirty=false
    if($('filter').value&&$('filter').value!==updated.status) await load()
    else {
      items=items.map(x=>x.id===updated.id?updated:x)
      renderList()
      select(updated,true)
    }
    flash('Decisão salva. O jogador poderá consultar a resposta no Setup.')
  }
  $('export').onclick=()=>{
    if(!current) return
    const safe={schema:'openomsi.support.v1'}
    for(const name of ['id','kind','version','locale','stage','code','title','body','status','response','release','created','updated','revision']) safe[name]=current[name]
    const blob=new Blob([JSON.stringify(safe,null,2)+'\n'],{type:'application/json'})
    const a=document.createElement('a')
    a.download='OpenOmsi-'+current.kind+'-'+current.id.slice(0,8)+'.json'
    a.href=URL.createObjectURL(blob)
    a.click()
    setTimeout(()=>URL.revokeObjectURL(a.href),5000)
    flash('Relatório exportado. Revise o texto antes de compartilhá-lo.')
  }
  for(const event of ['keydown','pointerdown','wheel']) document.addEventListener(event,()=>lockedAt=Date.now(),{passive:true})
  setInterval(()=>{ if(key&&Date.now()-lockedAt>15*60*1000) lock() },15000)
  window.addEventListener('pagehide',lock)
  window.addEventListener('beforeunload',e=>{if(dirty||saving){e.preventDefault();e.returnValue=true}})
  $('key').focus()
})()
