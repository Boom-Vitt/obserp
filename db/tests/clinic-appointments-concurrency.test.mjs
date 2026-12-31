import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync, realpathSync } from "node:fs"
import { randomUUID } from "node:crypto"

// Fake clinic only. Many sessions ask for one slot at the same moment; exactly one may get it.
const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = command => execFileSync(psql, args, { input: command, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const org = randomUUID(), owner = randomUUID(), client = randomUUID(), service = randomUUID(), room = randomUUID()
const doctors = Array.from({ length: 6 }, () => randomUUID())
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"${owner}"}',true); set local role authenticated;`
const slot = clock => `((date_trunc('week', now() at time zone 'Asia/Bangkok')::date + 14) + time '${clock}') at time zone 'Asia/Bangkok'`
const book = (doctor, roomId, clock) => `select public.clinic_appointment_command('${org}','book',jsonb_build_object('client_id','${client}','practitioner_id','${doctor}','room_id','${roomId}','service_id','${service}','starts_at',${slot(clock)}))`
// Each session keeps its transaction open after booking, so the others must wait for it and then see its row.
const session = command => new Promise((resolve, reject) => {
  const child = spawn(psql, args)
  let output = ""
  child.stdout.on("data", data => { output += data })
  child.stderr.on("data", data => { output += data })
  child.on("error", reject)
  child.on("close", code => resolve({ code, output }))
  child.stdin.end(`begin; set local statement_timeout='20s'; ${actor} ${command}; select pg_sleep(0.3); commit;`)
})
const race = async (commands, label) => {
  const results = await Promise.all(commands.map(session))
  const refused = results.filter(result => result.code !== 0)
  assert.equal(results.length - refused.length, 1, `${label}: ${JSON.stringify(results)}`)
  for (const result of refused) assert.match(result.output, /Time slot already booked/, label)
  console.log(`${label}: 1 booked, ${refused.length} refused`)
}
try {
  sql(`begin;
    insert into auth.users(id) values('${owner}')${doctors.map(id => `,('${id}')`).join("")};
    insert into public.organizations(id,name,slug) values('${org}','Synthetic clinic race','clinic-race-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner')${doctors.map(id => `,('${org}','${id}','member')`).join("")};
    insert into public.clients(id,org_id,name) values('${client}','${org}','Synthetic race client');
    insert into public.clinic_services(org_id,id,name,slot_minutes) values('${org}','${service}','Synthetic race service',30);
    insert into public.clinic_rooms(org_id,id,name) values('${org}','${room}','Synthetic race room');
    ${actor} ${doctors.map(id => `select public.set_member_roles('${org}','${id}',array['practitioner']);`).join(" ")} commit;`)
  await race(Array.from({ length: 6 }, () => book(doctors[0], "", "09:00")), "Six bookings of one practitioner at one time")
  await race(doctors.map(id => book(id, room, "13:00")), "Six practitioners booking one room at one time")
  await race(["10:00", "10:05", "10:10", "10:15", "10:20", "10:25"].map(clock => book(doctors[1], "", clock)), "Six mutually overlapping times for one practitioner")
  assert.equal(sql(`select count(*) from public.clinic_appointments where org_id='${org}' and status='booked'`), "3")
  const contact = randomUUID()
  sql(`insert into public.contacts(org_id,id,client_id,name,email) values('${org}','${contact}','${client}','Synthetic reminder contact',concat('synthetic',chr(64),'example.invalid'));
    insert into public.clinic_appointments(org_id,client_id,practitioner_id,service_id,starts_at,ends_at,reminder_contact_id)
    values('${org}','${client}','${doctors[5]}','${service}',now()+interval '30 minutes',now()+interval '1 hour','${contact}');`)
  const claims = await Promise.all(Array.from({ length: 6 }, () => session(`select public.clinic_reminder_command('${org}','claim_reminders','{}')`)))
  assert.ok(claims.every(result => result.code === 0), "all reminder claim sessions complete")
  const batches = claims.map(result => result.output.split("\n").find(line => line.startsWith("["))).map(line => JSON.parse(line))
  assert.equal(batches.reduce((sum, batch) => sum + batch.length, 0), 1, "one concurrent worker claims the due reminder")
  console.log("Six reminder workers: 1 claim, 5 empty batches")
  const holiday = `((${slot("16:00")}) at time zone 'Asia/Bangkok')::date`
  const close = `select public.clinic_appointment_command('${org}','add_day_off',jsonb_build_object('practitioner_id','${doctors[4]}','day',${holiday}))`
  const closureRace = await Promise.all([session(close), session(book(doctors[4], "", "16:00"))])
  assert.equal(closureRace.filter(result => result.code === 0).length, 1, "closure and booking cannot both succeed")
  for (const result of closureRace.filter(result => result.code !== 0)) assert.match(result.output, /closed that day|Move or cancel bookings/)
  assert.equal(sql(`select count(*) from public.clinic_days_off d join public.clinic_appointments a
    on a.org_id=d.org_id and a.practitioner_id=d.practitioner_id and (a.starts_at at time zone 'Asia/Bangkok')::date=d.day
    where d.org_id='${org}' and a.status='booked'`), "0", "no booking on a concurrently closed day")
  console.log("Concurrent day off and booking: exactly one succeeds")
} finally {
  sql(`delete from public.organizations where id='${org}'; delete from auth.users where id in ('${[owner, ...doctors].join("','")}');`)
}
