import { timingSafeEqual } from 'node:crypto'

const statuses = ['review', 'planned', 'doing', 'shipped', 'declined']
const stages = ['activation','backup','update','multiplayer','trip','launch','config','game']
const codes = ['permission','missing','timeout','connection','invalid','failure','exit',
  'disk_full','in_use','bad_image','missing_runtime','access_violation','no_memory','refused']
const build = /^2\.\d{1,3}(?:\.\d{1,4}){1,3}(?:-hotfix\.\d{1,3})?$/
const fields = 'seq,id,kind,locale,version,title,body,stage,code,status,response,release,revision,created,updated'
const security = {
  'cache-control':'private, no-store', 'x-content-type-options':'nosniff',
  'referrer-policy':'no-referrer', 'x-frame-options':'DENY',
  'content-security-policy':"default-src 'self'; connect-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
}
const json = (value, status=200) => Response.json(value, {status, headers:security})
const fail = status => json({error: status}, status)
const enc = new TextEncoder()
const digest = async s => Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',enc.encode(s))), v=>v.toString(16).padStart(2,'0')).join('')
const clean = (x,min,max) => typeof x==='string' && x.trim().length>=min && [...x].length<=max &&
  !/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f\u202a-\u202e\u2066-\u2069]/u.test(x)
const exact = (x,keys) => x && typeof x==='object' && !Array.isArray(x) &&
  Object.keys(x).length===keys.length && keys.every(k=>Object.hasOwn(x,k))

async function body(req) {
  if (req.headers.get('content-type')?.split(';')[0]!=='application/json' ||
      !req.body || +req.headers.get('content-length')>12288) return null
  const reader=req.body.getReader()
  const data=new Uint8Array(12288)
  let n=0
  for (;;) {
    const {done,value}=await reader.read()
    if (done) break
    if (value.length>data.length-n) { await reader.cancel(); return null }
    data.set(value,n)
    n+=value.length
  }
  try { return JSON.parse(new TextDecoder('utf-8',{fatal:true}).decode(data.subarray(0,n))) }
  catch { return null }
}
function validTicket(v) {
  if (!exact(v,['id','kind','locale','version','title','body','stage','code']) ||
      !/^[a-f0-9]{32}$/.test(v.id) || typeof v.id!=='string' || !['pt','en','de','es','fr','ru'].includes(v.locale) ||
      typeof v.version!=='string' || !build.test(v.version)) return false
  if (v.kind==='fault') return v.title==='' && v.body==='' && stages.includes(v.stage) && codes.includes(v.code)
  return v.kind==='idea' && v.stage==='' && v.code==='' && clean(v.title,3,80) && !/[\r\n]/.test(v.title) && clean(v.body,8,2000)
}
async function route(req,env) {
  const url=new URL(req.url)
  const path=url.pathname
  if (!path.startsWith('/v1/')) {
    if (req.method!=='GET' || !['/','/admin.js','/admin.css'].includes(path)) return fail(404)
    if (!env.ASSETS) return fail(404)
    const asset=await env.ASSETS.fetch(req)
    const result=new Response(asset.body,asset)
    for (const [k,v] of Object.entries(security)) result.headers.set(k,v)
    return result
  }
  // A private console can hold the service secret. That deployment receives
  // only its verifier and serves no public console assets.
  const verifier=env.ADMIN_KEY_SHA256
  if (!env.DB || !env.LIMIT || (verifier
      ? !/^[0-9a-f]{64}$/.test(verifier) || env.ADMIN_KEY
      : !env.ADMIN_KEY || enc.encode(env.ADMIN_KEY).length<32)) return fail(503)
  const auth=req.headers.get('authorization')||''
  const key=auth.startsWith('Bearer ')? auth.slice(7) : ''
  const admin=path==='/v1/admin'||path.startsWith('/v1/admin/')
  const ip=req.headers.get('cf-connecting-ip')||'local'
  if (!(await env.LIMIT.limit({key:(admin?'admin/':'app/')+ip})).success) return fail(429)
  const db=env.DB
  const now=Math.floor(Date.now()/1000)
  if (admin) {
    if (!key || key.length>256 || !timingSafeEqual(enc.encode(await digest(key)),enc.encode(verifier||await digest(env.ADMIN_KEY)))) return fail(401)
    if (path==='/v1/admin' && req.method==='GET') {
      const before=Number(url.searchParams.get('before')||Number.MAX_SAFE_INTEGER)
      const status=url.searchParams.get('status')||''
      const kind=url.searchParams.get('kind')||''
      const q=(url.searchParams.get('q')||'').trim()
      if (!Number.isSafeInteger(before)||before<1||(status&&!statuses.includes(status))||
          (kind&&!['idea','fault'].includes(kind))||!clean(q,0,80)) return fail(400)
      const where=["(title<>'' OR stage<>'')",'seq < ?'], values=[before]
      if (status) { where.push('status=?'); values.push(status) }
      if (kind) { where.push('kind=?'); values.push(kind) }
      if (q) {
        where.push("instr(lower(id||' '||title||' '||body||' '||stage||' '||code),lower(?))>0")
        values.push(q)
      }
      const {results}=await db.prepare('SELECT '+fields+' FROM requests WHERE '+where.join(' AND ')+' ORDER BY seq DESC LIMIT 41').bind(...values).all()
      const totals=await db.prepare("SELECT count(*) AS total, count(CASE WHEN status='review' THEN 1 END) AS waiting, count(CASE WHEN status='doing' THEN 1 END) AS doing, count(CASE WHEN status='shipped' THEN 1 END) AS shipped FROM requests WHERE title<>'' OR stage<>''").first()
      return json({items:results.slice(0,40), more:results.length>40, totals})
    }
    // Remove the reviewed content from the inbox. A player who has been
    // offline still needs the last decision, including the reason or release.
    if (path==='/v1/admin/closed' && req.method==='DELETE') {
      const v=await body(req)
      if (!exact(v,['items']) || !Array.isArray(v.items) || !v.items.length || v.items.length>40 ||
          !v.items.every(i=>exact(i,['id','revision']) && typeof i.id==='string' &&
             /^[0-9a-f]{32}$/.test(i.id) && Number.isSafeInteger(i.revision) && i.revision>0)) return fail(400)
      const pairs=v.items.map(()=>'(id=? AND revision=?)').join(' OR ')
      const {results}=await db.prepare(
        "UPDATE requests SET title='',body='',stage='',code='' WHERE status IN ('declined','shipped') "+
        "AND (title<>'' OR stage<>'') AND ("+pairs+") RETURNING id"
      ).bind(...v.items.flatMap(i=>[i.id,i.revision])).all()
      return json({removed:results.length})
    }
    const match=path.match(/^\/v1\/admin\/([a-f0-9]{32})$/)
    if (!match || req.method!=='PATCH') return fail(404)
    const v=await body(req)
    if (!exact(v,['revision','status','response','release']) || !Number.isSafeInteger(v.revision) ||
        !statuses.includes(v.status) || !clean(v.response,v.status==='declined'?5:0,1200) ||
        typeof v.release!=='string' || (v.status==='shipped'?!build.test(v.release):v.release!=='')) return fail(400)
    const updated=await db.prepare('UPDATE requests SET status=?,response=?,release=?,updated=?,revision=revision+1 WHERE id=? AND revision=? AND (length(title)>0 OR length(stage)>0) RETURNING '+fields)
      .bind(v.status,v.response.trim(),v.release,now,match[1],v.revision).first()
    return updated ? json(updated) : fail(409)
  }
  if (!/^[0-9a-f]{64}$/.test(key)) return fail(401)
  const owner=await digest(key)
  let id
  if (path==='/v1/items' && req.method==='POST') {
    const v=await body(req)
    if (!validTicket(v)) return fail(400)
    id=v.id
    // A retry after an interrupted response must return the original receipt.
    await db.prepare('INSERT INTO requests(id,owner_hash,kind,locale,version,title,body,stage,code,created,updated) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING')
      .bind(id,owner,v.kind,v.locale,v.version,v.title.trim(),v.body.trim(),v.stage,v.code,now,now).run()
  } else {
    const match=path.match(/^\/v1\/items\/([a-f0-9]{32})$/)
    if (!match) return fail(404)
    id=match[1]
    if (req.method==='DELETE') {
      await db.prepare('DELETE FROM requests WHERE id=? AND owner_hash=?').bind(id,owner).run()
      return json({deleted:true})
    }
    if (req.method!=='GET') return fail(405)
  }
  const item=await db.prepare('SELECT id,status,response,release,revision,updated FROM requests WHERE id=? AND owner_hash=?').bind(id,owner).first()
  return item ? json(item) : fail(404)
}

export default {
  async fetch(req,env) {
    try { return await route(req,env) }
    catch { return fail(500) }
  },
  async scheduled(_,env) {
    const now=Math.floor(Date.now()/1000)
    await env.DB.prepare("DELETE FROM requests WHERE (kind='fault' AND created<?) OR (kind='idea' AND updated<?)")
      .bind(now-90*86400,now-365*86400).run()
  }
}
