import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync, realpathSync } from "node:fs"
import { randomUUID } from "node:crypto"

// Synthetic fixtures on the CI worktree's isolated stack only.
const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const org = randomUUID(), user = randomUUID(), key = randomUUID(), manager = randomUUID(), checker = randomUUID()
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal2","sub":"${user}"}',true);set local role authenticated;`
const capture = `select claim_id from public.capture_expense_claim('${org}','${key}','Synthetic receipt','2026-11-12','other','Synthetic receipt',12050)`
const sessions = []
function session(command, level = "read committed") {
  const child = spawn(psql, args)
  let output = ""
  const done = new Promise((resolve, reject) => {
    child.on("error", reject)
    child.stdout.on("data", bytes => { output += bytes })
    child.stderr.on("data", bytes => { output += bytes })
    child.on("close", code => resolve({ code, output }))
  })
  child.stdin.end(`begin isolation level ${level};set local statement_timeout='10s';${actor}${command};select pg_sleep(0.2);commit;`)
  sessions.push(done)
  return done
}
// Commit the first write only after the second request is blocked on it, with the old snapshot.
async function competing(first, second, level, refusal = /Review the matching expense claims|could not serialize access/, beforeSecond) {
  const name = randomUUID()
  const waitFor = condition => `do $$ begin loop
    perform pg_stat_clear_snapshot();
    exit when exists(select from pg_stat_activity where ${condition});
    perform pg_sleep(0.01);
  end loop; end $$`
  const winner = session(`${first};set local application_name='sent-${name}';
    ${waitFor(`application_name='next-${name}' and pg_backend_pid()=any(pg_blocking_pids(pid))`)}`, level)
  sql(`set statement_timeout='10s';${waitFor(`application_name='sent-${name}'`)}`)
  beforeSecond?.()
  const later = session(`set local application_name='next-${name}';${second}`, level)
  const [a, b] = await Promise.all([winner, later])
  assert.equal(a.code, 0, a.output)
  assert.notEqual(b.code, 0, `${level} allowed a stale submission`)
  assert.match(b.output, refusal)
}

const asStaff = command => sql(`begin;${actor}${command};commit;`).split("\n").at(-1)
const review = amount => asStaff(`select coalesce((select r->>'reviewed' from jsonb_array_elements(public.erp_ess_me('${org}')->'expense_reviews') r
  where r->>'date'=current_date::text and r->>'amount_satang'='${amount}'), 'none')`)
function linkedDraft(amount, category = "other") {
  const retry = randomUUID(), doc = randomUUID(), image = randomUUID(), raster = randomUUID()
  const capture = `select claim_id from public.capture_expense_claim('${org}','${retry}','Taxi',current_date,'${category}','Taxi',${amount})`
  const id = asStaff(capture)
  sql(`begin;insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by)
    select a,'${org}','expense_claim','${id}','${org}/expense_claim/${id}/'||a,'Synthetic.png',15,'image/png','${user}'
    from unnest(array['${image}','${raster}']::uuid[]) a;
    insert into public.ocr_documents(id,org_id,record_type,record_id,attachment_id,raster_attachment_id,page,total_pages,
      source_sha256,raster_sha256,original_fields,confirmed_fields,field_meta,model,warnings,created_by,review_key)
    values('${doc}','${org}','expense_claim','${id}','${image}','${raster}',1,1,repeat('a',64),repeat('b',64),'{}','{}','{}','synthetic','[]','${user}','${retry}');commit;`)
  return { id, capture, doc: `'${doc}'` }
}
try {
  sql(`begin;insert into auth.users(id) values('${user}'),('${manager}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic expense race','expense-race-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${user}','member'),('${org}','${manager}','owner');
    insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
      values('${org}','${user}',extract(year from now() at time zone 'Asia/Bangkok'),'${manager}',4);commit;`)
  const captures = await Promise.all(Array.from({ length: 6 }, () => session(capture)))
  assert.ok(captures.every(result => result.code === 0), JSON.stringify(captures))
  const claim = sql(`select id from public.expense_claims where org_id='${org}'`)
  assert.match(claim, /^[0-9a-f-]{36}$/)
  assert.equal(sql(`select count(*) from public.expense_lines where org_id='${org}'`), "1")
  const insert = () => {
    const id = randomUUID()
    return `insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by,capture_key)
      values('${id}','${org}','expense_claim','${claim}','${org}/expense_claim/${claim}/${id}','Synthetic receipt.jpg',15,'image/jpeg','${user}','${key}')`
  }
  const receipts = await Promise.all(Array.from({ length: 6 }, () => session(insert())))
  assert.equal(receipts.filter(result => result.code === 0).length, 1, JSON.stringify(receipts))
  assert.ok(receipts.filter(result => result.code !== 0).every(result => result.output.includes("record_attachments_capture_key_idx")), JSON.stringify(receipts))
  assert.equal(sql(`select count(*) from public.record_attachments where org_id='${org}'`), "1")
  console.log("PASS concurrent capture and receipt retries retain one claim, one line and one attachment")

  const levels = [["read committed", 13500], ["repeatable read", 15500]]
  const send = (sum, doc = "null", details) =>
    `select public.erp_ess_submit('${org}','expense',current_date,0,0,${sum},${doc}${details ? `,p_expense=>'${JSON.stringify(details)}'::jsonb` : ""})`
  const sent = sum => sql(`select count(*) from public.expense_claims c join public.expense_lines l
    on (l.org_id,l.claim_id)=(c.org_id,c.id) where c.org_id='${org}' and c.employee='${user}'
    and c.status='submitted' and l.spent_on=current_date and l.amount_satang=${sum}`)
  for (const [level, amount] of levels) {
    const linked = linkedDraft(amount+1)
    await competing(send(amount+1, linked.doc), send(amount+1), level)
    assert.equal(sent(amount+1), "1")
    assert.equal(asStaff(linked.capture), linked.id, "OCR capture retry returns the original claim")
    const draft = linkedDraft(amount+2)
    await competing(send(amount+2), send(amount+2, draft.doc), level)
    assert.equal(sent(amount+2), "1")
    const reviewed = review(amount+2)
    assert.match(reviewed, /^[0-9a-f]{64}$/)
    const refused = await session(send(amount+2, draft.doc, { reviewed, vendor: "Cab" }), level)
    assert.notEqual(refused.code, 0, "a linked draft cannot take manual receipt fields")
    assert.equal(sent(amount+2), "1")
    const another = linkedDraft(amount+2)
    await competing(send(amount+2, draft.doc, { reviewed }), send(amount+2, another.doc, { reviewed }), level)
    assert.equal(sent(amount+2), "2")
    assert.equal(asStaff(draft.capture), draft.id)
    const existing = linkedDraft(amount+3)
    await competing(`select public.transition_expense_claim('${org}','${existing.id}','submitted')`, send(amount+3), level)
    assert.equal(sent(amount+3), "1")
    console.log("PASS", level, "OCR/manual in both orders, two reviewed OCR drafts and a regular draft")

    const changed = linkedDraft(amount+4)
    await competing(`select public.save_expense_receipt('${org}','${changed.id}',null,null,'Taxi',current_date,${amount+3})`,
      send(amount+4, changed.doc), level)
    // Even a valid review of the edited total cannot authorize an OCR request for the original total.
    const stale = await session(send(amount+4, changed.doc, { reviewed: review(amount+3) }), level)
    assert.notEqual(stale.code, 0, "the linked receipt total must still match")
    assert.match(stale.output, /check_violation/)
    assert.equal(sent(amount+3), "1")
    assert.equal(sql(`select status from public.expense_claims where id='${changed.id}'`), "draft")
    console.log("PASS", level, "an edit to a matching total cannot bypass OCR review")

    const direct = linkedDraft(amount+5, "marketing")
    const submit = (claim, token) => `select public.transition_expense_claim('${org}','${claim.id}','submitted'${token ? `,p_reviewed=>'${token}'` : ""})`
    await competing(send(amount+5), submit(direct), level)
    assert.equal(sent(amount+5), "1")
    const prior = review(amount+5)
    const second = linkedDraft(amount+5)
    await competing(send(amount+5, second.doc, { reviewed: prior }), submit(direct, prior), level)
    assert.equal(sent(amount+5), "2")
    const edit = `select public.save_expense_receipt('${org}','${direct.id}',null,null,'inventory',current_date,${amount+3})`
    await competing(edit, submit(direct, review(amount+5)), level)
    assert.equal(sent(amount+3), "1")
    assert.equal(sql(`select category from public.expense_lines where claim_id='${direct.id}'`), "marketing")
    asStaff(submit(direct, review(amount+3)))
    assert.equal(sent(amount+3), "2")
    assert.equal(asStaff(direct.capture), direct.id)
    console.log("PASS", level, "direct sends review concurrent ESS, OCR and edit changes and keep the linked category")

    const returned = linkedDraft(amount+6)
    asStaff(submit(returned))
    sql(`begin;${actor.replace(user, manager)}select public.transition_expense_claim('${org}','${returned.id}','rejected','Check total');commit;`)
    const reopen = `select public.transition_expense_claim('${org}','${returned.id}','draft')`
    await competing(`select public.save_expense_receipt('${org}','${returned.id}',null,null,'Taxi',current_date,${amount+3})`,
      `${reopen};${submit(returned)}`, level)
    assert.equal(sent(amount+3), "2")
    assert.equal(sql(`select status,decision_note from public.expense_claims where id='${returned.id}'`), "rejected|Check total")
    asStaff(`${reopen};${submit(returned, review(amount+3))}`)
    assert.equal(sent(amount+3), "3")
    console.log("PASS", level, "a concurrent correction to a returned claim requires a new review")

    const submitted = () => sql(`select c.id from public.expense_claims c join public.expense_lines l
      on (l.org_id,l.claim_id)=(c.org_id,c.id) where c.org_id='${org}' and c.employee='${user}'
      and c.status='submitted' and l.spent_on=current_date and l.amount_satang=${amount} order by c.id`).split("\n")
    async function race(command) {
      const attempts = await Promise.all(Array.from({ length: 3 }, () => session(command, level)))
      assert.equal(attempts.filter(a => a.code === 0).length, 1, JSON.stringify(attempts))
      for (const a of attempts) if (a.code !== 0) assert.match(a.output, /Review the matching expense claims|could not serialize access/)
    }
    await race(send(amount))
    const [first, ...rest] = submitted()
    assert.match(first, /^[0-9a-f-]{36}$/)
    assert.deepEqual(rest, [])
    const bill = { reviewed: review(amount), vendor: "City Cab", document_no: "T-" + amount, category: "Taxi" }
    await race(send(amount, "null", bill))
    const claims = submitted()
    assert.equal(new Set(claims).size, 2)
    assert.equal(claims.length, 2)
    assert.ok(claims.includes(first))
    assert.equal(sql(`select count(*) from public.expense_receipts where org_id='${org}' and document_no='T-${amount}'`), "1")
    console.log("PASS", level, "one manual submission and one separately confirmed bill")
  }

  sql(`begin;insert into auth.users(id) values('${checker}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${checker}','admin');
    insert into public.org_sites(org_id,site_code,name) values('${org}','A','Site A'),('${org}','B','Site B');
    ${actor.replace(user, manager)}
    insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes) values('${org}','${user}','member','{A,B}');
    ${actor.replace(user, checker)}
    update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id='${org}' and user_id='${user}';commit;`)
  const selectSite = site => assert.equal(asStaff(`select public.select_operating_site('${org}','${site}');
    select private.effective_operating_site('${org}')`), site)
  for (const [level, amount] of levels) {
    const total = amount+7
    selectSite("A")
    // The first response is missing. Switch sites and reload in separate transactions before A commits.
    const refusal = level === "read committed" ? /Review the matching expense claims/ : /could not serialize access/
    await competing(send(total), send(total), level, refusal, () => {
      selectSite("B")
      assert.equal(review(total), "none")
    })
    assert.equal(sent(total), "1")
    assert.match(review(total), /^[0-9a-f]{64}$/)
    console.log("PASS", level, "fresh B review saw no uncommitted A expense but retry left one claim")
  }
} finally {
  await Promise.allSettled(sessions)
  sql(`begin;delete from public.staff_role_bindings where org_id='${org}';
    delete from public.organizations where id='${org}';
    delete from auth.users where id in ('${user}','${manager}','${checker}');commit;`)
}
