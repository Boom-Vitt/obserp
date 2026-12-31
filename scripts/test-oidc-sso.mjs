import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { createHmac, randomBytes, randomUUID } from "node:crypto"
import { mkdirSync, openSync, readFileSync, realpathSync, rmSync } from "node:fs"
import { createServer } from "node:http"
import { resolve } from "node:path"
import { reservedPort } from "./qa/isolation.mjs"
import { totpCode } from "./totp-code.ts"

// Workspace OIDC against the built obserpd and the plain PostgreSQL 16 stack (.github/scripts/pg-stack.sh start).
// obserpd's native OIDC callback has no provider wired in yet, so the provider exchange itself (signature refusal,
// JIT provisioning, repeat login) lives in Go tests and db/tests/workspace_oidc.sql; see docs/OIDC_SSO.md. Here every
// access decision is read through obserpd over HTTP from a password + TOTP login or an SSO-granted session.
assert.equal(process.env.GITHUB_ACTIONS, "true", "This fixture runs only against the isolated CI stack")
const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const directory = resolve(".audit/oidc-ci")
rmSync(directory, { recursive: true, force: true })
mkdirSync(directory, { recursive: true, mode: 0o700 })
const obserpdData = `${directory}/obserpd-data`
mkdirSync(obserpdData, { recursive: true, mode: 0o700 })
const log = openSync(`${directory}/runtime.log`, "a", 0o600)
const logTail = () => { try { return readFileSync(`${directory}/runtime.log`, "utf8").trim().split("\n").slice(-40).join("\n") } catch { return "" } }
const sql = statement => {
  try { return execFileSync(".local-stack/bin/psql", ["-XqAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"], { input: statement, encoding: "utf8", stdio: ["pipe", "pipe", log] }).trim() }
  catch { throw new Error("OIDC fixture SQL failed") }
}
assert.equal(sql("show port"), String(isolation.db))
// A statement run as the signed-in role with the claims a session token would carry.
const as = (claims, statement) => sql(`begin; set local role authenticated;
  select set_config('request.jwt.claims','${JSON.stringify({ role: "authenticated", ...claims })}',true);
  ${statement}; commit;`).split("\n").filter(line => line !== "").at(-1)
const databaseURL = `postgresql://postgres:${readFileSync(".local-stack/pg.password", "utf8").trim()}@127.0.0.1:${isolation.db}/postgres`

const obserpdBin = `${directory}/obserpd`
execFileSync("go", ["build", "-o", obserpdBin, "./cmd/obserpd"], { cwd: resolve("obserp"), env: { ...process.env, CGO_ENABLED: "0" }, stdio: ["ignore", log, log] })

// A free loopback port, never one of the owner's installs (scripts/qa/isolation.mjs).
const reserve = async () => {
  const server = createServer()
  let port
  do {
    port = await new Promise(done => server.listen(0, "127.0.0.1", () => done(server.address().port)))
    await new Promise(done => server.close(done))
  } while (reservedPort(port))
  return port
}
const org = randomUUID(), provider = `custom:ws-${org}`, issuer = "https://203.0.113.1/oidc"
const [member, owner, ssoMember, client] = [randomUUID(), randomUUID(), randomUUID(), randomUUID()]
const email = name => `${name}-${org}@example.invalid`
const password = randomBytes(32).toString("base64url")
// base32 of 20 random bytes, the seed format obserpd stores in auth.mfa_factors.secret.
const base32 = () => [...randomBytes(32)].map(byte => "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"[byte & 31]).join("")
const [secret, ownerSecret] = [base32(), base32()]
const jwtSecret = randomBytes(32).toString("hex")
let obserpd

try {
  // A member with no account type is sent to /onboarding (requireOrgContext), so every user carries one.
  sql(`insert into auth.users(id,aud,role,email,encrypted_password,email_confirmed_at,raw_user_meta_data)
      select id,'authenticated','authenticated',address,extensions.crypt('${password}',extensions.gen_salt('bf')),now(),'{"segment":"individual"}'
      from (values('${member}'::uuid,'${email("member")}'),('${owner}'::uuid,'${email("owner")}'),('${ssoMember}'::uuid,'${email("sso")}')) u(id,address);
    insert into auth.mfa_factors(user_id,factor_type,status,secret) values('${member}','totp','verified','${secret}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic OIDC','oidc-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${member}','member'),('${org}','${owner}','owner'),('${org}','${ssoMember}','member');
    insert into public.user_roles(org_id,user_id,role_key) values('${org}','${member}','sales'),('${org}','${ssoMember}','sales');
    insert into public.clients(id,org_id,name) values('${client}','${org}','Synthetic SSO customer');
    insert into auth.identities(user_id,provider,provider_id,identity_data,created_at,updated_at)
      values('${ssoMember}','${provider}','sso-subject-${org}','{"sub":"sso-subject-${org}"}',now(),now());
    insert into auth.custom_oauth_providers(provider_type,identifier,name,client_id,issuer,scopes,cached_discovery,discovery_cached_at)
      values('oidc','${provider}','Synthetic OIDC','fixture-client','${issuer}',array['openid','email'],'{"issuer":"${issuer}"}',now());`)
  // The same read succeeds before the workspace requires SSO, so the refusal below is the policy's doing.
  assert.equal(as({ sub: member, aal: "aal2" }, `select count(*) > 0 from public.memberships where org_id='${org}'`), "t")
  as({ sub: owner, aal: "aal1" }, `select public.set_workspace_sso_policy('${org}',true,false,true,'sales')`)
  assert.equal(sql(`select require_sso from public.workspace_sso where org_id='${org}'`), "t")
  // The owner enrols TOTP only now, after the policy above was set with a password session.
  sql(`insert into auth.mfa_factors(user_id,factor_type,status,secret) values('${owner}','totp','verified','${ownerSecret}')`)

  const app = `http://127.0.0.1:${await reserve()}`
  obserpd = spawn(obserpdBin, ["-listen", app.slice(7), "-data-dir", obserpdData], {
    env: { ...process.env, OBSERP_DATABASE_URL: databaseURL, OBSERP_DATA: obserpdData, SUPABASE_JWT_SECRET: jwtSecret, OBSERP_MFA_OPTIONAL: "1" },
    stdio: ["ignore", log, log],
  })
  for (let attempt = 0; ; attempt++) {
    assert.equal(obserpd.exitCode, null, "obserpd exited")
    try { if ((await fetch(`${app}/api/health`)).ok) break } catch {}
    assert(attempt < 200, "obserpd did not become ready")
    await new Promise(done => setTimeout(done, 100))
  }
  const health = await (await fetch(`${app}/api/health`)).json()
  assert.equal(health.ok, true)
  assert.equal(health.kernel, "obserpd")
  // Module reads over HTTP. A granted read returns 200 with the synthetic customer; a refusal returns its error and never shows it.
  const clients = async headers => {
    const response = await fetch(`${app}/api/v2/commercial/clients`, { headers })
    const text = await response.text()
    let error = null
    try { error = JSON.parse(text).error ?? null } catch {}
    return { status: response.status, error, sees: text.includes(client) }
  }
  const granted = async (headers, message) => assert.deepEqual(await clients(headers), { status: 200, error: null, sees: true }, message)
  const refused = async (headers, [status, error], message) => assert.deepEqual(await clients(headers), { status, error, sees: false }, message)
  const ssoRefusal = [403, "forbidden"]
  await refused({}, [401, "authentication_required"], "Unauthenticated module request must fail closed")
  const oidcStart = await fetch(`${app}/api/auth/oidc/start`)
  assert.equal(oidcStart.status, 200)
  const oidcStartBody = await oidcStart.json()
  assert(oidcStartBody.state && oidcStartBody.nonce && oidcStartBody.code_challenge)
  assert.equal(oidcStartBody.code_challenge_method, "S256")
  const callback = await fetch(`${app}/api/auth/oidc/callback?state=${oidcStartBody.state}&code=fixture`)
  assert.equal(callback.status, 503, "An OIDC callback without a configured provider must refuse")
  assert.equal((await callback.json()).error, "oidc_not_configured")
  console.log("PASS built obserpd serves PKCE S256 OIDC starts and refuses unconfigured callbacks")

  assert.equal(as({ sub: member, aal: "aal2" }, `select count(*) from public.memberships where org_id='${org}'`), "0", "Password session bypassed mandatory SSO")
  assert.equal(as({ sub: member, aal: "aal1" }, "select public.required_workspace_sso()"), org)
  console.log("PASS a password session without a workspace SSO grant cannot read the workspace")

  // Password, then TOTP, through obserpd's own endpoints; returns the session cookie before and after the step-up.
  const sameOrigin = cookie => ({ "content-type": "application/json", origin: app, "sec-fetch-site": "same-origin", ...(cookie ? { cookie } : {}) })
  const signIn = async (who, totpSecret) => {
    const login = await fetch(`${app}/api/auth/login`, { method: "POST", headers: sameOrigin(), body: JSON.stringify({ email: email(who), password }) })
    assert.equal(login.status, 200)
    assert.equal((await login.json()).needs_mfa, true)
    const aal1 = login.headers.get("set-cookie")?.split(";")[0]
    assert(aal1, "obserpd CookieVault cookie missing")
    const stepUp = await fetch(`${app}/api/auth/mfa/totp`, { method: "POST", headers: sameOrigin(aal1), body: JSON.stringify({ code: totpCode(totpSecret) }) })
    assert.equal(stepUp.status, 200)
    assert.equal((await stepUp.json()).aal, "aal2")
    const aal2 = stepUp.headers.get("set-cookie")?.split(";")[0]
    assert(aal2 && aal2 !== aal1, "The step-up must reissue the session cookie")
    return { aal1: { cookie: aal1 }, aal2: { cookie: aal2 } }
  }
  const memberSession = await signIn("member", secret)
  await refused(memberSession.aal2, ssoRefusal, "A password + TOTP session must not bypass mandatory workspace SSO")
  console.log("PASS enrolled member completes obserpd password + TOTP step-up, and mandatory SSO still refuses it over HTTP")

  // obserpd's OIDC callback has no provider yet, so this writes what a provider callback records (flow, OAuth
  // session, grant through the same commands) and signs that session's token with obserpd's own key.
  const [flow, ssoSession, passwordSession] = [randomUUID(), randomUUID(), randomUUID()]
  sql(`begin;
    insert into auth.flow_state(id,user_id,auth_code,authentication_method,code_challenge,code_challenge_method,provider_type,auth_code_issued_at,created_at,updated_at)
      values('${flow}','${ssoMember}','${flow}','oauth','fixture-challenge','s256','${provider}',now(),now(),now());
    insert into auth.sessions(id,user_id,created_at,updated_at,aal) values('${ssoSession}','${ssoMember}',now(),now(),'aal1'),('${passwordSession}','${ssoMember}',now(),now(),'aal1');
    insert into auth.mfa_amr_claims(id,session_id,authentication_method,created_at,updated_at)
      values(gen_random_uuid(),'${ssoSession}','oauth',now(),now()),(gen_random_uuid(),'${passwordSession}','password',now(),now());
    select public.prepare_workspace_sso('${org}','${flow}');
    delete from auth.flow_state where id='${flow}';
    select public.complete_workspace_sso('${org}','${flow}','${ssoMember}','${ssoSession}');
    commit;`)
  const bearer = session => {
    const part = value => Buffer.from(JSON.stringify(value)).toString("base64url")
    const body = `${part({ alg: "HS256", typ: "JWT" })}.${part({ sub: ssoMember, role: "authenticated", aal: "aal1", session_id: session, exp: Math.floor(Date.now() / 1000) + 300 })}`
    return { authorization: `Bearer ${body}.${createHmac("sha256", jwtSecret).update(body).digest("base64url")}` }
  }
  await granted(bearer(ssoSession), "A session with a workspace SSO grant must read the workspace over HTTP")
  await refused(bearer(passwordSession), ssoRefusal, "The same member's session without the grant must be refused")
  console.log("PASS an SSO-granted session reads the workspace over HTTP, and the member's other session cannot")

  const ownerSession = await signIn("owner", ownerSecret)
  await refused(ownerSession.aal1, [403, "step_up_required"], "An enrolled owner at AAL1 must not read the workspace")
  await granted(ownerSession.aal2, "Verified owner recovery access was lost")
  console.log("PASS owner signs in with password + TOTP and recovers access while workspace SSO remains mandatory; AAL1 cannot")

  execFileSync("go", ["test", "-count=1", "./internal/nativeauth/...", "./internal/erpcore/...", "./cmd/obserpd/...", "-run", "OIDC|SSO|TOTP"], {
    cwd: resolve("obserp"), env: { ...process.env, CGO_ENABLED: "0" }, stdio: ["ignore", log, log],
  })
  console.log("PASS Go nativeauth/erpcore/obserpd OIDC, SSO and TOTP test suites")
} catch (error) {
  const tail = logTail()
  if (tail) console.error(tail)
  throw error
} finally {
  if (obserpd && obserpd.exitCode === null) {
    obserpd.kill("SIGTERM")
    await new Promise(done => { obserpd.once("exit", done); setTimeout(() => { obserpd.kill("SIGKILL"); done() }, 3000).unref() })
  }
  sql(`delete from public.organizations where id='${org}'; delete from auth.custom_oauth_providers where identifier='${provider}';
    delete from auth.users where id in ('${member}','${owner}','${ssoMember}');`)
}
