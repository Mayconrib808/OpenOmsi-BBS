import { test } from 'node:test';
import assert from 'node:assert/strict';
import { RoomProtocol, validWeather } from '../src/room.js';
class Storage {
  data=new Map();
  async get(key){if(Array.isArray(key))return new Map(key.filter(k=>this.data.has(k)).map(k=>[k,structuredClone(this.data.get(k))]));return structuredClone(this.data.get(key));}
  async put(key,value){this.data.set(key,structuredClone(value));}
  async delete(key){this.data.delete(key);}
  async transaction(fn){return fn(this);}
}
const base='https://directory.example/rooms/0123456789abcdef0123456789abcdef';
const key='a'.repeat(64);
function profile(){return{schema_version:1,company_id:'transfort-br',company_name:'Transfort',protocol:6,directory_url:base,packages:[],sessions:[{id:'map-a',server_url:'http://127.0.0.1:27025'},{id:'map-b',server_url:'http://127.0.0.1:27026'}]};}
function fixture(){let now=100000;const room=new RoomProtocol(new Storage(),key,()=>now);return{room,setNow:n=>now=n,call:async(path,method='GET',body=null,auth=false)=>room.fetch(new Request(base+path,{method,headers:{...(auth?{Authorization:`Bearer ${key}`}:{})},...(body?{body:JSON.stringify(body)}:{})}))};}
test('all Bridge protocols publish, heartbeat, wake and rotate tunnels without rewriting metadata',async()=>{
 const {call}=fixture();
 for(const [protocol,openomsi_version] of [
  [6,'0.3.46'],[7,'0.3.46'],[14,'0.3.46'],[15,'0.3.46'],
  [16,'0.3.47'],[17,'0.3.49'],[17,'0.3.52'],[18,'0.3.60'],[18,'0.3.60.1'],[20,'0.3.64']
 ]){
  const p={...profile(),protocol,openomsi_version};
  assert.equal((await call('/publish','POST',p,true)).status,200,`publish P${protocol}`);
  assert.deepEqual(await(await call('/profile')).json(),p);
  assert.equal((await call('/heartbeat','POST',{sessions:[{session_id:'map-a',state:'offline',players:0},{session_id:'map-b',state:'disabled',players:0}]},true)).status,200);
  const wake=await(await call('/wake','POST',{session_id:'map-a'})).json();
  assert.equal(wake.host_online,true);
  const demands=await(await call('/requests','GET',null,true)).json();assert.equal(demands.requests[0].session_id,'map-a');
  p.sessions[0].server_url=`https://p${protocol}.trycloudflare.com`;
  assert.equal((await call('/publish','POST',p,true)).status,200);
  assert.equal((await call('/heartbeat','POST',{sessions:[{session_id:'map-a',state:'online',players:1,address:p.sessions[0].server_url},{session_id:'map-b',state:'disabled',players:0}]},true)).status,200);
  assert.equal((await(await call('/sessions/map-a')).json()).session.address,p.sessions[0].server_url);
  assert.equal((await(await call('/profile')).json()).protocol,protocol);
 }
});
test('unsupported or malformed protocols are rejected without replacing the existing company',async()=>{
 const {call}=fixture();const p={...profile(),protocol:16};
 assert.equal((await call('/publish','POST',p,true)).status,200);
 for(const protocol of [null,'16',16.1,'17',17.1,0,5,8,13,'18',18.1,19,'20',20.1,21,{},[]]){
  assert.equal((await call('/publish','POST',{...p,protocol},true)).status,400);
  assert.deepEqual(await(await call('/profile')).json(),p);
 }
 assert.equal((await call('/publish','POST',p)).status,401);
});
test('capabilities are read-only and expose no stored profile or private credentials',async()=>{
 const{call,room}=fixture();const r=await call('/capabilities');
 assert.equal(r.status,200);assert.equal(r.headers.get('Cache-Control'),'no-store');
 assert.deepEqual(await r.json(),{release:'directory-p20.1',supported_protocols:[6,7,14,15,16,17,18,20]});
 assert.equal((await call('/capabilities','POST',profile())).status,405);
 assert.equal(room.storage.data.size,0);
});
test('host credentials stay private and player writes cannot replace profiles',async()=>{
 const{call}=fixture();assert.equal((await call('/publish','POST',profile())).status,401);
 assert.equal((await call('/publish','POST',{...profile(),host_key:key},true)).status,400);
 assert.equal((await call('/publish','POST',profile(),true)).status,200);
 const p=await(await call('/profile')).json();assert.ok(!JSON.stringify(p).includes(key));
 assert.equal((await call('/requests')).status,401);
 assert.equal((await call('/publish','POST',{...profile(),company_id:'other'},true)).status,409);
});
const rain='custom:vis=3500;br=0.9;wd=170;ws=4.5;t=12;rh=90;p=1002;c=4;cb=800;pt=1;pi=96;wet=0.78;snow=0;snowroad=0';
test('first player sets a new world weather; later players cannot replace it',async()=>{
 const{call,setNow}=fixture();await call('/publish','POST',profile(),true);
 const heartbeat=state=>call('/heartbeat','POST',{sessions:[{session_id:'map-a',state,players:state==='online'?2:0,...(state==='online'?{address:'https://host.trycloudflare.com'}:{})},{session_id:'map-b',state:'offline',players:0}]},true);
 await heartbeat('offline');await call('/wake','POST',{session_id:'map-a',weather:rain});
 setNow(100001);await call('/wake','POST',{session_id:'map-a',weather:rain.replace('pt=1','pt=0')});
 let requests=(await(await call('/requests','GET',null,true)).json()).requests;assert.equal(requests[0].weather,rain);
 await heartbeat('online');setNow(100002);await call('/wake','POST',{session_id:'map-a',weather:rain.replace('pt=1','pt=0')});
 requests=(await(await call('/requests','GET',null,true)).json()).requests;assert.equal(requests[0].weather,rain);
 // An idle shutdown creates a new world, even inside the old demand's TTL.
 await heartbeat('offline');setNow(100003);const sunny=rain.replace('pt=1','pt=0');await call('/wake','POST',{session_id:'map-a',weather:sunny});
 requests=(await(await call('/requests','GET',null,true)).json()).requests;assert.equal(requests[0].weather,sunny);
});
test('weather protocol accepts bounded values only and remains compatible with old players',async()=>{
 const{call}=fixture();await call('/publish','POST',profile(),true);
 await call('/heartbeat','POST',{sessions:[{session_id:'map-a',state:'offline',players:0},{session_id:'map-b',state:'offline',players:0}]},true);
 assert.ok(validWeather(rain));
 for(const bad of ['Weather/rain.owt','custom:pt=1',rain+';pt=2',rain.replace('pt=1','pt=3'),rain.replace('pi=96','pi=NaN'),rain.replace('pi=96','pi=96\nadmin_password = exposed')]){
  assert.ok(!validWeather(bad));assert.equal((await call('/wake','POST',{session_id:'map-a',weather:bad})).status,400);
 }
 assert.equal((await call('/wake','POST',{session_id:'map-a'})).status,200);
 const requests=(await(await call('/requests','GET',null,true)).json()).requests;assert.equal(requests[0].weather,undefined);
});
test('wake is deduplicated per registered map, expires, and never starts an unknown map',async()=>{
 const{call,setNow}=fixture();await call('/publish','POST',profile(),true);
 await call('/heartbeat','POST',{sessions:[{session_id:'map-a',state:'offline',players:0},{session_id:'map-b',state:'disabled',players:0}]},true);
 const responses=await Promise.all(Array.from({length:10},()=>call('/wake','POST',{session_id:'map-a'})));
 assert.ok(responses.every(r=>r.status===200));assert.equal((await(await call('/requests','GET',null,true)).json()).requests.length,1);
 assert.equal((await call('/wake','POST',{session_id:'../../command'})).status,404);
 await call('/wake','POST',{session_id:'map-b'});assert.equal((await(await call('/requests','GET',null,true)).json()).requests.length,1);
 setNow(221000);assert.deepEqual((await(await call('/requests','GET',null,true)).json()).requests,[]);
});
test('tunnel rotation uses the same profile URL; disconnected host is not announced online',async()=>{
 const{call,setNow}=fixture();let p=profile();await call('/publish','POST',p,true);
 for(const address of ['https://old-host.trycloudflare.com','https://new-host.trycloudflare.com']){
  p.sessions[0].server_url=address;await call('/publish','POST',p,true);
  await call('/heartbeat','POST',{sessions:[{session_id:'map-a',state:'online',address,players:1},{session_id:'map-b',state:'offline',players:0}]},true);
  assert.equal((await(await call('/profile')).json()).sessions[0].server_url,address);
  assert.equal((await(await call('/sessions/map-a')).json()).session.address,address);
 }
 setNow(146000);const reply=await(await call('/sessions/map-a')).json();assert.equal(reply.host_online,false);assert.equal(reply.session.state,'offline');assert.equal(reply.session.address,undefined);
 const wake=await(await call('/wake','POST',{session_id:'map-a'})).json();assert.equal(wake.host_online,false);
});
test('legacy manifest is chunked beneath Durable Object per-value limits and replaces atomically',async()=>{
 const{call,room}=fixture();const p=profile();p.packages=[{name:'á'.repeat(150000)}];await call('/publish','POST',p,true);
 assert.deepEqual(await(await call('/profile')).json(),p);
 for(const[k,v]of room.storage.data){if(k.startsWith('profile_')&&k!=='profile_count')assert.ok(v.length<=65536);}
 await call('/publish','POST',profile(),true);assert.equal(await room.storage.get('profile_count'),1);assert.equal(await room.storage.get('profile_1'),undefined);
});
test('only verified HTTPS tunnel addresses can be advertised online',async()=>{
 const{call}=fixture();await call('/publish','POST',profile(),true);
 for(const address of ['http://bad.trycloudflare.com','https://evil.example','https://good.trycloudflare.com/?redirect=1'])assert.equal((await call('/heartbeat','POST',{sessions:[{session_id:'map-a',state:'online',address,players:0},{session_id:'map-b',state:'offline',players:0}]},true)).status,400);
});

