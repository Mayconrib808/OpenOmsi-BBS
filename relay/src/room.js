import { multiplayer3 } from './multiplayer3.js';
// Shared protocol logic, used by the Worker and the local regression harness.
// Public room addresses are unguessable invitations, never host credentials.
const idPattern = /^[a-z0-9][a-z0-9_-]{0,63}$/;
// Discovery metadata follows the same explicit allowlist as the Bridge.
// This does not translate native multiplayer packets between protocols.
const supportedProtocols = new Set([6, 7, 14, 15, 16, 17, 18]);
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
// Mirror the Bridge's public profile schema. Explicit nested allowlists
// prevent accidental publication of host settings or other private fields.
const record = v => v!==null && typeof v==='object' && !Array.isArray(v);
const fields = (v, allowed) => record(v) && Object.keys(v).every(k=>allowed.includes(k));
const id = v => typeof v==='string' && idPattern.test(v);
const label = (v,n=120) => typeof v==='string' && v.trim()!=='' && [...v].length<=n && !/\p{Cc}/u.test(v);
const version = v => label(v,220) && /^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}(?:\.[0-9]{1,5})?(?:[-+][0-9A-Za-z][0-9A-Za-z.+-]{0,63})?(?: \([^()\r\n]{1,120}\))?$/.test(v);
const assetKey = v => v.trim().replaceAll('\\','/').toLowerCase();
const asset = v => {
  if(typeof v!=='string'||v.trim()!==v||/[:\0\r\n]/.test(v))return false;
  const parts=v.replaceAll('\\','/').split('/');
  return parts.length>=2 && ['maps','vehicles','sceneryobjects','splines','humans','weather','texture','textures','sounds','fonts','ticketpacks'].includes(parts[0].toLowerCase())
    && parts.every(x=>x&&x!=='.'&&x!=='..'&&!/[. ]$/.test(x))
    && !/\.(exe|dll|jar|bat|cmd|ps1|lnk|zip|rar|7z|log|odr|osn|tmp|bak|backup|hof)$/i.test(v);
};
const web = (v, download=false) => {
  if(typeof v!=='string'||/\p{Cc}/u.test(v)||!/^https?:\/\//.test(v))return false;
  try{const u=new URL(v);
    return !!u.hostname&&!u.username&&!u.password&&!u.hash&&
      (download?(u.protocol==='https:'||['localhost','127.0.0.1','[::1]'].includes(u.hostname)):(!u.search&&u.pathname==='/'));
  }catch{return false;}
};
const tunnel = v => {
  if(!web(v))return false;
  const u=new URL(v);return u.protocol==='https:'&&u.hostname.endsWith('.trycloudflare.com')&&!u.port;
};
const date = v => typeof v==='string' && /^\d{4}-\d{2}-\d{2}$/.test(v)
  && Number.isFinite(Date.parse(v+'T00:00:00Z')) && new Date(v+'T00:00:00Z').toISOString().slice(0,10)===v;
function validProfile(p, url) {
  if(!fields(p,['schema_version','company_id','company_name','openomsi_version','protocol','clock','directory_url','packages','sessions'])||
     p.schema_version!==1||!id(p.company_id)||!label(p.company_name)||!version(p.openomsi_version)||
     !supportedProtocols.has(p.protocol)||p.directory_url!==url||!Array.isArray(p.packages)||p.packages.length<1||p.packages.length>100||
     !Array.isArray(p.sessions)||!p.sessions.length||p.sessions.length>16)return false;
  if(p.clock!==undefined){
    const c=p.clock;if(!fields(c,['timezone','shift_minutes'])||!label(c.timezone,100)||c.timezone.trim()!==c.timezone||c.timezone==='Local'||
      !Number.isInteger(c.shift_minutes)||Math.abs(c.shift_minutes)>1440)return false;
    try{new Intl.DateTimeFormat('en',{timeZone:c.timezone});}catch{return false;}
  }
  const packages=new Map(),hashes=new Map();let count=0;
  for(const pkg of p.packages){
    if(!fields(pkg,['id','name','version','download_url','folders','files'])||!id(pkg.id)||packages.has(pkg.id)||
      !label(pkg.name)||!label(pkg.version,80)||(pkg.download_url!==undefined&&pkg.download_url!==''&&!web(pkg.download_url,true))||
      !Array.isArray(pkg.folders)||!pkg.folders.length||pkg.folders.length>40||!Array.isArray(pkg.files)||!pkg.files.length)return false;
    const folders=new Set();
    for(const f of pkg.folders){if(typeof f!=='string'||!asset(f+'/asset.cfg')||folders.has(assetKey(f)))return false;folders.add(assetKey(f));}
    const files=new Set();
    for(const f of pkg.files){
      if(!fields(f,['path','sha256'])||!asset(f.path)||typeof f.sha256!=='string'||! /^(?:[a-f0-9]{64})$/i.test(f.sha256)||++count>30000)return false;
      const k=assetKey(f.path),h=f.sha256.toLowerCase();
      if(files.has(k)||![...folders].some(folder=>k.startsWith(folder+'/'))||(hashes.has(k)&&hashes.get(k)!==h))return false;
      files.add(k);hashes.set(k,h);
    }
    packages.set(pkg.id,files);
  }
  const ids=new Set();
  for(const m of p.sessions){
    if(!fields(m,['id','name','map_name','map_file','date','server_url','required_packages','clock_tolerance_seconds','fleet'])||
      !id(m.id)||ids.has(m.id)||!label(m.name)||!label(m.map_name)||!asset(m.map_file)||
      !assetKey(m.map_file).startsWith('maps/')||!assetKey(m.map_file).endsWith('/global.cfg')||
      !(date(m.date)||(m.date==='company'&&p.clock))||!web(m.server_url)||!Number.isInteger(m.clock_tolerance_seconds)||
      m.clock_tolerance_seconds<1||m.clock_tolerance_seconds>300||!Array.isArray(m.required_packages)||!m.required_packages.length)return false;
    ids.add(m.id);
    const refs=new Set();
    for(const r of m.required_packages){if(!packages.has(r)||refs.has(r))return false;refs.add(r);}
    if(![...refs].some(r=>packages.get(r).has(assetKey(m.map_file))))return false;
    if(m.fleet!==undefined){
      if(!Array.isArray(m.fleet)||m.fleet.length>1024)return false;
      const buses=new Set();for(const b of m.fleet){if(!asset(b)||!assetKey(b).startsWith('vehicles/')||!assetKey(b).endsWith('.bus')||b.includes(';')||buses.has(assetKey(b)))return false;buses.add(assetKey(b));}
    }
  }
  return true;
}
const indexOf = p => ({company_id:p.company_id,protocol:p.protocol,sessions:p.sessions.map(s=>({id:s.id,map_file:s.map_file,server_url:s.server_url,date:s.date}))});
class BadRequest extends Error {}
const json = (data, status=200) => new Response(JSON.stringify(data), {status,headers:{'Content-Type':'application/json','Cache-Control':'no-store'}});
const fail = (message,status) => json({error:message},status);
// Cloudflare supplies this address before the request reaches the room. Do not
// accept X-Forwarded-For or an address from the wake payload. Keep only bounded,
// short-lived counters in memory; eviction can never bypass the room-wide cap.
const wakeWindow = 60000;
// Allow a full 64-player lobby behind one address, including wake retries.
const wakePerClient = 256;
const wakePerRoom = 4096;
const wakeClients = 4096;
class WakeLimiter {
  constructor() { this.window = -1; this.total = 0; this.clients = new Map(); }
  accept(request, now) {
    const window = Math.floor(now / wakeWindow);
    if (this.window !== window) {
      this.window = window;
      this.total = 0;
      this.clients.clear();
    }
    const address = request.headers.get('CF-Connecting-IP') || '';
    const client = /^[0-9a-f:.]{1,64}$/i.test(address) ? address.toLowerCase() : 'unknown';
    const count = this.clients.get(client) || 0;
    if (this.total >= wakePerRoom || count >= wakePerClient ||
        (!this.clients.has(client) && this.clients.size >= wakeClients)) return false;
    this.total++;
    this.clients.set(client, count + 1);
    return true;
  }
}
export class RoomProtocol {
  constructor(storage,hostKey,now=()=>Date.now()) { this.storage=storage;this.hostKey=hostKey;this.now=now;this.wakeLimiter=new WakeLimiter(); }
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
  async readIndex(tx) {
    if(!tx)return this.storage.transaction(t=>this.readIndex(t));
    const index=await tx.get('profile_index');
    if(index)return index;
    const p=await this.readProfile(tx);
    if(!p)return null;
    const migrated=indexOf(p);
    await tx.put('profile_index',migrated);
    return migrated;
  }
  async body(request, max=limit) {
    const reader=request.body?.getReader();if(!reader) throw new BadRequest('missing body');
    const chunks=[];let size=0;
    try {for(;;){const{value,done}=await reader.read();if(done)break;size+=value.length;if(size>max){await reader.cancel();throw new BadRequest('body too large');}chunks.push(value);}}
    finally{reader.releaseLock();}
    const bytes=new Uint8Array(size);let offset=0;for(const b of chunks){bytes.set(b,offset);offset+=b.length;}
    try{return JSON.parse(new TextDecoder().decode(bytes));}catch{throw new BadRequest('invalid JSON');}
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
        ? json({release:'directory-p18.1',supported_protocols:[...supportedProtocols]})
        : fail('method not allowed',405);
      const privateAction=['publish','heartbeat','requests'].includes(action);
      if(privateAction && (!this.hostKey || this.hostKey.length<32 || request.headers.get('Authorization')!==`Bearer ${this.hostKey}`)) return fail('unauthorized',401);
      if(action==='publish' && request.method==='POST') {
        const p=await this.body(request);
        if(!validProfile(p,`${url.origin}/rooms/${match[1]}`))return fail('invalid player profile',400);
        const index=indexOf(p);
        const bytes=new TextEncoder().encode(JSON.stringify(p));
        if(bytes.length>limit) return fail('profile too large',413);
        // Durable Object values are bounded. Split large legacy asset manifests
        // into byte chunks and replace the whole snapshot in one transaction.
        const accepted=await this.storage.transaction(async tx=>{
          const existing=await this.readIndex(tx);
          if(existing&&existing.company_id!==p.company_id)return false;
          const heartbeat=await tx.get('heartbeat');
          const changed=new Set((existing?.sessions||[]).filter(old=>{
            const next=index.sessions.find(s=>s.id===old.id);
            return !next||existing.protocol!==index.protocol||next.map_file!==old.map_file||next.server_url!==old.server_url||next.date!==old.date;
          }).map(s=>s.id));
          if(heartbeat && changed.size){
            heartbeat.sessions=heartbeat.sessions.filter(s=>!changed.has(s.session_id));
            await tx.put('heartbeat',heartbeat);
          }
          for(const id of changed){await tx.delete(`weather_${id}`);await tx.delete(`demand_${id}`);}
          const count=Math.ceil(bytes.length/65536);const old=await tx.get('profile_count')||0;
          for(let i=0;i<count;i++)await tx.put(`profile_${i}`,bytes.slice(i*65536,(i+1)*65536));
          for(let i=count;i<old;i++)await tx.delete(`profile_${i}`);
          await tx.put('profile_count',count);
          await tx.put('profile_index',index);
          return true;
        });
        return accepted?json({ok:true}):fail('company identity cannot change',409);
      }
      if(action==='profile' && request.method==='GET') {
        const profile=await this.storage.transaction(tx=>this.readProfile(tx));
        return profile?json(profile):fail('host has not published this company',404);
      }
      const profile=await this.readIndex();if(!profile)return fail('unknown company',404);
      const ids=new Set(profile.sessions.map(s=>s.id));
      if(action==='heartbeat' && request.method==='POST') {
        const b=await this.body(request,64*1024);
        if(!fields(b,['sessions','offline'])||(b.offline!==undefined&&typeof b.offline!=='boolean')||
          !Array.isArray(b.sessions)||b.sessions.length!==ids.size||new Set(b.sessions.map(s=>s?.session_id)).size!==ids.size)return fail('invalid heartbeat',400);
        for(const s of b.sessions){
          if(!fields(s,['session_id','state','address','players','error'])||!id(s.session_id)||!ids.has(s.session_id)||!states.has(s.state)||
            !Number.isInteger(s.players)||s.players<0||s.players>128||
            (s.error!==undefined&&(typeof s.error!=='string'||s.error.length>2000))||
            (s.address!==undefined&&typeof s.address!=='string')||
            (s.state==='online'?!tunnel(s.address):(s.address!==undefined&&s.address!==''&&!tunnel(s.address))))return fail('invalid session state',400);
        }
        const accepted=await this.storage.transaction(async tx=>{
          const current=await this.readIndex(tx);
          if(JSON.stringify(current)!==JSON.stringify(profile))return false;
          const previous=await tx.get('heartbeat');
          for(const s of b.sessions){
            const old=previous?.sessions?.find(p=>p.session_id===s.session_id);
            // A failed startup may be retried while the original demand is fresh.
            // An intentional stop, on the other hand, must discard old requests.
            if(s.state==='offline'&&old&&old.state!==s.state){await tx.delete(`weather_${s.session_id}`);await tx.delete(`demand_${s.session_id}`);}
          }
          await tx.put('heartbeat',{time:this.now(),offline:b.offline===true,sessions:b.sessions.map(s=>({session_id:s.session_id,state:s.state,address:s.address||'',players:s.players,error:s.error||''}))});
          return true;
        });
        return accepted?json({ok:true}):fail('profile changed',409);
      }
      if(action==='wake' && request.method==='POST') {
        if(!this.wakeLimiter.accept(request,this.now())) {
          return new Response(JSON.stringify({error:'too many wake requests'}),{
            status:429,headers:{'Content-Type':'application/json','Cache-Control':'no-store','Retry-After':'60'}
          });
        }
        const b=await this.body(request,4096);if(!fields(b,['session_id','weather'])||!id(b.session_id)||!ids.has(b.session_id))return fail('map is not registered',404);
        if(b.weather!==undefined&&!validWeather(b.weather))return fail('invalid weather snapshot',400);
        const reply=await this.publicState(b.session_id);
        if(reply.host_online && ['offline','error','starting','stopping'].includes(reply.session.state)){
          // Per-session entries collapse simultaneous clients into one demand.
          await this.storage.transaction(async tx=>{
            const current = await this.readIndex(tx);
            if (JSON.stringify(current) !== JSON.stringify(profile)) return;
            const heartbeat = await tx.get('heartbeat');
            if (!heartbeat || heartbeat.offline || this.now()-heartbeat.time>45000) return;
            const state = heartbeat.sessions.find(s=>s.session_id===b.session_id)?.state || 'offline';
            if (!['offline','error','starting','stopping'].includes(state)) return;
            const previous=await tx.get(`weather_${b.session_id}`);
            const offline=['offline','error'].includes(state);
            // The first launch request chooses the empty world's weather.
            // Further players can wake it but cannot change a running sky.
            if(offline && (!previous||this.now()-previous.at>=120000))
              await tx.put(`weather_${b.session_id}`,{at:this.now(),value:b.weather||''});
            const demand=await tx.get(`demand_${b.session_id}`);
            if(!demand||this.now()-demand>=5000)await tx.put(`demand_${b.session_id}`,this.now());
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
    } catch (error) {return error instanceof BadRequest?fail(error.message,400):fail('directory temporarily unavailable',503);}
  }
}
