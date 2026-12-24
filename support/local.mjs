// Local-only QA. There is no production data or permanent key in this process.
import { readFileSync } from 'node:fs'
import { randomBytes } from 'node:crypto'
import { createServer } from 'node:http'
import { DatabaseSync } from 'node:sqlite'
import worker from './worker.mjs'

const hex = n => randomBytes(n).toString('hex')
const db = new DatabaseSync(':memory:')
db.exec(readFileSync(new URL('schema.sql',import.meta.url),'utf8'))
const env = {
  ADMIN_KEY: hex(32),
  LIMIT: {limit:async()=>({success:true})},
  DB: {
    prepare(sql) {
      const stmt=db.prepare(sql)
      return {
        first:()=>stmt.get(),
        bind:(...args)=>({
          first:()=>stmt.get(...args),
          run:()=>stmt.run(...args),
          all:()=>({results:stmt.all(...args)})
        })
      }
    }
  },
  ASSETS: {
    fetch(req) {
      const path=new URL(req.url).pathname
      const name=path==='/'?'index.html':path.slice(1)
      const type={'index.html':'text/html','admin.js':'application/javascript','admin.css':'text/css'}[name]
      if(!type) return new Response(null,{status:404})
      return new Response(readFileSync(new URL('public/'+name,import.meta.url)),{headers:{'content-type':type+'; charset=utf-8'}})
    }
  }
}

if(!process.argv.includes('--empty')) {
  const examples=[
    ['shipped','Ajuste do pedal do freio','Gostaria de controlar a sensibilidade do freio com o meu volante.','O ajuste já está disponível no Launcher.','2.2.3.5.1'],
    ['declined','Abrir o aplicativo ao ligar o PC','Seria útil deixar o Setup sempre aberto no computador.','O Setup só precisa ficar aberto durante a configuração.'],
    ['doing','Lembrar a última empresa','Ao preparar a próxima viagem, sugiram a empresa que eu usei antes.','Estamos testando como manter essa preferência em cada instalação.'],
    ['planned','Mostrar o sentido da linha','Dá para exibir o sentido ao lado do número da linha na tela da viagem?','Aceitamos a ideia e vamos preparar o desenho da tela.'],
    ['review','',''],
    ['review','Aviso de espaço livre para cadeirantes','No MAN NL/NG, às vezes não dá para ver pelo espelho se o espaço reservado já está livre. Poderia aparecer um aviso no painel quando for seguro abrir a rampa?']
  ]
  let i=0
  for(const [status,title,body,response='',release=''] of examples) {
    const id=hex(16)
    const data={id,locale:'pt',version:'2.2.3.6',title,body,kind:title?'idea':'fault',stage:title?'':'multiplayer',code:title?'':'connection'}
    const result=await worker.fetch(new Request('http://localhost/v1/items',{method:'POST',headers:{authorization:'Bearer '+hex(32),'content-type':'application/json'},body:JSON.stringify(data)}),env)
    if(!result.ok) throw Error('Unable to prepare example')
    const stamp=Math.floor(Date.now()/1000)-(examples.length-1-i++)*66000
    db.prepare('UPDATE requests SET status=?,response=?,release=?,created=?,updated=? WHERE id=?').run(status,response,release,stamp,stamp,id)
  }
}
const server=createServer(async(req,res)=>{
  try {
    if(req.headers.host!=='127.0.0.1:'+server.address().port) {res.writeHead(403);res.end();return}
    const request=new Request('http://'+req.headers.host+req.url,{
      method:req.method,headers:req.headers,
      ...(['POST','PATCH'].includes(req.method)?{body:req,duplex:'half'}:{})
    })
    const result=await worker.fetch(request,env)
    res.writeHead(result.status,Object.fromEntries(result.headers))
    res.end(new Uint8Array(await result.arrayBuffer()))
  } catch {
    res.writeHead(500)
    res.end()
  }
})
server.listen(0,'127.0.0.1',()=>{
  // A different, one-use test environment is created on every start.
  console.log('http://127.0.0.1:'+server.address().port)
  console.log(env.ADMIN_KEY)
})
