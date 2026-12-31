// Issuing a vendor withholding certificate (50 ทวิ) as the installed desktop app's database runs it.
//
// pgTAP runs as Supabase's `postgres` on a database whose pgcrypto lives in an `extensions` schema, so
// a statement that only works there passes every pgTAP file. The desktop bundle differs: ERP migrations
// are applied by the cluster's bootstrap superuser (`boombignose`), every definer function belongs to
// that role, `postgres` is a nologin placeholder, and the prelude installs pgcrypto into `public`
// (packaging/postgres/prelude-after-auth.sql, obserp/internal/bundle/auth.go). This test builds that
// shape in a throwaway database inside the job's test cluster and issues certificates through the
// same commands the app calls, once with plain tax IDs and once with encrypted ones (the audited reveal).
//
// Run from the repository root with the lane's stack up: node db/tests/vendor-certificate-desktop-owner.test.mjs
import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { createHash, randomUUID } from "node:crypto"
import { readFileSync, readdirSync, realpathSync } from "node:fs"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
assert.ok(isolation.db >= 55000 && isolation.db < 60000)

// Stands in for the desktop's `boombignose`. A per-run name cannot clash with a role another test leaves in the cluster.
const owner = `boombignose_owner_${randomUUID().slice(0, 8)}`
const database = `desktop_cert_${randomUUID().replaceAll("-", "")}`
const run = (target, input, user = isolation.superuser) => execFileSync(".local-stack/bin/psql", ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", user, "-d", target], { input, encoding: "utf8", stdio: ["pipe", "pipe", "pipe"] }).trim()
assert.equal(run("postgres", "show port"), String(isolation.db))
// Every statement below runs with the desktop owner as the session user.
const asOwner = input => run(database, `set session authorization ${owner};\n${input}`).split("\n").at(-1)
const failure = input => { try { asOwner(input) } catch (error) { return String(error.stderr ?? error) } throw new Error("Expected the statement to be refused") }

const org = randomUUID(), user = randomUUID(), vendor = randomUUID(), bills = [randomUUID(), randomUUID()]
const png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNgAAAAAgABSK+kcQAAAABJRU5ErkJggg=="
// The server hashes the data URL with Node's SHA-256 and stores it as the receipt; the database must agree.
const receiptHash = createHash("sha256").update(png).digest("hex")
const lookup = digit => `${"a".repeat(64)}.${String(digit).repeat(64)}`
const claims = `set local role authenticated; select set_config('request.jwt.claims','{"sub":"${user}","role":"authenticated","aal":"aal1"}',true)`
const receipt = runId => { const id = randomUUID(); return [id, `insert into public.vendor_signature_checks(id,org_id,run_id,actor_id,signature_sha256) values('${id}','${org}','${runId}','${user}','${receiptHash}');`] }
const today = "(now() at time zone 'Asia/Bangkok')::date"
const pay = (key, bill) => `select public.run_vendor_payment('${org}','${key}',${today},jsonb_build_array(jsonb_build_object('cost_id','${bill}','rate_bps',300,'form','pnd53','income_type','service_40_8')))`

try {
  run("postgres", `create role ${owner} superuser login`)
  run("postgres", `create database ${database} owner ${owner};`)
  asOwner(`create schema auth authorization boombignose_auth;\n${readFileSync("obserp/internal/bundle/slim_auth.sql", "utf8")}`)
  // What the desktop bundle runs: the prelude, then every migration in order, all as the owner.
  for (const file of ["packaging/postgres/prelude-after-auth.sql", ...readdirSync("db/migrations").filter(name => name.endsWith(".sql")).sort().map(name => `db/migrations/${name}`)]) {
    try { asOwner(`begin;\n${readFileSync(file, "utf8")}\ncommit;`) } catch (error) { throw new Error(`${file} failed as ${owner}: ${error.stderr ?? error}`) }
  }

  // The conditions that make this the desktop and not Supabase.
  assert.equal(asOwner("select current_user"), owner)
  assert.equal(asOwner("select to_regprocedure('public.digest(text,text)') is not null"), "t", "pgcrypto is installed in public")
  assert.equal(asOwner("select to_regprocedure('extensions.digest(text,text)') is null"), "t", "there is no extensions.digest")
  assert.equal(asOwner("select pg_get_userbyid(proowner) from pg_proc where oid='public.issue_vendor_payment_certificates(uuid,uuid,text,text,boolean,jsonb,uuid)'::regprocedure"), owner, "the issuing command belongs to the desktop owner")
  assert.equal(asOwner("select count(*) from pg_proc p join pg_namespace n on n.oid=p.pronamespace where n.nspname in ('public','private') and pg_get_userbyid(p.proowner)='postgres'"), "0", "postgres owns nothing")

  // A fresh workspace: owner, a payer profile, one vendor with an address and tax ID, two bills.
  asOwner(`begin;
    update private.authentication_policy set totp_required=false;
    insert into auth.users(id) values('${user}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic desktop workspace','synthetic-desktop-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${user}','owner');
    insert into public.org_settings(org_id,legal_name,business_address,tax_id) values('${org}','Synthetic payer','1 Example Road','0000000000001')
      on conflict(org_id) do update set legal_name=excluded.legal_name,business_address=excluded.business_address,tax_id=excluded.tax_id;
    insert into public.vendors(id,org_id,name,tax_id,address) values('${vendor}','${org}','Synthetic payee','0000000000002','2 Example Road');
    insert into public.costs(id,org_id,category,amount_satang,incurred_on,vendor_id,purchase_cost_kind)
      select b,'${org}','other',100000,${today},'${vendor}','bill' from unnest(array['${bills[0]}','${bills[1]}']::uuid[]) b;
    commit;`)
  assert.equal(asOwner(`select count(*) from public.protected_tax_ids where org_id='${org}' and legacy is not null`), "2", "the payer's and the vendor's tax IDs start as server-held values")

  // 1. Plain tax IDs: pay a bill, then issue.
  const firstRun = asOwner(`begin; ${claims}; ${pay(randomUUID(), bills[0])}; commit;`)
  const [firstReceipt, firstInsert] = receipt(firstRun)
  const issueFirst = (id, extra = "") => `select public.issue_vendor_payment_certificates('${org}','${firstRun}','Synthetic signer','${png}',true,'{}'::jsonb,'${id}'${extra})`
  asOwner(firstInsert)
  assert.equal(asOwner(`begin; ${claims}; ${issueFirst(firstReceipt)}; commit;`), firstRun, "certificates are issued with plain tax IDs")
  assert.equal(asOwner(`select documents->0->>'payerTaxId'||'/'||(documents->0->>'payeeTaxId') from public.vendor_payment_certificates where run_id='${firstRun}'`), "0000000000001/0000000000002")
  assert.equal(asOwner(`select count(*) from public.vendor_signature_checks where run_id='${firstRun}'`), "0", "the receipt is consumed")

  // 2. Encrypted tax IDs: the app protects them after each save. The first call is refused, the audited reveal
  // returns ciphertext for the server to open, and the same command succeeds with the server's proof.
  asOwner(`update public.protected_tax_ids set legacy=null,ciphertext='p1.1.'||repeat('A',16)||'.'||repeat('B',22)||'.abc',
    lookup=case source when 'org' then '${lookup(1)}' else '${lookup(2)}' end where org_id='${org}' and source in ('org','vendor')`)
  const secondRun = asOwner(`begin; ${claims}; ${pay(randomUUID(), bills[1])}; commit;`)
  const [secondReceipt, secondInsert] = receipt(secondRun)
  asOwner(secondInsert)
  const issueSecond = extra => `select public.issue_vendor_payment_certificates('${org}','${secondRun}','Synthetic signer','${png}',true,'{}'::jsonb,'${secondReceipt}'${extra})`
  assert.match(failure(`begin; ${claims}; ${issueSecond("")}; commit;`), /Protected tax ID must be revealed by the ERP server/)
  assert.equal(asOwner(`begin; ${claims}; select count(*) from public.reveal_tax_ids('${org}','tax_filing',jsonb_build_array(
    jsonb_build_object('source','org','id','${org}','year',0),jsonb_build_object('source','vendor','id','${vendor}','year',0))) where ciphertext is not null and legacy is null; commit;`), "2", "the reveal returns ciphertext only")
  assert.equal(asOwner(`begin; ${claims}; ${issueSecond(`,jsonb_build_array(
    jsonb_build_object('s','org','i','${org}','y',0,'v','0000000000001','l','${lookup(1)}'),
    jsonb_build_object('s','vendor','i','${vendor}','y',0,'v','0000000000002','l','${lookup(2)}'))`)}; commit;`), secondRun, "certificates are issued with encrypted tax IDs")
  assert.equal(asOwner(`select documents->0->>'payerTaxId'||'/'||(documents->0->>'payeeTaxId') from public.vendor_payment_certificates where run_id='${secondRun}'`), "0000000000001/0000000000002")
  assert.equal(asOwner(`select count(*) from public.security_events where org_id='${org}' and event='field_revealed'`), "1", "the reveal is audited")

  // Nothing here widened who can read a tax ID.
  assert.equal(asOwner(`select concat_ws(',',
    has_table_privilege('authenticated','public.protected_tax_ids','select'), has_table_privilege('service_role','public.protected_tax_ids','select'),
    has_function_privilege('authenticated','private.tax_id_for_issue(uuid,text,uuid,integer)','execute'), has_function_privilege('service_role','private.tax_id_for_issue(uuid,text,uuid,integer)','execute'),
    has_function_privilege('anon','public.reveal_tax_ids(uuid,text,jsonb)','execute'), has_function_privilege('service_role','public.reveal_tax_ids(uuid,text,jsonb)','execute'),
    has_function_privilege('anon','public.issue_vendor_payment_certificates(uuid,uuid,text,text,boolean,jsonb,uuid)','execute'), has_function_privilege('service_role','public.issue_vendor_payment_certificates(uuid,uuid,text,text,boolean,jsonb,uuid,jsonb)','execute'))`),
  "f,f,f,f,f,f,f,f")
  console.log("PASS desktop owner: certificates issue with plain and encrypted tax IDs, receipt hash matches Node SHA-256, reveal audited, no privilege widened")
} finally {
  run("postgres", `drop database if exists ${database} with (force);`)
  run("postgres", `drop role if exists ${owner};`)
}
