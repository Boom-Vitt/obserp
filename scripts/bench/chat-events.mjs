#!/usr/bin/env node
// Synthetic load for obserpd's team chat realtime stream (/ws + /api/v2/workspace/chat).
// It creates N fake workspaces with M members each, signs every member in through
// /api/auth/login (CookieVault), opens one WebSocket (/ws) per member, posts
// messages through /api/v2/workspace/chat, and reports database statement counts
// (when pg_stat_statements is loaded) and end-to-end event latency.
// Fake data only, loopback stacks only; everything it created is deleted.
//
//   sh .github/scripts/pg-stack.sh start
//   node scripts/bench/chat-events.mjs \
//     --app http://127.0.0.1:3205 --workspaces 1 --streams 10 --seconds 30
//
// The app (obserpd) must run against the same stack with OBSERP_MFA_OPTIONAL=1,
// and private.authentication_policy.totp_required must be false. SQL goes through
// BENCH_PSQL (default .local-stack/bin/psql, the native stack's pinned psql). No container.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { randomBytes, randomUUID } from 'node:crypto'
import { performance } from 'node:perf_hooks'
import { parseArgs } from 'node:util'

const { values: opt } = parseArgs({ options: {
  app: { type: 'string', default: 'http://127.0.0.1:3205' },
  workspaces: { type: 'string', default: '1' },
  streams: { type: 'string', default: '10' },
  channels: { type: 'string', default: '5' },
  history: { type: 'string', default: '2000' },
  warmup: { type: 'string', default: '30' },
  seconds: { type: 'string', default: '60' },
  'post-every': { type: 'string', default: '3000' },
  label: { type: 'string', default: '' },
} })
const intOpt = (key, min = 1) => {
  const value = Number(opt[key])
  assert(Number.isInteger(value) && value >= min, `--${key} must be an integer >= ${min}`)
  return value
}
const config = {
  workspaces: intOpt('workspaces'),
  streams: intOpt('streams'),
  channels: intOpt('channels'),
  history: intOpt('history', 0),
  warmup: intOpt('warmup', 0),
  seconds: intOpt('seconds'),
  postEvery: intOpt('post-every'),
}
const appURL = new URL(opt.app)
assert(['127.0.0.1', 'localhost', '[::1]'].includes(appURL.hostname), `refusing a non-loopback target: ${opt.app}`)
const appOrigin = appURL.origin
const wsURL = `${appURL.protocol === 'https:' ? 'wss:' : 'ws:'}//${appURL.host}/ws`

const run = randomBytes(3).toString('hex')
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms))
const psql = sql => execFileSync(process.env.BENCH_PSQL ?? '.local-stack/bin/psql', ['-X', '-q', '-U', 'postgres', '-d', 'postgres',
  '-v', 'ON_ERROR_STOP=1', '-At'], { input: sql, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 }).trim()
const lit = value => `'${String(value).replaceAll("'", "''")}'`
const sameOrigin = cookie => ({
  'content-type': 'application/json',
  origin: appOrigin,
  'sec-fetch-site': 'same-origin',
  ...(cookie ? { cookie } : {}),
})

async function signIn(user) {
  const response = await fetch(`${appOrigin}/api/auth/login`, {
    method: 'POST',
    headers: sameOrigin(),
    body: JSON.stringify({ email: user.email, password: user.password }),
  })
  const text = await response.text()
  assert.equal(response.status, 200, `login ${user.email}: HTTP ${response.status} ${text}`)
  const setCookies = typeof response.headers.getSetCookie === 'function'
    ? response.headers.getSetCookie()
    : (response.headers.get('set-cookie') ? [response.headers.get('set-cookie')] : [])
  const cookie = setCookies.map(c => c.split(';')[0]).find(c => c.startsWith('obserp_session='))
    ?? setCookies.map(c => c.split(';')[0]).find(Boolean)
  assert(cookie, `login ${user.email}: missing obserpd session cookie`)
  return cookie
}

const quantile = (values, q) => {
  if (!values.length) return null
  const sorted = [...values].sort((a, b) => a - b)
  return Math.round(sorted[Math.min(sorted.length - 1, Math.ceil(q * sorted.length) - 1)])
}

let hasStatStatements = false

async function setup() {
  assert.equal(psql('select totp_required from private.authentication_policy'), 'f', 'set private.authentication_policy.totp_required=false on this disposable stack')
  hasStatStatements = Boolean(psql("select coalesce(to_regclass('extensions.pg_stat_statements')::text, '')"))
  const workspaces = []
  for (let w = 0; w < config.workspaces; w++) {
    const people = []
    for (let u = 0; u <= config.streams; u++) {
      people.push({
        id: randomUUID(),
        email: `bench-${run}-w${w}-u${u}@example.invalid`,
        password: `Bench-${randomUUID()}-Aa1`,
        session: randomUUID(),
      })
    }
    workspaces.push({ id: randomUUID(), owner: people[0], members: people.slice(1), channels: [] })
  }
  const lines = ['begin;']
  for (const [w, ws] of workspaces.entries()) {
    const allPeople = [ws.owner, ...ws.members]
    const memberIds = `array[${ws.members.map(m => `${lit(m.id)}::uuid`).join(',')}]`
    lines.push(
      `insert into auth.users(id,aud,role,email,encrypted_password,email_confirmed_at,raw_app_meta_data,raw_user_meta_data,created_at,updated_at) values ${
        allPeople.map(p => `(${lit(p.id)},'authenticated','authenticated',${lit(p.email)},extensions.crypt(${lit(p.password)},extensions.gen_salt('bf')),now(),'{"provider":"email","providers":["email"]}','{"segment":"individual"}',now(),now())`).join(',')
      };`,
      `insert into auth.identities(id,user_id,provider_id,identity_data,provider,last_sign_in_at,created_at,updated_at) values ${
        allPeople.map(p => `(gen_random_uuid(),${lit(p.id)},${lit(p.id)},${lit(JSON.stringify({ sub: p.id, email: p.email, email_verified: true }))},'email',now(),now(),now())`).join(',')
      };`,
      `insert into public.profiles(id,full_name,locale,segment) values ${
        allPeople.map(p => `(${lit(p.id)},${lit(p.email)},'en','individual')`).join(',')
      } on conflict (id) do update set segment = excluded.segment;`,
      `insert into public.organizations(id,name,slug) values(${lit(ws.id)},${lit(`Bench ${run} ${w}`)},${lit(`bench-${run}-w${w}`)});`,
      `insert into public.memberships(org_id,user_id,role) values(${lit(ws.id)},${lit(ws.owner.id)},'owner');`,
      `insert into public.memberships(org_id,user_id,role) select ${lit(ws.id)},u,'member' from unnest(${memberIds}) u;`,
      `insert into auth.sessions(id,user_id,created_at,updated_at,aal) values (${lit(ws.owner.session)},${lit(ws.owner.id)},now(),now(),'aal1');`,
      `select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',${lit(ws.owner.id)},'session_id',${lit(ws.owner.session)})::text,true);`,
      'set local role authenticated;',
    )
    for (let c = 0; c < config.channels; c++) {
      lines.push(`select public.chat_create_channel(${lit(ws.id)},'public',${lit(`bench-${c}`)},${memberIds});`)
    }
    if (config.history > 0) {
      lines.push(`insert into public.chat_messages(org_id,channel_id,author_id,body)
        select c.org_id,c.id,${lit(ws.owner.id)},'history '||g from public.chat_channels c cross join generate_series(1,${config.history}) g
        where c.org_id=${lit(ws.id)};`)
    }
    lines.push('reset role;')
  }
  lines.push('commit;')
  psql(lines.join('\n'))
  for (const ws of workspaces) {
    ws.channels = psql(`select name from public.chat_channels where org_id=${lit(ws.id)} order by name`).split('\n').filter(Boolean)
    for (const member of ws.members) {
      member.cookie = await signIn(member)
    }
  }
  return workspaces
}

function cleanup() {
  psql(`delete from public.organizations where slug like ${lit(`bench-${run}-%`)};
    delete from auth.users where email like ${lit(`bench-${run}-%@example.invalid`)};`)
}

const stats = { connects: 0, denied: {}, errors: 0, events: {}, latencies: [] }
const pending = new Map()
const earlySeen = new Map()

function recordSeen(messageId, memberId, at) {
  const sent = pending.get(messageId)
  if (sent) {
    if (!sent.seen.has(memberId)) {
      sent.seen.add(memberId)
      if (sent.measured) stats.latencies.push(at - sent.at)
    }
    return
  }
  let seen = earlySeen.get(messageId)
  if (!seen) { seen = new Map(); earlySeen.set(messageId, seen) }
  if (!seen.has(memberId)) seen.set(memberId, at)
}

/** One WebSocket client on obserpd /ws: reconnect 1 s after close. */
async function stream(ws, member, stop) {
  while (!stop.signal.aborted) {
    let opened = false
    await new Promise(resolve => {
      const socket = new WebSocket(wsURL, {
        headers: { cookie: member.cookie, origin: appOrigin, 'sec-fetch-site': 'same-origin' },
      })
      member.socket = socket
      const onAbort = () => socket.close()
      stop.signal.addEventListener('abort', onAbort, { once: true })
      const finish = () => {
        stop.signal.removeEventListener('abort', onAbort)
        if (member.socket === socket) member.socket = undefined
        resolve()
      }
      socket.addEventListener('open', () => {
        opened = true
        stats.connects++
        member.lastStatus = 200
      })
      socket.addEventListener('message', ({ data }) => {
        const at = performance.now()
        let event
        try { event = JSON.parse(String(data)) } catch { return }
        const kind = event.channel ?? 'other'
        stats.events[kind] = (stats.events[kind] ?? 0) + 1
        if (kind === 'db.chat_messages' && event.op === 'INSERT' && event.id) {
          recordSeen(event.id, member.id, at)
        }
      })
      socket.addEventListener('error', () => {
        if (!stop.signal.aborted && opened) stats.errors++
      })
      socket.addEventListener('close', () => {
        if (opened) member.closedAt = performance.now()
        finish()
      })
    })
    if (stop.signal.aborted) return
    if (!opened) {
      try {
        const probe = await fetch(`${appOrigin}/api/v2/workspace/chat?limit=1`, { headers: { cookie: member.cookie }, signal: stop.signal })
        stats.denied[probe.status] = (stats.denied[probe.status] ?? 0) + 1
        member.lastStatus = probe.status
        await probe.body?.cancel()
      } catch (error) {
        if (stop.signal.aborted) return
        stats.errors++
        member.lastError = String(error?.message ?? error)
      }
    }
    await sleep(1000)
  }
}

async function post(ws, measured) {
  const author = ws.members[Math.floor(Math.random() * ws.members.length)]
  const at = performance.now()
  const response = await fetch(`${appOrigin}/api/v2/workspace/chat`, {
    method: 'POST',
    headers: sameOrigin(author.cookie),
    body: JSON.stringify({ channel: ws.channels[0] ?? 'bench-0', body: `bench ${run} ${randomUUID()}` }),
  })
  const text = await response.text()
  assert.equal(response.status, 201, `post message: HTTP ${response.status} ${text}`)
  const id = JSON.parse(text)?.item?.id
  assert(id, `post message returned no item.id: ${text}`)
  const entry = { at, seen: new Set(), measured }
  pending.set(id, entry)
  const early = earlySeen.get(id)
  if (early) {
    earlySeen.delete(id)
    for (const [memberId, seenAt] of early) {
      entry.seen.add(memberId)
      if (measured) stats.latencies.push(Math.max(0, seenAt - at))
    }
  }
}

function dbSample() {
  if (!hasStatStatements) return {}
  const rows = psql(`select coalesce(substring(s.query from '(chat_[a-z_]+|my_permissions|memberships|organizations|profiles|rate_limit[a-z_]*|auth\\.[a-z_]+)'),
      case when r.rolname='boombignose_auth' then 'auth (other)' when s.query ilike '%set_config%' then 'set_config' else 'other' end) as kind,
      sum(s.calls)::bigint, round(sum(s.total_exec_time)::numeric,1)
    from extensions.pg_stat_statements s join pg_roles r on r.oid=s.userid
    where r.rolname<>'postgres' group by 1 order by 2 desc`)
  return Object.fromEntries(rows.split('\n').filter(Boolean).map(line => { const [kind, calls, ms] = line.split('|'); return [kind, { calls: Number(calls), ms: Number(ms) }] }))
}

const workspaces = await setup()
const started = performance.now()
const stop = new AbortController()
try {
  const readers = workspaces.flatMap(ws => ws.members.map(member => stream(ws, member, stop)))
  const writers = new AbortController()
  const writing = workspaces.map(async ws => {
    await sleep(Math.random() * config.postEvery)
    while (!writers.signal.aborted) {
      await post(ws, performance.now() - started > config.warmup * 1000)
      await sleep(config.postEvery * (0.75 + Math.random() / 2))
    }
  })
  if (config.warmup > 0) await sleep(config.warmup * 1000)
  if (hasStatStatements) psql('select extensions.pg_stat_statements_reset()')
  const connectsBefore = stats.connects
  const t0 = performance.now()
  await sleep(config.seconds * 1000)
  const db = dbSample()
  const elapsed = (performance.now() - t0) / 1000
  writers.abort()
  await Promise.all(writing)
  await sleep(1000)

  // Membership removal probe: check whether the open /ws ends and verify reconnect is refused.
  const ws = workspaces[0]
  const removed = ws.members.at(-1)
  removed.closedAt = undefined
  const removedAt = performance.now()
  psql(`delete from public.memberships where org_id=${lit(ws.id)} and user_id=${lit(removed.id)}`)
  while (removed.closedAt === undefined && performance.now() - removedAt < 3_000) await sleep(50)
  const closeMs = removed.closedAt === undefined ? null : Math.round(removed.closedAt - removedAt)
  removed.lastStatus = undefined
  if (removed.socket && removed.socket.readyState === WebSocket.OPEN) removed.socket.close()
  const closedAt = performance.now()
  while (removed.lastStatus === undefined && performance.now() - closedAt < 10_000) await sleep(50)
  const reconnectStatus = removed.lastStatus ?? null

  stop.abort()
  await Promise.allSettled(readers)
  const total = Object.values(db).reduce((sum, item) => sum + item.calls, 0)
  const app = Object.entries(db).filter(([kind]) => kind !== 'set_config' && kind !== 'other')
  const result = {
    label: opt.label, run, config, streams: config.workspaces * config.streams, seconds: Math.round(elapsed),
    connectsPerSecond: Number(((stats.connects - connectsBefore) / elapsed).toFixed(2)), denied: stats.denied, clientErrors: stats.errors,
    statementsPerSecond: Math.round(total / elapsed),
    queriesPerSecond: Math.round(app.reduce((sum, [, item]) => sum + item.calls, 0) / elapsed),
    dbExecMsPerSecond: Number((Object.values(db).reduce((sum, item) => sum + item.ms, 0) / elapsed).toFixed(1)),
    byKind: Object.fromEntries(Object.entries(db).map(([kind, item]) => [kind, { perSecond: Number((item.calls / elapsed).toFixed(1)), execMsPerSecond: Number((item.ms / elapsed).toFixed(2)) }])),
    latencyMs: { samples: stats.latencies.length, p50: quantile(stats.latencies, 0.5), p95: quantile(stats.latencies, 0.95), p99: quantile(stats.latencies, 0.99), max: quantile(stats.latencies, 1) },
    removal: { closeMs, reconnectStatus },
    events: stats.events,
  }
  console.log(JSON.stringify(result, null, 2))
} finally {
  stop.abort()
  cleanup()
}
