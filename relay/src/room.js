import { multiplayer3 } from './multiplayer3.js';
// Shared protocol logic, used by the Worker and the local regression harness.
// Public room addresses are unguessable invitations, never host credentials.
const idPattern = /^[a-z0-9][a-z0-9_-]{0,63}$/;
// Discovery metadata follows the same explicit allowlist as the Bridge.
// This does not translate native multiplayer packets between protocols.
const supportedProtocols = new Set([6, 7, 14, 15, 16, 17, 18, 20]);
const states = new Set(['offline','starting','online','stopping','error','disabled']);
const limit = 8 * 1024 * 1024;
const weatherRanges = {vis:[50,50000],br:[0,1.5],wd:[0,360],ws:[0,50],t:[-40,50],rh:[0,100],p:[900,1100],c:[0,4],cb:[50,5000],pt:[0,2],pi:[0,255],wet:[0,1],snow:[0,1],snowroad:[0,1]};
export function validWeather(text) {
  if(typeof text!=='string'||!text.startsWith('custom:')||text.length>512)return false;
  const seen=new Set();
  for(const part of text.slice(7).split(';')){
    const [key,value,...rest]=part.split('=');const range=weatherRanges[key];const n=Number(value);
    if(rest.length||!Object.hasOwn(weatherRanges,key)||seen.has(key)||!value||!/^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(value)||!Number.isFinite(n)||n<range[0]||n>range[1]||(['c','pt','snow','snowroad'].includes(key)&&!Number.isInteger(n)))return false;
    seen.add(key);
  }
  return seen.size===Object.keys(weatherRanges).length;
}
const json = (data, status=200) => new Response(JSON.stringify(data), {status,headers:{'Content-Type':'application/json','Cache-Control':'no-store'}});
const fail = (message,status) => json({error:message},status);
export class RoomProtocol {
  constructor(storage,hostKey,now=()=>Date.now()) { this.storage=storage;this.hostKey=hostKey;this.now=now; }
  async readProfile(tx) {
    if(!tx) return this.storage.transaction(t=>this.readProfile(t));
    const count=await tx.get('profile_count');
    if (!count) return null;
    const keys=Array.from({length:count},(_,i)=>`profile_${i}`);
    const parts=await tx.get(keys);
    const bytes=new Uint8Array([...parts.values()].reduce((n,b)=>n+b.length,0));
    let offset=0;
    for (const key of keys) {const b=parts.get(key);bytes.set(b,offset);offset+=b.length;}
    return JSON.parse(new TextDecoder().decode(bytes));
  }
  async body(request) {
    const reader=request.body?.getReader();if(!reader) throw new Error('missing body');
    const chunks=[];let size=0;
    try {for(;;){const{value,done}=await reader.read();if(done)break;size+=value.length;if(size>limit){await reader.cancel();throw new Error('body too large');}chunks.push(value);}}
    finally{reader.releaseLock();}
    const bytes=new Uint8Array(size);let offset=0;for(const b of chunks){bytes.set(b,offset);offset+=b.length;}
    return JSON.parse(new TextDecoder().decode(bytes));
  }
  async publicState(id) {
    const heartbeat=await this.storage.get('heartbeat');
    const host_online=!!heartbeat && !heartbeat.offline && this.now()-heartbeat.time<=45000;
    const state=heartbeat?.sessions?.find(s=>s.session_id===id) ?? {session_id:id,state:'offline',players:0};
    return {host_online,session:host_online?state:{session_id:id,state:'offline',players:0}};
  }
  async fetch(request) {
    try {
      const url=new URL(request.url);
      const v3=url.pathname.match(/^\/rooms\/([a-f0-9]{32})\/(v3\/.*)$/);
      if(v3&&!url.search)return await multiplayer3(this,request,v3[2]);
      const match=url.pathname.match(/^\/rooms\/([a-f0-9]{32})\/(capabilities|profile|publish|heartbeat|requests|wake|sessions\/[a-z0-9_-]{1,64})$/);
      if(!match || url.search) return fail('not found',404);
      const action=match[2];
      if(action==='capabilities') return request.method==='GET'
        ? json({release:'directory-p20.1',supported_protocols:[...supportedProtocols]})
        : fail('method not allowed',405);
      const privateAction=['publish','heartbeat','requests'].includes(action);
      if(privateAction && (!this.hostKey || this.hostKey.length<32 || request.headers.get('Authorization')!==`Bearer ${this.hostKey}`)) return fail('unauthorized',401);
      if(action==='publish' && request.method==='POST') {
        const p=await this.body(request);
        const allowed=new Set(['schema_version','company_id','company_name','openomsi_version','protocol','clock','directory_url','packages','sessions']);
        if(!p || Object.keys(p).some(k=>!allowed.has(k)) || p.schema_version!==1 || !idPattern.test(p.company_id) || !supportedProtocols.has(p.protocol) || !Array.isArray(p.sessions) || !p.sessions.length || p.sessions.length>16 || p.directory_url!==`${url.origin}/rooms/${match[1]}`) return fail('invalid player profile',400);
        const ids=new Set();for(const s of p.sessions){if(!idPattern.test(s.id)||ids.has(s.id))return fail('invalid sessions',400);ids.add(s.id);}
        const existing=await this.readProfile();if(existing && existing.company_id!==p.company_id)return fail('company identity cannot change',409);
        const bytes=new TextEncoder().encode(JSON.stringify(p));
        if(bytes.length>limit) return fail('profile too large',413);
        // Durable Object values are bounded. Split large legacy asset manifests
        // into byte chunks and replace the whole snapshot in one transaction.
        await this.storage.transaction(async tx=>{
          const count=Math.ceil(bytes.length/65536);const old=await tx.get('profile_count')||0;
          for(let i=0;i<count;i++)await tx.put(`profile_${i}`,bytes.slice(i*65536,(i+1)*65536));
          for(let i=count;i<old;i++)await tx.delete(`profile_${i}`);
          await tx.put('profile_count',count);
        });
        return json({ok:true});
      }
      if(action==='profile' && request.method==='GET') {
        const profile=await this.storage.transaction(tx=>this.readProfile(tx));
        return profile?json(profile):fail('host has not published this company',404);
      }
      const profile=await this.readProfile();if(!profile)return fail('unknown company',404);
      const ids=new Set(profile.sessions.map(s=>s.id));
      if(action==='heartbeat' && request.method==='POST') {
        const b=await this.body(request);
        if(!Array.isArray(b.sessions) || b.sessions.length!==ids.size || new Set(b.sessions.map(s=>s.session_id)).size!==ids.size) return fail('invalid heartbeat',400);
        for(const s of b.sessions){if(!ids.has(s.session_id)||!states.has(s.state)||!Number.isInteger(s.players)||s.players<0||s.players>128||s.error?.length>2000)return fail('invalid session state',400);if(s.state==='online'){let address;try{address=new URL(s.address);}catch{return fail('invalid tunnel',400);}if(address.protocol!=='https:'||!address.hostname.endsWith('.trycloudflare.com')||address.username||address.password||address.search||address.hash||address.port||address.pathname!=='/')return fail('invalid tunnel',400);}}
        await this.storage.transaction(async tx=>{
          const previous=await tx.get('heartbeat');
          for(const s of b.sessions){const old=previous?.sessions?.find(p=>p.session_id===s.session_id);if(['offline','error'].includes(s.state)&&old&&old.state!==s.state){await tx.delete(`weather_${s.session_id}`);await tx.delete(`demand_${s.session_id}`);}}
          await tx.put('heartbeat',{time:this.now(),offline:b.offline===true,sessions:b.sessions.map(s=>({session_id:s.session_id,state:s.state,address:s.address||'',players:s.players,error:s.error||''}))});
        });
        return json({ok:true});
      }
      if(action==='wake' && request.method==='POST') {
        const b=await this.body(request);if(!idPattern.test(b.session_id)||!ids.has(b.session_id))return fail('map is not registered',404);
        if(b.weather!==undefined&&!validWeather(b.weather))return fail('invalid weather snapshot',400);
        const reply=await this.publicState(b.session_id);
        if(reply.host_online && reply.session.state!=='disabled'){
          // Per-session entries collapse simultaneous clients into one demand.
          await this.storage.transaction(async tx=>{
            const previous=await tx.get(`weather_${b.session_id}`);
            const offline=['offline','error'].includes(reply.session.state);
            // The first launch request chooses the empty world's weather.
            // Further players can wake it but cannot change a running sky.
            if(offline && (!previous||this.now()-previous.at>=120000))
              await tx.put(`weather_${b.session_id}`,{at:this.now(),value:b.weather||''});
            await tx.put(`demand_${b.session_id}`,this.now());
          });
        }
        return json(reply);
      }
      if(action==='requests' && request.method==='GET') {
        const requests=[];const now=this.now();
        for(const id of ids){const at=await this.storage.get(`demand_${id}`);if(at && now-at<120000){const weather=await this.storage.get(`weather_${id}`);requests.push({session_id:id,requested_at:at,...(weather&&now-weather.at<120000&&weather.value?{weather:weather.value}:{})});}}
        return json({requests});
      }
      if(action.startsWith('sessions/') && request.method==='GET') {
        const id=action.slice(9);if(!ids.has(id))return fail('unknown map',404);return json(await this.publicState(id));
      }
      return fail('method not allowed',405);
    } catch {return fail('invalid request',400);}
  }
}

