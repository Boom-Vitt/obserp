// Shared helpers for the hospital demo pack: reading the pack, signing in through the app's own
// auth API (password, then the TOTP step-up every account needs when totp_required is on), and
// running admin SQL through the bundle's psql for the parts the kernel has no API for.
import { createHash, createHmac, randomBytes } from "node:crypto"
import { execFile } from "node:child_process"
import { existsSync, readFileSync, readdirSync, writeFileSync } from "node:fs"
import { dirname, join } from "node:path"
import { setTimeout as delay } from "node:timers/promises"
import { fileURLToPath } from "node:url"

export const packDir = dirname(fileURLToPath(import.meta.url))
const forbiddenPorts = new Set(["3100", "3200", "54329", "54429", "3210", "3443", "3447", "10000", "54331", "54339"])

// Owner rule: never touch the shared prod/dev daemons or databases.
export function guardPort(port, what) {
  if (!/^[1-9][0-9]{0,4}$/.test(String(port)) || Number(port) > 65535) throw new Error("invalid fixture port")
  if (forbiddenPorts.has(String(port))) throw new Error(`refusing ${what} on shared prod/dev port ${port}`)
  return String(port)
}

export function readPack(dir = packDir) {
  const org = JSON.parse(readFileSync(join(dir, "org.json"), "utf8"))
  const articles = []
  for (const file of readdirSync(join(dir, "articles")).filter((f) => f.endsWith(".json")).sort()) {
    const { defaults = {}, articles: list } = JSON.parse(readFileSync(join(dir, "articles", file), "utf8"))
    for (const a of list) articles.push({ status: "published", conf: "general", aud: {}, ...defaults, ...a, file })
  }
  return { org, articles }
}

// Who may read a published article: the kb_articles_read rule (db/migrations/20261231040000_kb_vector_search.sql)
// restated over the pack. Confidential: the audience only. Internal: the audience, workspace owners and admins
// (is_org_staff) and publishers (kb:publish / kb:admin). General: every member.
export function canRead(articles) {
  const byCode = new Map(articles.map((a) => [a.code, a]))
  const inAudience = (s, a) => (a.aud.roles || []).includes(s.role) || (a.aud.departments || []).includes(s.dept) || (a.aud.branches || []).includes(s.branch)
  const publisher = (s) => ["owner", "admin"].includes(s.role) || s.roles.includes("knowledge_approver")
  return (s, code) => {
    const a = byCode.get(code)
    if (!a || a.status !== "published") return false
    if (a.conf === "confidential") return inAudience(s, a)
    return a.conf === "general" || publisher(s) || inAudience(s, a)
  }
}

// The code tag identifies an article across runs (titles may change); it is also shown in the body footer.
export const codeTag = (code) => "HDG-" + code
export const footer = (code) => `\n\nเลขที่เอกสาร ${codeTag(code)} · ข้อมูลสาธิตสมมติของโรงพยาบาลสาธิต กรุ๊ป ไม่ใช่นโยบายหรือข้อมูลของโรงพยาบาลจริง`

// Deterministic uuid, same layout as Postgres md5(text)::uuid.
export function stableId(...parts) {
  const h = createHash("md5").update(parts.join(":")).digest("hex")
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`
}

export const emailOf = (org, key) => `${key}@${org.email_domain}`

// Seed account secrets live outside the repo, mode 0600: one password for every seed account and a TOTP seed each.
// The fixed "Hdg!7" prefix carries every class the kernel's signup rule demands (upper, lower, digit, symbol);
// the random part alone has no digit about one time in thirty.
export function loadAccounts(file, org) {
  const data = existsSync(file) ? JSON.parse(readFileSync(file, "utf8")) : { password: "Hdg!7" + randomBytes(15).toString("base64url"), accounts: {} }
  for (const s of org.staff) {
    data.accounts[s.key] ??= { email: emailOf(org, s.key), totp: base32(randomBytes(20)) }
  }
  saveAccounts(file, data)
  return data
}
export const saveAccounts = (file, data) => writeFileSync(file, JSON.stringify(data, null, 2), { mode: 0o600 })
// Six-digit TOTP (SHA-1, 30 s), as scripts/totp-code.ts; restated here so plain Node 22 runs it without type stripping.
export function totpCode(secret, at = Date.now()) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
  const bits = [...secret.toUpperCase().replace(/[^A-Z2-7]/g, "")].map((c) => alphabet.indexOf(c).toString(2).padStart(5, "0")).join("")
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)))
  const msg = Buffer.alloc(8)
  msg.writeBigUInt64BE(BigInt(Math.floor(at / 30_000)))
  const d = createHmac("sha1", key).update(msg).digest()
  return String((d.readUInt32BE(d[d.length - 1] & 0xf) & 0x7fffffff) % 1_000_000).padStart(6, "0")
}
export function base32(buf) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
  let bits = "", out = ""
  for (const b of buf) bits += b.toString(2).padStart(8, "0")
  for (let i = 0; i + 5 <= bits.length; i += 5) out += alphabet[parseInt(bits.slice(i, i + 5), 2)]
  return out
}

export const sqlLit = (v) => (v === null || v === undefined ? "null" : "'" + String(v).replaceAll("'", "''") + "'")
export const sqlArr = (list, type = "text") => `array[${list.map(sqlLit).join(",")}]::${type}[]`

export function psqlRunner({ psql, port, password }) {
  guardPort(port, "psql")
  return (sql) => new Promise((resolve, reject) => {
    const child = execFile(psql, ["-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-h", "127.0.0.1", "-p", String(port), "-U", "boombignose", "-d", "boombignose", "-f", "-"],
      { env: { ...process.env, PGPASSWORD: password, PGCONNECT_TIMEOUT: "10" }, maxBuffer: 64 << 20 },
      (err, stdout, stderr) => (err ? reject(new Error(String(stderr || err.message).trim())) : resolve(stdout.trim())))
    child.stdin.end(sql)
  })
}
export async function sqlJSON(run, sql) {
  const out = await run(sql)
  return out ? JSON.parse(out) : null
}

// One signed-in account: a cookie jar over fetch with the same-origin headers the daemon requires.
export class Session {
  constructor(origin, name) { this.origin = origin; this.name = name; this.jar = new Map() }
  cookie() { return [...this.jar].map(([k, v]) => `${k}=${v}`).join("; ") }
  keep(res) {
    for (const c of res.headers.getSetCookie()) {
      const [pair, ...attrs] = c.split(";")
      const i = pair.indexOf("=")
      const expired = attrs.some((a) => /^\s*max-age=(0|-)/i.test(a))
      if (expired) this.jar.delete(pair.slice(0, i).trim())
      else this.jar.set(pair.slice(0, i).trim(), pair.slice(i + 1))
    }
  }
  async call(method, path, body, timeoutMs = 180_000) {
    const isForm = typeof FormData !== "undefined" && body instanceof FormData
    const res = await fetch(this.origin + path, {
      method, redirect: "manual", signal: AbortSignal.timeout(timeoutMs),
      headers: { Origin: this.origin, "Sec-Fetch-Site": "same-origin", ...(this.jar.size && { Cookie: this.cookie() }), ...(!isForm && body !== undefined && { "Content-Type": "application/json" }) },
      body: isForm || body === undefined ? body : JSON.stringify(body),
    })
    this.keep(res)
    const text = await res.text()
    let json = null
    try { json = text ? JSON.parse(text) : null } catch { json = { raw: text } }
    return { status: res.status, json }
  }
  async must(method, path, body, ok = [200, 201, 204]) {
    const r = await this.call(method, path, body)
    if (!ok.includes(r.status)) throw new Error(`${this.name}: ${method} ${path} -> HTTP ${r.status} ${JSON.stringify(r.json).slice(0, 300)}`)
    return r.json
  }
}

// Password sign-in, then the TOTP step-up. A code is accepted once per 30 s window, so a
// replayed code (same account signed in twice in one window) waits for the next window.
export async function signIn(origin, email, password, totpSecret) {
  for (let attempt = 0; attempt < 3; attempt++) {
    const s = new Session(origin, email)
    const login = await s.call("POST", "/api/auth/login", { email, password })
    if (login.status !== 200) throw new Error(`sign-in ${email}: HTTP ${login.status} ${JSON.stringify(login.json)}`)
    if (!login.json?.needs_mfa) return s
    const mfa = await s.call("POST", "/api/auth/mfa/totp", { code: totpCode(totpSecret) })
    if (mfa.status === 200) return s
    await delay(30_000 - (Date.now() % 30_000) + 500)
  }
  throw new Error(`TOTP step-up for ${email} failed three windows in a row`)
}
