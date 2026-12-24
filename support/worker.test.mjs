import { test } from 'node:test'
import assert from 'node:assert/strict'
import { DatabaseSync } from 'node:sqlite'
import { readFileSync } from 'node:fs'
import app from './worker.mjs'
import { randomBytes } from 'node:crypto'

const id='2'.repeat(32), owner='a'.repeat(64), admin=randomBytes(32).toString('hex')
const ticket={kind:'idea',id,version:'2.2.3.6',locale:'pt',title:'Parada acessível',body:'Avisar quando o espaço estiver livre.',stage:'',code:''}
const fault={...ticket,kind:'fault',stage:'multiplayer',code:'connection',title:'',body:''}
function fixture(t) {
  const db=new DatabaseSync(':memory:')
  t.after(()=>db.close())
  db.exec(readFileSync(new URL('schema.sql',import.meta.url),'utf8'))
  const env={ADMIN_KEY:admin,LIMIT:{limit:async()=>({success:true})},
    DB:{prepare(sql){return {bind(...args){return {
      first:()=>db.prepare(sql).get(...args), run:()=>db.prepare(sql).run(...args), all:()=>({results:db.prepare(sql).all(...args)})
    }},first:()=>db.prepare(sql).get()}}}}
  const call=async (method,path,token,data,status=200)=>{
    const response=await app.fetch(new Request('https://test.invalid/v1/'+path,{method,
      headers:{authorization:'Bearer '+token,'content-type':'application/json'},
      body:data?JSON.stringify(data):undefined}),env)
    assert.equal(response.status,status,method+' '+path)
    assert.match(response.headers.get('cache-control'),/no-store/)
    return response.json()
  }
  return {env,db,call}
}
test('one suggestion, private receipt, review, release and deletion',async t=>{
  const {call}=fixture(t)
  const item=await call('POST','items',owner,ticket)
  assert.equal(item.status,'review')
  assert.deepEqual(await call('POST','items',owner,ticket),item)
  await call('GET','items/'+id,'9'.repeat(64),null,404)
  await call('GET','admin',owner,null,401)
  const list=await call('GET','admin?kind=idea&status=review&q=acess',admin)
  assert.equal(list.items.length,1)
  assert.equal(list.items[0].body,ticket.body)
  assert.equal(list.totals.waiting,1)
  assert.ok(!JSON.stringify(list).includes('owner_hash'))
  let revision=1
  for (const status of ['planned','doing','shipped']) {
    const release=status==='shipped'?'2.2.3.7':''
    const decision={revision,status,response:'Obrigado pelo relato!',release}
    await call('PATCH','admin/'+id,admin,decision)
    await call('PATCH','admin/'+id,admin,decision,409)
    const next=await call('GET','items/'+id,owner)
    assert.equal(next.revision,++revision)
    assert.equal(next.status,status)
    assert.equal(next.release,release)
    assert.equal(next.response,decision.response)
  }
  await call('DELETE','items/'+id,owner)
  await call('GET','items/'+id,owner,null,404)
})
test('a refusal needs a reason and a delivered item needs a version',async t=>{
  const {call}=fixture(t)
  await call('POST','items',owner,ticket)
  const decision={revision:1,status:'declined',response:'',release:''}
  await call('PATCH','admin/'+id,admin,decision,400)
  await call('PATCH','admin/'+id,admin,{...decision,status:'shipped'},400)
  await call('PATCH','admin/'+id,admin,{...decision,response:'O ônibus não tem esse recurso.'})
  assert.equal((await call('GET','items/'+id,owner)).status,'declined')
})
test('diagnostics contain only predefined technical fields and expire',async t=>{
  const {call,db,env}=fixture(t)
  for (const v of [{...fault,body:'private'},{...fault,extra:'private'},{...fault,stage:'secret'},
      {...fault,code:'raw text'},{...fault,version:'C:/Private'},{...ticket,body:'x'.repeat(2001)}])
    await call('POST','items',owner,v,400)
  await call('POST','items',owner,fault)
  assert.equal((await call('GET','admin?kind=fault',admin)).items[0].stage,'multiplayer')
  db.exec('UPDATE requests SET created=0')
  await app.scheduled(null,env)
  assert.equal((await call('GET','admin',admin)).totals.total,0)
})
test('disabled without credentials, bounded by the rate limiter',async t=>{
  const {call,env}=fixture(t)
  env.LIMIT.limit=async()=>({success:false})
  await call('POST','items',owner,ticket,429)
  env.ADMIN_KEY=''
  await call('GET','admin',admin,null,503)
})

test('service-only endpoints require the original key, never the verifier',async t=>{
  const {env,call}=fixture(t)
  const {createHash}=await import('node:crypto')
  env.ADMIN_KEY_SHA256=createHash('sha256').update(admin).digest('hex')
  await call('GET','admin',admin,null,503)
  delete env.ADMIN_KEY
  await call('GET','admin',env.ADMIN_KEY_SHA256,null,401)
  await call('GET','admin',admin)
  assert.equal((await app.fetch(new Request('https://test.invalid/'),env)).status,404)
  env.ADMIN_KEY_SHA256='bad'
  await call('POST','items',owner,ticket,503)
})

test('team cleanup only clears selected, unchanged closed items and keeps the player receipt',async t=>{
  const {call,db}=fixture(t)
  const other='f'.repeat(32)
  await call('POST','items',owner,ticket)
  await call('POST','items',owner,{...fault,id:other})
  const items=[{id,revision:1},{id:other,revision:1}]
  await call('DELETE','admin/closed',owner,{items},401)
  await call('DELETE','admin/closed',admin,{items:[]},400)
  await call('DELETE','admin/closed',admin,{items:Array(41).fill(items[0])},400)
  assert.equal((await call('DELETE','admin/closed',admin,{items})).removed,0)
  const decision={revision:1,status:'declined',response:'Precisamos de mais testes.',release:''}
  await call('PATCH','admin/'+id,admin,decision)
  assert.equal((await call('DELETE','admin/closed',admin,{items})).removed,0)
  items[0].revision=2
  assert.equal((await call('DELETE','admin/closed',admin,{items})).removed,1)
  const remaining=await call('GET','admin',admin)
  assert.equal(remaining.totals.total,1)
  assert.equal(remaining.items[0].id,other)
  assert.equal(db.prepare('SELECT body FROM requests WHERE id=?').get(id).body,'')
  assert.equal((await call('GET','items/'+id,owner)).response,decision.response)
  await call('PATCH','admin/'+id,admin,{...decision,revision:2},409)
  await call('DELETE','items/'+id,owner)
  await call('GET','items/'+id,owner,null,404)
})
