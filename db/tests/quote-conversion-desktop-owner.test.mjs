// Converting an accepted quote into a deposit invoice and then the final invoice, as the installed desktop
// app's database runs it.
//
// pgTAP runs as `postgres`, so a guard that only trusts `current_user='postgres'` passes every
// pgTAP file. On the desktop the cluster's bootstrap superuser `boombignose` applies every migration
// (obserp/internal/bundle/postgres.go applyMigrations), so the security definer conversion command
// belongs to that role and private.guard_quote_record() sees `boombignose`. There pgcrypto lives in
// `public`, not `extensions` (packaging/postgres/prelude-after-auth.sql). This test
// builds that shape in a throwaway database inside the job's test cluster and converts a quote
// through the command the app calls (app/(app)/quotes/actions.ts convertQuoteToInvoice).
//
// The guard names the role, so the owner must be called exactly `boombignose`: pg-stack.sh makes it the
// test cluster's bootstrap superuser, as the desktop does.
//
// Run from the repository root with the lane's stack up: node db/tests/quote-conversion-desktop-owner.test.mjs
import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { randomUUID } from "node:crypto"
import { readFileSync, readdirSync, realpathSync } from "node:fs"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
assert.ok(isolation.db >= 55000 && isolation.db < 60000)

// The cluster's bootstrap superuser is the desktop's own `boombignose` (pg-stack.sh PG_SUPERUSER).
const owner = isolation.superuser
const database = `desktop_quote_${randomUUID().replaceAll("-", "")}`
const run = (target, input, user = owner) => execFileSync(".local-stack/bin/psql", ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", user, "-d", target], { input, encoding: "utf8", stdio: ["pipe", "pipe", "pipe"] }).trim()
assert.equal(run("postgres", "show port"), String(isolation.db))
// Every statement below runs with the desktop owner as the session user.
const asOwner = input => run(database, `set session authorization ${owner};\n${input}`).split("\n").at(-1)
const failure = input => { try { asOwner(input) } catch (error) { return String(error.stderr ?? error) } throw new Error("Expected the statement to be refused") }

const org = randomUUID(), user = randomUUID(), client = randomUUID(), quote = randomUUID()
const claims = `set local role authenticated; select set_config('request.jwt.claims','{"sub":"${user}","role":"authenticated","aal":"aal1"}',true)`
const signedIn = sql => asOwner(`begin; ${claims}; ${sql}; commit;`)

try {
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
  assert.equal(asOwner("select prosrc not like '%extensions.%' from pg_proc where oid='private.guard_quote_record()'::regprocedure"), "t", "the quote guard uses no extensions.* object")
  assert.equal(asOwner("select pg_get_userbyid(proowner) from pg_proc where oid='public.convert_accepted_quote(uuid,uuid,uuid,jsonb,bigint,integer)'::regprocedure"), owner, "the conversion command belongs to the desktop owner")
  assert.equal(asOwner("select count(*) from pg_proc p join pg_namespace n on n.oid=p.pronamespace where n.nspname in ('public','private') and pg_get_userbyid(p.proowner)='postgres'"), "0", "postgres owns nothing")

  // A workspace owner with one accepted two-line quote.
  asOwner(`begin;
    update private.authentication_policy set totp_required=false;
    insert into auth.users(id) values('${user}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic desktop workspace','synthetic-desktop-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${user}','owner');
    insert into public.clients(id,org_id,name) values('${client}','${org}','Synthetic buyer');
    commit;`)
  signedIn(`insert into public.quotes(id,org_id,client_id,number) values('${quote}','${org}','${client}','SYN-DESKTOP-1');
    insert into public.quote_items(org_id,quote_id,description,quantity,unit_price_satang,tax_rate_bps) values
      ('${org}','${quote}','Synthetic service',2,50000,0),('${org}','${quote}','Synthetic setup',1,20000,0);
    update public.quotes set status='sent' where id='${quote}';
    update public.quotes set status='accepted' where id='${quote}'`)
  assert.equal(asOwner(`select status from public.quotes where id='${quote}'`), "accepted")

  // 1. A deposit invoice (accepted -> converted, project link written by the command).
  const deposit = signedIn(`select public.convert_accepted_quote('${org}','${quote}','${randomUUID()}',null,30000,null)`)
  assert.match(deposit, /^[0-9a-f-]{36}$/, "the deposit conversion returns an invoice")
  assert.equal(asOwner(`select concat_ws('/',q.status,q.converted_invoice_id='${deposit}',q.project_id=p.id,i.quote_invoice_kind,i.amount_satang>0)
    from public.quotes q join public.projects p on p.source_quote_id=q.id join public.invoices i on i.id='${deposit}' where q.id='${quote}'`), "converted/t/t/deposit/t")

  // 2. The final invoice for the remaining lines (converted -> converted, conversion link rewritten).
  const final = signedIn(`select public.convert_accepted_quote('${org}','${quote}','${randomUUID()}')`)
  assert.match(final, /^[0-9a-f-]{36}$/, "the final conversion returns an invoice")
  assert.notEqual(final, deposit)
  assert.equal(asOwner(`select concat_ws('/',status,converted_invoice_id='${final}') from public.quotes where id='${quote}'`), "converted/t")
  assert.equal(asOwner(`select count(*) from public.invoices where source_quote_id='${quote}' and status<>'cancelled'`), "2")
  assert.equal(asOwner(`select count(*) from public.quote_items where quote_id='${quote}' and invoiced_quantity<>quantity`), "0", "every line is billed")

  // The signed-in user still cannot change the status or the conversion links directly.
  assert.match(failure(`begin; ${claims}; update public.quotes set status='accepted' where id='${quote}'; commit;`), /Invalid quote transition/)
  assert.match(failure(`begin; ${claims}; update public.quotes set converted_invoice_id=null where id='${quote}'; commit;`), /Conversion links require the transaction command/)
  console.log("PASS desktop owner: an accepted quote converts to a deposit and a final invoice, direct status and link writes still refused")
} finally {
  run("postgres", `drop database if exists ${database} with (force);`)
}
