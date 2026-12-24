import { DurableObject } from 'cloudflare:workers'
import service from './worker.mjs'
import { schema } from './embedded-schema.mjs'

// One SQLite database private to this new Worker's object namespace.
// This class exposes no HTTP route. Only the bound Worker can call it.
export class PlayerInbox extends DurableObject {
  constructor(ctx,env) {
    super(ctx,env)
    this.sql=ctx.storage.sql
    for(const ddl of schema) this.sql.exec(ddl)
  }
  query(statement,values) {
    return Array.from(this.sql.exec(statement,...values))
  }
}

function database(env) {
  const inbox=env.INBOX.getByName('player-support-v1')
  return {
    prepare(statement) {
      // SQL is fixed by the service. All player-controlled text stays bound.
      const bind=(...values)=>({
        first:async()=>(await inbox.query(statement,values))[0]||null,
        all:async()=>({results:await inbox.query(statement,values)}),
        run:async()=>{await inbox.query(statement,values)}
      })
      return {bind,...bind()}
    }
  }
}

export default {
  fetch(req,env) {
    return service.fetch(req,{
      ADMIN_KEY_SHA256:env.ADMIN_KEY_SHA256, LIMIT:env.LIMIT, DB:database(env)
    })
  },
  scheduled(event,env) {
    return service.scheduled(event,{DB:database(env)})
  }
}
