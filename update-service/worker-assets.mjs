import sizes from './package-sizes.mjs';
// The Setup resumes immutable downloads with Range: bytes=<offset>-.
// If the backing store returns a whole asset, skip the prefix while streaming.
function suffix(body,offset) {
 const reader=body.getReader();
 return new ReadableStream({
  async pull(controller) {
   for (;;) {
    const {value,done}=await reader.read();
    if(done) { controller.close(); return; }
    if(offset>=value.byteLength) { offset-=value.byteLength; continue; }
    controller.enqueue(value.subarray(offset));
    offset=0;
    return;
   }
  },
  cancel(reason) { return reader.cancel(reason); }
 });
}
export default {
 async fetch(request,env) {
  if(!['GET','HEAD'].includes(request.method)) return new Response('Method not allowed',{status:405,headers:{Allow:'GET, HEAD'}});
  const url=new URL(request.url);
  if(url.pathname==='/health' && !url.search) return new Response(request.method==='HEAD'?null:JSON.stringify({service:'openomsi-bbs-updates',schema:1}),{headers:{'Content-Type':'application/json','Cache-Control':'no-store'}});
  const stable=url.pathname==='/stable.json';
  if(url.search || (!stable && !/^\/packages\/[a-f0-9]{64}\.(exe|bin)$/.test(url.pathname))) return new Response('Not found',{status:404});
  const range=!stable && request.method==='GET' && !request.headers.has('If-Range') &&
   /^bytes=(\d{1,15})-$/.exec(request.headers.get('Range')||'');
  const asset=range ? new Request(request) : request;
  if(range) asset.headers.set('Accept-Encoding','identity');
  const response=await env.ASSETS.fetch(asset);
  const partial=!stable && request.headers.has('Range');
  if(partial && response.status===416) {
   const headers=new Headers({'Cache-Control':'no-store'});
   if(response.headers.has('Content-Range')) headers.set('Content-Range',response.headers.get('Content-Range'));
   return new Response(null,{status:416,headers});
  }
  if(response.status!==200 && !(partial && response.status===206))
   return new Response('Not found',{status:404,headers:{'Cache-Control':'no-store'}});
  const headers=new Headers(response.headers);
  headers.set('Cache-Control',stable?'no-store':'public, max-age=31536000, immutable');
  headers.set('Content-Type',stable?'application/json; charset=utf-8':'application/octet-stream');
  headers.set('X-Content-Type-Options','nosniff');
  if(!stable) headers.set('Content-Disposition',url.pathname.endsWith('.exe')?'attachment; filename="Atualizar-Bridge.exe"':'attachment; filename="Coop-parte.bin"');
  if(!stable) headers.set('Accept-Ranges','bytes');
  // The ASSETS binding can omit Content-Length even with identity encoding.
  const size=sizes[url.pathname.slice('/packages/'.length)] ?? Number(headers.get('Content-Length'));
  if(range && response.status===200 && Number.isSafeInteger(size) && size>0 && (!headers.has('Content-Encoding') || headers.get('Content-Encoding')==='identity')) {
   const offset=Number(range[1]);
   if(offset>=size) {
    await response.body.cancel();
    return new Response(null,{status:416,headers:{'Content-Range':'bytes */'+size,'Cache-Control':'no-store'}});
   }
   headers.set('Content-Range','bytes '+offset+'-'+(size-1)+'/'+size);
   headers.set('Content-Length',String(size-offset));
   return new Response(suffix(response.body,offset),{status:206,headers});
  }
  return new Response(response.body,{status:response.status,headers});
 }
};
