import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { readFileSync, readdirSync, realpathSync } from "node:fs"
import { randomUUID } from "node:crypto"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
assert.ok(isolation.db >= 55000 && isolation.db < 60000)
const database = `branch_upgrade_${randomUUID().replaceAll("-", "")}`
const superuser = process.env.PG_SUPERUSER || isolation.superuser || "postgres"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", superuser, "-d"]
const sql = (input, target = database) => execFileSync(".local-stack/bin/psql", [...args, target], { input, encoding: "utf8", stdio: ["pipe", "pipe", "pipe"] }).trim()
assert.equal(sql("show port", "postgres"), String(isolation.db))
const org = randomUUID(), owner = randomUUID(), buyer = randomUUID(), vendor = randomUUID(), cost = randomUUID()
const invoices = Array.from({ length: 5 }, () => randomUUID())
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","sub":"${owner}","aal":"aal2"}',true); set local role authenticated;`
const files = readdirSync("db/migrations").filter(name => name.endsWith(".sql")).sort()
const completion = files.filter(name => /_(branch_document_completion|abbreviated_full_replacement)\.sql$/.test(name))
assert.equal(completion.length, 2)
// The baseline is every migration before the branch completion; the upgrade applies it and everything after, in order.
const deferred = files.filter(name => name >= completion[0])
try {
  sql(`create database ${database};`, "postgres")
  sql(`create schema auth authorization boombignose_auth;\n${readFileSync("obserp/internal/bundle/slim_auth.sql", "utf8")}`)
  for (const file of ["packaging/postgres/prelude-after-auth.sql", ...files.filter(name => !deferred.includes(name)).map(name => `db/migrations/${name}`)]) {
    let source = readFileSync(file, "utf8")
    // Supabase already owns these roles; its migration owner cannot recreate BYPASSRLS roles.
    if (file === "packaging/postgres/prelude-after-auth.sql") source = source.replace(
      /create role (anon|authenticated|service_role) nologin(?: bypassrls)?;/g,
      (statement, role) => `if not exists(select 1 from pg_roles where rolname='${role}') then ${statement} end if;`,
    )
    sql(`begin;${source}\ncommit;`)
  }
  sql(`begin;
    insert into auth.users(id) values('${owner}');
    insert into auth.mfa_factors(id,user_id,status,factor_type) values('${randomUUID()}','${owner}','verified','totp');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic branch upgrade','branch-upgrade-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
    insert into public.clients(id,org_id,name,billing_address) values('${buyer}','${org}','Synthetic buyer','Synthetic address');
    insert into public.vendors(id,org_id,name) values('${vendor}','${org}','Synthetic supplier');
    ${actor}
    select public.update_tax_business_profile('${org}','Synthetic seller','Synthetic address','1111111111119',true,700,true,'Head office');
    select public.save_org_branch('${org}','00000','Head office',null,null,true);
    reset role;
    ${invoices.map(id => `insert into public.invoices(id,org_id,client_id,number) values('${id}','${org}','${buyer}','DRAFT-${id}');
      insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang,tax_rate_bps) values('${org}','${id}','Synthetic line',10700,700);`).join("\n")}
    ${actor}
    select public.issue_invoice('${org}','${invoices[0]}',(select version from public.invoices where id='${invoices[0]}'),'${randomUUID()}');
    select public.issue_tax_invoice('${org}','${invoices[1]}',(select version from public.invoices where id='${invoices[1]}'),'${randomUUID()}','ABB','00000');
    select public.issue_tax_invoice('${org}','${invoices[2]}',(select version from public.invoices where id='${invoices[2]}'),'${randomUUID()}','TX','00000');
    select public.create_purchase_order('${org}','${vendor}',current_date);
    select public.create_expense_claim('${org}','Synthetic upgrade expense');
    insert into public.quotes(org_id,client_id,number) values('${org}','${buyer}',public.reserve_document_number('${org}','quote',extract(year from current_date)::integer));
    reset role;
    insert into public.costs(id,org_id,category,amount_satang,incurred_on,vendor_id,purchase_cost_kind) values('${cost}','${org}','other',10000,current_date,'${vendor}','bill');
    ${actor}
    select public.record_purchase_withholding('${org}','${cost}',current_date,'pnd53','service_40_8',300);
    select public.run_vendor_payment('${org}','${randomUUID()}',current_date,'[{"cost_id":"${cost}"}]');
    reset role;
    set constraints all immediate;
    -- Historical synthetic evidence predates this upgrade and the current tax year.
    alter table public.invoice_snapshots disable trigger user;
    update public.invoice_snapshots set number='ABB-00000-2025-000001',snapshot=jsonb_set(jsonb_set(snapshot,'{document,issueDate}','"2025-12-31"'),'{document,number}','"ABB-00000-2025-000001"') where invoice_id='${invoices[1]}';
    alter table public.invoices disable trigger user;
    update public.invoices set number='ABB-00000-2025-000001',issue_date='2025-12-31' where id='${invoices[1]}';
    alter table public.invoices enable trigger user;
    alter table public.invoice_snapshots enable trigger user;
    commit;`)
  const before = sql(`select jsonb_agg(jsonb_build_object('number',number,'snapshot',snapshot) order by id) from public.invoice_snapshots where org_id='${org}'`)
  for (const name of deferred) sql(`begin;${readFileSync(`db/migrations/${name}`, "utf8")}\ncommit;`)
  assert.equal(sql("select has_column_privilege('service_role','public.invoice_tax_replacements','snapshot','SELECT')"), "t")
  assert.equal(sql(`select jsonb_agg(jsonb_build_object('number',number,'snapshot',snapshot) order by id) from public.invoice_snapshots where org_id='${org}'`), before)
  assert.equal(sql(`select abb_eligible from public.org_branches where org_id='${org}' and branch_code='00000'`), "f")
  sql(`begin;${actor}
    select public.issue_invoice('${org}','${invoices[3]}',(select version from public.invoices where id='${invoices[3]}'),'${randomUUID()}');
    select public.save_org_branch('${org}','00001','Synthetic new branch',null,null,true);
    select public.issue_invoice('${org}','${invoices[4]}',(select version from public.invoices where id='${invoices[4]}'),'${randomUUID()}','00001',null);
    select public.replace_abbreviated_tax_invoice('${org}','${invoices[1]}',(select issued_snapshot_id from public.invoices where id='${invoices[1]}'),'${randomUUID()}','Synthetic full buyer','Synthetic full address',true,null,null);
    commit;`)
  const year = sql("select extract(year from now() at time zone 'Asia/Bangkok')::integer")
  assert.equal(sql(`select number from public.invoices where id='${invoices[3]}'`), `INV-00000-${year}-000002`)
  assert.equal(sql(`select number from public.invoices where id='${invoices[4]}'`), `INV-00001-${year}-000001`)
  assert.equal(sql(`select snapshot->'document'->>'issueDate' from public.invoice_tax_replacements where org_id='${org}'`), "2025-12-31")
  assert.equal(sql(`select number from public.invoice_tax_replacements where org_id='${org}'`), `TX-00000-${year}-000002`)
  for (const kind of ["INV", "QUO", "PO", "EXP", "WHT50", "PAYRUN"]) {
    assert.ok(Number(sql(`select value from public.document_counters where org_id='${org}' and kind='${kind}-00000' and year=${year}`)) >= 1, `${kind} legacy counter was not carried forward`)
  }
  console.log("PASS baseline upgrade: unchanged historical numbers/snapshots, carried counters, independent new branch, legacy RPC, original-date replacement")
} finally {
  sql(`drop database if exists ${database} with (force);`, "postgres")
}
