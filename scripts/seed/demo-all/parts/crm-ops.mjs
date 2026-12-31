// CRM & Clinic Operations demo seed: synthetic corporate contacts, 6 telesale_calls,
// 4 clinic_rooms, 5 clinic_services, 10 clinic_appointments (today & this week),
// active hospital_desk_shifts for demo desk staff, and 4 synthetic CRM inbox threads.
// 100% synthetic, idempotent, zero PHI, zero real Thai phones/IDs.
export const after = ["org", "sales"]

export const CONTACTS = [
  ["คุณวิชัย ประสานงาน (สมมติ)", "wichai.coord@factory.example", "02-000-0101", "ผู้จัดการฝ่ายบุคคล"],
  ["คุณนฤมล สินไหม (สมมติ)", "narumon.claims@insure.example", "02-000-0102", "หัวหน้าฝ่ายสินไหมกลุ่ม"],
  ["คุณธนพล ธุรการ (สมมติ)", "thanapon.admin@school.example", "02-000-0103", "ผู้อำนวยการฝ่ายบริหาร"],
  ["คุณสุดารัตน์ ความปลอดภัย (สมมติ)", "sudarat.safety@logistics.example", "02-000-0104", "จป.วิชาชีพ"],
  ["คุณกิตติพงษ์ สวัสดิการ (สมมติ)", "kittipong.hr@estate.example", "02-000-0105", "ผู้จัดการสวัสดิการนิคม"],
  ["คุณพิมพ์ชนก ดูแลผู้สูงวัย (สมมติ)", "pimchanok.care@resort.example", "02-000-0106", "ผู้จัดการศูนย์ดูแล"],
]

// [key, contactIdx, outcome, hoursAgo, note]
export const TELESALE_CALLS = [
  ["call-1", 0, "interested", 26, "สนใจแพ็กเกจตรวจสุขภาพประจำปี 180 คน ขอใบเสนอราคาเพิ่มเติม (สมมติ)"],
  ["call-2", 1, "callback", 20, "นัดโทรยืนยันเงื่อนไขคู่สัญญาประกันสุขภาพกลุ่มวันพรุ่งนี้ (สมมติ)"],
  ["call-3", 2, "sale", 14, "ยืนยันจองวัคซีนไข้หวัดใหญ่บุคลากร 120 โดส (สมมติ)"],
  ["call-4", 3, "answered", 8, "แจ้งรายละเอียดบริการห้องพยาบาลประจำคลังสินค้าแล้ว (สมมติ)"],
  ["call-5", 4, "interested", 4, "สอบถามตารางรถตรวจสุขภาพเคลื่อนที่ในนิคมเดือนหน้า (สมมติ)"],
  ["call-6", 5, "sale", 2, "ยืนยันสัญญาดูแลผู้สูงวัยระยะยาวนำร่อง (สมมติ)"],
]

export const CLINIC_ROOMS = [
  ["room-opd-1", "ห้องตรวจอายุรกรรม 1 (สมมติ)", "00001"],
  ["room-opd-2", "ห้องตรวจสุขภาพองค์กร 2 (สมมติ)", "00001"],
  ["room-opd-3", "ห้องตรวจเฉพาะทาง 3 (สมมติ)", "00002"],
  ["room-triage", "จุดคัดกรองและรับนัดหมายกลาง (สมมติ)", "00000"],
]

export const CLINIC_SERVICES = [
  ["svc-checkup", "ตรวจสุขภาพประจำปีองค์กร (สมมติ)", 30],
  ["svc-vaccine", "ฉีดวัคซีนไข้หวัดใหญ่ 4 สายพันธุ์ (สมมติ)", 15],
  ["svc-dm", "คลินิกติดตามโรคเรื้อรัง (สมมติ)", 30],
  ["svc-pt", "กายภาพบำบัดฟื้นฟู (สมมติ)", 45],
  ["svc-eye", "ตรวจคัดกรองสุขภาพตา (สมมติ)", 20],
]

// 10 appointments: 4 today (dayOffset 0) + 6 later this week (dayOffset 1..4)
export const APPOINTMENTS = [
  ["appt-01", 0, 0, 0, 0, 9],
  ["appt-02", 1, 1, 1, 0, 10],
  ["appt-03", 2, 2, 2, 0, 11],
  ["appt-04", 3, 3, 3, 0, 14],
  ["appt-05", 4, 0, 4, 1, 9],
  ["appt-06", 5, 1, 0, 1, 11],
  ["appt-07", 0, 2, 1, 2, 10],
  ["appt-08", 1, 3, 2, 2, 15],
  ["appt-09", 2, 0, 3, 3, 9],
  ["appt-10", 3, 1, 4, 4, 13],
]

export const INBOX_THREADS = [
  ["thread-1", 0, "สอบถามแพ็กเกจตรวจสุขภาพประจำปี (สมมติ)", "open", "สวัสดีครับ ขอสอบถามราคาแพ็กเกจตรวจสุขภาพประจำปีสำหรับพนักงาน 150 ท่าน (ข้อมูลสมมติ)"],
  ["thread-2", 1, "ติดตามเอกสารคู่สัญญาประกันกลุ่ม (สมมติ)", "open", "ขอรับสำเนาตารางอัตราค่าบริการคู่สัญญาปี 2570 ครับ (ข้อมูลสมมติ)"],
  ["thread-3", 2, "ยืนยันคิวฉีดวัคซีนโรงเรียนนานาชาติ (สมมติ)", "pending", "ทางโรงเรียนขอปรับเวลานัดหมายทีมพยาบาลเป็นช่วงเช้า 09:00 น. (ข้อมูลสมมติ)"],
  ["thread-4", 5, "สอบถามบริการดูแลผู้สูงวัยระยะยาว (สมมติ)", "open", "สนใจสอบถามรายละเอียดห้องพักและทีมกายภาพบำบัดครับ (ข้อมูลสมมติ)"],
]

export async function seed(ctx) {
  const actor = ctx.people.kbadmin ?? ctx.people.owner
  const owner = ctx.people.owner ?? actor
  if (!actor) throw new Error("crm-ops: no kbadmin or owner in ctx.people")

  const clients = await ctx.json(`select coalesce(json_agg(id order by created_at, id), '[]') from public.clients where org_id = $1`, [ctx.orgId])
  if (!clients || clients.length === 0) throw new Error("crm-ops: no clients found (run sales part first)")

  // 1. Corporate contacts
  for (const [idx, [name, email, phone, role]] of CONTACTS.entries()) {
    const id = ctx.id("contact", idx)
    const clientId = clients[idx % clients.length]
    await ctx.sql(`insert into public.contacts(id, org_id, client_id, name, email, phone, role)
      values ($1, $2, $3, $4, $5, $6, $7)
      on conflict (id) do nothing`, [id, ctx.orgId, clientId, name, email, phone, role])
  }

  // 2. Telesale calls
  const salesAgent = ctx.people.telesale ?? ctx.people.sales ?? actor
  for (const [key, contactIdx, outcome, hoursAgo, notes] of TELESALE_CALLS) {
    const id = ctx.id("telesale-call", key)
    const contactId = ctx.id("contact", contactIdx)
    const clientId = clients[contactIdx % clients.length]
    const phone = CONTACTS[contactIdx][2]
    const followUp = outcome === "callback" ? `now() + interval '1 day'` : "null"
    await ctx.sql(`begin;
      ${ctx.claims(salesAgent)}
      insert into public.telesale_calls(id, org_id, contact_id, client_id, agent_id, number, direction, started_at, ended_at, outcome, consent, notes, follow_up_at)
      select $1, $2, $3, $4, $5, $6, 'outgoing', now() - ($7::int || ' hours')::interval,
             now() - ($7::int || ' hours')::interval + interval '8 minutes', $8, 'given', $9, ${followUp}
      where not exists (select 1 from public.telesale_calls where org_id = $2 and id = $1);
      ${ctx.claims(null)}
      commit;`, [id, ctx.orgId, contactId, clientId, salesAgent, phone, hoursAgo, outcome, notes])
  }

  // 3. Clinic rooms & services
  const sites = new Set(await ctx.json(`select coalesce(json_agg(site_code), '[]') from public.org_sites where org_id = $1`, [ctx.orgId]))
  const fallbackSite = sites.has("00000") ? "00000" : ([...sites][0] ?? null)
  for (const [key, name, siteCode] of CLINIC_ROOMS) {
    const id = ctx.id("clinic-room", key)
    const site = sites.has(siteCode) ? siteCode : fallbackSite
    await ctx.sql(`insert into public.clinic_rooms(org_id, id, name, active, site_code)
      values ($1, $2, $3, true, $4)
      on conflict (org_id, id) do nothing`, [ctx.orgId, id, name, site])
  }
  for (const [key, name, minutes] of CLINIC_SERVICES) {
    await ctx.sql(`insert into public.clinic_services(org_id, id, name, slot_minutes, active)
      values ($1, $2, $3, $4, true)
      on conflict (org_id, id) do nothing`, [ctx.orgId, ctx.id("clinic-service", key), name, minutes])
  }

  // 4. 10 Clinic appointments (today & this week)
  const practitioner = ctx.people.nursedirector ?? ctx.people.nurseb1 ?? owner
  for (const [key, clientIdx, roomIdx, svcIdx, dayOffset, hour] of APPOINTMENTS) {
    const id = ctx.id("clinic-appt", key)
    const clientId = clients[clientIdx % clients.length]
    const roomId = ctx.id("clinic-room", CLINIC_ROOMS[roomIdx][0])
    const serviceId = ctx.id("clinic-service", CLINIC_SERVICES[svcIdx][0])
    const slotMin = CLINIC_SERVICES[svcIdx][2]
    await ctx.sql(`insert into public.clinic_appointments(org_id, id, client_id, practitioner_id, room_id, service_id, starts_at, ends_at, status, created_by)
      values ($1, $2, $3, $4, $5, $6,
              ((date_trunc('day', now() at time zone 'Asia/Bangkok') + ($7::int || ' days')::interval + ($8::int || ' hours')::interval) at time zone 'Asia/Bangkok'),
              ((date_trunc('day', now() at time zone 'Asia/Bangkok') + ($7::int || ' days')::interval + ($8::int || ' hours')::interval + ($9::int || ' minutes')::interval) at time zone 'Asia/Bangkok'),
              'booked', $10)
      on conflict (org_id, id) do nothing`,
    [ctx.orgId, id, clientId, practitioner, roomId, serviceId, dayOffset, hour, slotMin, actor])
  }

  // 5. Active hospital_desk_shifts for demo desk staff (covers today)
  const deskUsers = [...new Set([owner, actor, ctx.people.posdesk, ctx.people.frontdesk, ctx.people.desk].filter(Boolean))]
  const shiftSite = sites.has("00001") ? "00001" : fallbackSite
  if (shiftSite) {
    for (const userId of deskUsers) {
      await ctx.sql(`insert into private.hospital_desk_shifts(org_id, user_id, site_code, starts_at, ends_at)
        values ($1, $2, $3,
                (date_trunc('day', now() at time zone 'Asia/Bangkok') at time zone 'Asia/Bangkok'),
                ((date_trunc('day', now() at time zone 'Asia/Bangkok') + interval '1 day') at time zone 'Asia/Bangkok'))
        on conflict (org_id, user_id, starts_at) do nothing`, [ctx.orgId, userId, shiftSite])
    }
  }

  // 6. 4 Synthetic CRM inbox threads (LINE demo connection + identities + inbound messages)
  const connId = ctx.id("inbox-conn", "line-demo")
  await ctx.sql(`insert into public.inbox_connections(id, org_id, channel, enabled, status)
    values ($1, $2, 'line', false, 'configured')
    on conflict (org_id, channel) do nothing`, [connId, ctx.orgId])

  for (const [key, contactIdx, title, status, msgBody] of INBOX_THREADS) {
    const threadId = ctx.id("inbox-thread", key)
    const identityId = ctx.id("inbox-ident", key)
    const msgId = ctx.id("inbox-msg", key)
    const contactId = ctx.id("contact", contactIdx)
    const contactName = CONTACTS[contactIdx][0]
    const contactEmail = CONTACTS[contactIdx][1]

    await ctx.sql(`insert into public.inbox_threads(id, org_id, title, status, assigned_to, tags, contact_id, last_inbound_at)
      values ($1, $2, $3, $4, $5, array['hospital-demo','corporate'], $6, now() - interval '2 hours')
      on conflict (org_id, id) do nothing`, [threadId, ctx.orgId, title, status, salesAgent, contactId])

    await ctx.sql(`insert into public.inbox_identities(id, org_id, connection_id, thread_id, user_id, conversation_id, display_name, email)
      select $1, $2, c.id, $3, $4, $5, $6, $7
        from public.inbox_connections c where c.org_id = $2 and c.channel = 'line'
      on conflict (org_id, id) do nothing`,
    [identityId, ctx.orgId, threadId, `demo-user-${key}`, `demo-conv-${key}`, contactName, contactEmail])

    await ctx.sql(`insert into public.inbox_messages(id, org_id, identity_id, connection_id, platform_id, direction, kind, body, delivery, happened_at)
      select $1, $2, i.id, i.connection_id, $3, 'in', 'text', $4, 'received', now() - interval '2 hours'
        from public.inbox_identities i where i.org_id = $2 and i.id = $5
      on conflict (connection_id, platform_id) do nothing`,
    [msgId, ctx.orgId, `demo-msg-${key}`, msgBody, identityId])
  }

  return ctx.json(`select json_build_object(
    'contacts', (select count(*) from public.contacts where org_id = $1),
    'telesale_calls', (select count(*) from public.telesale_calls where org_id = $1),
    'clinic_rooms', (select count(*) from public.clinic_rooms where org_id = $1),
    'clinic_services', (select count(*) from public.clinic_services where org_id = $1),
    'clinic_appointments', (select count(*) from public.clinic_appointments where org_id = $1),
    'desk_shifts', (select count(*) from private.hospital_desk_shifts where org_id = $1),
    'inbox_threads', (select count(*) from public.inbox_threads where org_id = $1))`, [ctx.orgId])
}
