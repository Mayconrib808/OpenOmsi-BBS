import {randomBytes} from 'node:crypto'
import assert from 'node:assert/strict'

const origin='https://openomsi-bbs-central.maycongamesmaximo.workers.dev'
const id=randomBytes(16).toString('hex')
const owner=randomBytes(32).toString('hex')

async function request(method,path,key,expected,data) {
  const res=await fetch(origin+'/v1/'+path,{method,redirect:'error',signal:AbortSignal.timeout(15000),
    headers:{'content-type':'application/json',...(key?{authorization:'Bearer '+key}:{})},
    body:data?JSON.stringify(data):undefined})
  assert.equal(res.status,expected,'Unexpected HTTP '+res.status+' for '+method)
  const reply=await res.json()
  assert.ok(!JSON.stringify(reply).includes(owner))
  return reply
}

await request('GET','admin',null,401)
const path='items/'+id
try {
  const result=await request('POST','items',owner,200,{
    id,kind:'idea',locale:'pt',version:'2.2.3.6',title:'Teste de integração',body:'Registro temporário para verificação.',stage:'',code:''
  })
  assert.equal(result.status,'review')
  await request('GET',path,randomBytes(32).toString('hex'),404)
  assert.equal((await request('GET',path,owner,200)).id,id)
} finally {
  await request('DELETE',path,owner,200)
}
await request('GET',path,owner,404)
console.log('Confirmed live access control, receipt, ownership, and deletion of the single test item.')
