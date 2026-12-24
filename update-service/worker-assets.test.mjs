import test from 'node:test';
import assert from 'node:assert/strict';
import worker from './worker-assets.mjs';
const hash='a'.repeat(64);
let reads=0;
const env={ASSETS:{async fetch(r){reads++;return new Response(r.method==='HEAD'?null:'MZ',{headers:{'Content-Length':'2'}});}}};
test('health, manifest and binary work with existing assets permissions',async()=>{
 const health=await worker.fetch(new Request('https://updates.example/health'),env);assert.equal((await health.json()).schema,1);
 const stable=await worker.fetch(new Request('https://updates.example/stable.json'),env);assert.equal(stable.headers.get('cache-control'),'no-store');
 const exe=await worker.fetch(new Request(`https://updates.example/packages/${hash}.exe`),env);assert.equal(await exe.text(),'MZ');assert.match(exe.headers.get('cache-control'),/immutable/);
 const head=await worker.fetch(new Request(`https://updates.example/packages/${hash}.exe`,{method:'HEAD'}),env);assert.equal(await head.text(),'');
 const part=await worker.fetch(new Request(`https://updates.example/packages/${hash}.bin`),env);assert.equal(part.status,200);assert.match(part.headers.get('cache-control'),/immutable/);assert.match(part.headers.get('content-disposition'),/Coop-parte.bin/);
 const partHead=await worker.fetch(new Request(`https://updates.example/packages/${hash}.bin`,{method:'HEAD'}),env);assert.equal(await partHead.text(),'');
});
test('no arbitrary files or publishing endpoint is exposed',async()=>{
 reads=0;
 for(const [path,method,status] of [['/private-key.json','GET',404],['/stable.json?token=x','GET',404],[`/packages/${hash}.bin?token=x`,'GET',404],['/packages/invalid.bin','GET',404],['/stable.json','PUT',405]]) { assert.equal((await worker.fetch(new Request(`https://updates.example${path}`,{method}),env)).status,status); }
 assert.equal(reads,0);
});

test('resume immutable packages when the backing store ignores Range',async()=>{
 for(const ext of ['bin','exe']) for(const offset of [0,2,3,5,7,8]) {
  const req=new Request('https://updates.example/packages/'+hash+'.'+ext,{headers:{Range:'bytes='+offset+'-'}});
  const stream=new ReadableStream({start(controller){
   for(const chunk of ['ab','cde','fg']) controller.enqueue(new TextEncoder().encode(chunk));
   controller.close();
  }});
  const result=await worker.fetch(req,{ASSETS:{fetch:async()=>new Response(stream,{headers:{'content-length':'7'}})}});
  if(offset>=7) {
   assert.equal(result.status,416);
   assert.equal(result.headers.get('content-range'),'bytes */7');
   continue;
  }
  assert.equal(result.status,206);
  assert.equal(result.headers.get('content-range'),'bytes '+offset+'-6/7');
  assert.equal(result.headers.get('content-length'),String(7-offset));
  assert.equal(await result.text(),'abcdefg'.slice(offset));
 }
});
test('preserve partial responses from the asset store without slicing twice',async()=>{
 const request=new Request('https://updates.example/packages/'+hash+'.bin',{headers:{Range:'bytes=3-'}});
 const result=await worker.fetch(request,{ASSETS:{fetch:async()=>new Response('defg',{status:206,headers:{'content-length':4,'content-range':'bytes 3-6/7'}})}});
 assert.equal(result.status,206);
 assert.equal(result.headers.get('content-range'),'bytes 3-6/7');
 assert.equal(await result.text(),'defg');
});
