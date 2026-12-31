// Workspace demo seed: 6 drive_files (with versions + shares), 3 published DMS SOPs,
// 5 video_meetings + participants (today & upcoming), 3 chat_channels + 12 hospital ops messages,
// 4 chat_reminders, 4 knowledge_notes, and 2 synthetic OCR receipt drafts awaiting review.
// 100% synthetic, idempotent, zero PHI, zero emojis.
import { createHash } from "node:crypto"

export const after = ["org"]

const sha256 = (text) => createHash("sha256").update(text).digest("hex")

export const DRIVE_FILES = [
  ["policy-ic", "นโยบายการป้องกันการติดเชื้อในโรงพยาบาล_2569_สมมติ.pdf", "application/pdf", 245760],
  ["policy-pdpa", "แนวทางคุ้มครองข้อมูลส่วนบุคคลและเวชระเบียน_สมมติ.pdf", "application/pdf", 312400],
  ["tpl-pr", "แบบฟอร์มใบขอซื้อพัสดุและเวชภัณฑ์_สมมติ.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", 58200],
  ["tpl-shift", "ตารางเวรพยาบาลและแพทย์ประจำเดือน_สมมติ.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", 74100],
  ["guide-fefo", "คู่มือการเบิกจ่ายยาระบบ_FEFO_คลังยากลาง_สมมติ.pdf", "application/pdf", 198400],
  ["guide-close", "เช็กลิสต์ปิดงบการเงินประจำเดือนกลุ่มโรงพยาบาล_สมมติ.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", 92300],
]

export const DMS_SOPS = [
  ["SOP-IC-001", 1, "มาตรฐานการล้างมือและแยกขยะติดเชื้อหอผู้ป่วย (สมมติ)"],
  ["SOP-PH-002", 1, "มาตรฐานการควบคุมอุณหภูมิลูกโซ่ความเย็นตู้เย็นวัคซีน (สมมติ)"],
  ["SOP-ER-003", 1, "ขั้นตอนการรับแจ้งเหตุฉุกเฉินและประสานงานรถพยาบาล (สมมติ)"],
]

// [key, title, agenda, dayOffset, startHour, status]
export const MEETINGS = [
  ["mtg-ops-today", "ประชุมสรุปปฏิบัติการประจำวันกลุ่มโรงพยาบาล (สมมติ)", "ติดตามความพร้อมเตียง OPD/IPD สต็อกยาใกล้หมดอายุ และคิวซ่อมบำรุง", 0, 9, "scheduled"],
  ["mtg-fin-today", "ทบทวนปิดงบประจำเดือนและกระทบยอด HIS-GL (สมมติ)", "ตรวจยอดค้างรับประกันกลุ่ม ค่าแพทย์ 50 ทวิ และตารางภาษีซื้อเฉลี่ย", 0, 14, "scheduled"],
  ["mtg-supply-d1", "ประชุมคณะกรรมการจัดซื้อเวชภัณฑ์และยา (สมมติ)", "พิจารณาใบขอซื้อรออนุมัติและเปรียบเทียบใบเสนอราคาผู้ขาย", 1, 10, "scheduled"],
  ["mtg-qa-d2", "ทบทวนคุณภาพมาตรฐาน HA/JCI ประจำไตรมาส (สมมติ)", "ตรวจเอกสาร SOP ควบคุม และผลการสอบเทียบเครื่องมือแพทย์", 2, 13, "scheduled"],
  ["mtg-hr-d3", "วางแผนอัตรากำลังและตารางเวรเดือนถัดไป (สมมติ)", "สรุปคำขอลาพักร้อน ตรวจเกณฑ์ชั่วโมงทำงาน และเตรียมงวดเงินเดือน", 3, 10, "scheduled"],
]

export const CHAT_CHANNELS = [
  ["ops", "hospital-ops-demo", [
    "รายงานสถานะเช้า: ห้องตรวจ OPD ทั้ง 3 ห้องเปิดบริการครบตามตาราง (สมมติ)",
    "ทีมวิศวกรรมแจ้งเปลี่ยนแผ่นกรอง HEPA ห้องผ่าตัดเสร็จเรียบร้อยแล้ว (สมมติ)",
    "แผนกเภสัชกรรมโอนยาเปิดคลังให้ห้องยาสาขา 1–3 ครบ 3 รายการหลักแล้ว (สมมติ)",
    "สรุปจำนวนนัดหมายตรวจสุขภาพองค์กรวันนี้ 4 รอบ พร้อมรับบริการ (สมมติ)",
  ]],
  ["supply", "supply-chain-demo", [
    "แจ้งเตือนสต็อกต่ำกว่าเกณฑ์: ถุงมือไนไตรล์ ไซส์ M เหลือ 22 กล่อง (สมมติ)",
    "แจ้งเตือนล็อตยาใกล้หมดอายุภายใน 45 วัน: อินซูลินปากกา และวัคซีนไข้หวัดใหญ่ (สมมติ)",
    "ใบสั่งซื้อ PO-DEMO-2026-003 ส่งให้ผู้ขายคูลเชนแล้ว คาดรับสินค้าใน 3 วัน (สมมติ)",
    "ใบขอซื้อจากฝ่าย QA และห้องแล็บอยู่ระหว่างรออนุมัติจากผู้มีอำนาจ (สมมติ)",
  ]],
  ["quality", "quality-safety-demo", [
    "ประกาศใช้เอกสารควบคุม SOP-IC-001 ฉบับที่ 1 หลังผ่านการอนุมัติสองชั้นแล้ว (สมมติ)",
    "อัปเดตคู่มือ PDPA และแนวทางเข้าถึงเวชระเบียนเฉพาะทีมผู้รักษาในคลังเอกสาร (สมมติ)",
    "เตือนสอบเทียบเครื่องวัดความดันและเครื่องช่วยหายใจตามรอบ CMMS ประจำเดือน (สมมติ)",
    "ทบทวนรายการแจ้งซ่อมและใบรับเรื่อง Helpdesk ค้างดำเนินการ 3 รายการ (สมมติ)",
  ]],
]

export const KNOWLEDGE_NOTES = [
  ["hospital-close-checklist", "เช็กลิสต์ปิดงบโรงพยาบาลประจำเดือน (สมมติ)", "1. กระทบยอดรายได้ HIS กับบัญชีแยกประเภท\n2. ตรวจสอบรายการภาษีหัก ณ ที่จ่ายค่าแพทย์ (50 ทวิ)\n3. ปรับปรุงสัดส่วน VAT ผสมตามกฎ 90%\n4. ส่งให้ผู้ตรวจสอบอิสระอนุมัติปิดงวด"],
  ["pharmacy-fefo-playbook", "แนวทางจัดการสต็อกยาแบบ FEFO (สมมติ)", "เบิกจ่ายยาตามวันหมดอายุก่อนเสมอ ตรวจรายการใกล้หมดอายุล่วงหน้า 60 วัน และโอนสต็อกระหว่างคลังกลาง PHARM ไปยังห้องยาสาขาผ่าน transfer_stock"],
  ["procurement-sod-guide", "คู่มือการแบ่งแยกหน้าที่จัดซื้อจัดจ้าง (สมมติ)", "ผู้ขอซื้อสร้างใบขอซื้อ (PR) ผู้อนุมัติอิสระตรวจสอบงบประมาณแผนก ฝ่ายจัดซื้อเปรียบเทียบราคาออก PO และฝ่ายคลังรับสินค้าเพื่อทำ 3-way match"],
  ["biomed-pm-schedule", "ตารางบำรุงรักษาเครื่องมือแพทย์เชิงป้องกัน (สมมติ)", "เครื่องช่วยหายใจ ICU ตรวจเช็กทุก 90 วัน เครื่องวัดความดันสอบเทียบปีละ 2 ครั้ง และบันทึกใบสั่งงาน CMMS ทุกครั้ง"],
]

export const OCR_DRAFTS = [
  ["ocr-1", { vendor_name: "บริษัท สยามเวชภัณฑ์สาธิต จำกัด (สมมติ)", invoice_number: "RCP-DEMO-2026-801", date: "2026-12-12", total_baht: 4850, category: "medical_supplies", note: "ใบเสร็จวัสดุสิ้นเปลืองรอตรวจสอบ (ข้อมูลสมมติ)" }],
  ["ocr-2", { vendor_name: "บริษัท คลีนรูมอุปกรณ์แพทย์ตัวอย่าง จำกัด (สมมติ)", invoice_number: "RCP-DEMO-2026-802", date: "2026-12-13", total_baht: 3200, category: "office_operations", note: "ใบเสร็จชุดอุปกรณ์ทำความสะอาดรอตรวจสอบ (ข้อมูลสมมติ)" }],
]

export async function seed(ctx) {
  const admin = ctx.people.kbadmin ?? ctx.people.owner
  const owner = ctx.people.owner ?? admin
  const qa = ctx.people.qa ?? admin
  if (!admin || !owner) throw new Error("workspace: no kbadmin or owner in ctx.people")

  // 1. Drive folder + 6 drive_files + versions + member view shares
  const folderId = ctx.id("drive-folder", "hospital-policies")
  await ctx.sql(`insert into public.drive_folders(id, org_id, name, created_by)
    values ($1, $2, 'เอกสารนโยบายและแบบฟอร์มโรงพยาบาล (สมมติ)', $3)
    on conflict (org_id, id) do nothing`, [folderId, ctx.orgId, admin])

  for (const [key, name, mime, sizeBytes] of DRIVE_FILES) {
    const fileId = ctx.id("drive-file", key)
    const verId = ctx.id("drive-ver", key)
    const shareId = ctx.id("drive-share", key)
    const digest = sha256(`demo-drive:${ctx.orgId}:${key}:${name}`)
    await ctx.sql(`insert into public.drive_files(id, org_id, folder_id, name, created_by)
      values ($1, $2, $3, $4, $5)
      on conflict (org_id, id) do nothing`, [fileId, ctx.orgId, folderId, name, admin])
    await ctx.sql(`begin;
      ${ctx.claims(admin)}
      insert into public.drive_file_versions(id, org_id, file_id, version, size_bytes, content_type, sha256, created_by)
      select $1, $2, $3, 1, $4, $5, $6, $7
      where not exists (select 1 from public.drive_file_versions where org_id = $2 and file_id = $3 and version = 1);
      ${ctx.claims(null)}
      commit;`, [verId, ctx.orgId, fileId, sizeBytes, mime, digest, admin])
    await ctx.sql(`insert into public.drive_shares(id, org_id, file_id, role, permission, created_by)
      values ($1, $2, $3, 'member'::public.role_enum, 'view', $4)
      on conflict (org_id, id) do nothing`, [shareId, ctx.orgId, fileId, admin])
  }

  // 2. 3 Published DMS SOPs (author != checker SoD; uses dms_draft/approve/activate_sop if present, else dms_document_versions)
  if (owner !== admin) {
    for (const [code, version, title] of DMS_SOPS) {
      const digest = sha256(`demo-dms:${ctx.orgId}:${code}:v${version}:${title}`)
      await ctx.sql(`begin;
        ${ctx.claims(admin)}
        insert into public.dms_document_versions(org_id, document_code, version, content_sha256, author_id)
        values ($1, $2, $3, $4, $5)
        on conflict (org_id, document_code, version) do nothing;
        ${ctx.claims(owner)}
        update public.dms_document_versions set approved_by = $6
         where org_id = $1 and document_code = $2 and version = $3 and approved_by is null and author_id <> $6;
        ${ctx.claims(null)}
        commit;`, [ctx.orgId, code, version, digest, admin, owner])
    }
  }

  // 3. 5 Video meetings + participants
  const meetingMembers = [...new Set([owner, admin, qa, ctx.people.nursedirector, ctx.people.purmanager].filter(Boolean))]
  for (const [key, title, agenda, dayOffset, startHour, status] of MEETINGS) {
    const mtgId = ctx.id("meeting", key)
    await ctx.sql(`insert into public.video_meetings(id, org_id, title, agenda, scheduled_start, scheduled_end, scheduled_date, status, organizer_id)
      values ($1, $2, $3, $4,
              ((date_trunc('day', now() at time zone 'Asia/Bangkok') + ($5::int || ' days')::interval + ($6::int || ' hours')::interval) at time zone 'Asia/Bangkok'),
              ((date_trunc('day', now() at time zone 'Asia/Bangkok') + ($5::int || ' days')::interval + (($6::int + 1) || ' hours')::interval) at time zone 'Asia/Bangkok'),
              ((now() at time zone 'Asia/Bangkok')::date + $5::int),
              $7, $8)
      on conflict (org_id, id) do nothing`, [mtgId, ctx.orgId, title, agenda, dayOffset, startHour, status, owner])

    for (const uid of meetingMembers) {
      const role = uid === owner ? "host" : "attendee"
      await ctx.sql(`insert into public.video_meeting_participants(org_id, meeting_id, user_id, role, invited, admission_status)
        values ($1, $2, $3, $4, true, 'admitted')
        on conflict (meeting_id, user_id) do nothing`, [ctx.orgId, mtgId, uid, role])
    }
  }

  // 4. 3 Chat channels + members + 12 messages + 4 chat_reminders
  const chatUsers = [...new Set([owner, admin, qa, ctx.people.purmanager, ctx.people.nursedirector].filter(Boolean))]
  const firstMsgByChannel = {}
  for (const [key, name, messages] of CHAT_CHANNELS) {
    const chId = ctx.id("chat-channel", key)
    await ctx.sql(`begin;
      ${ctx.claims(admin)}
      insert into public.chat_channels(id, org_id, kind, name, created_by)
      values ($1, $2, 'public', $3, $4)
      on conflict (org_id, lower(name)) where kind = 'public' do nothing;
      ${ctx.claims(null)}
      commit;`, [chId, ctx.orgId, name, admin])

    const actualChId = await ctx.json(`select to_json(id) from public.chat_channels where org_id = $1 and lower(name) = lower($2) and kind = 'public' limit 1`, [ctx.orgId, name])
    if (!actualChId) continue

    for (const uid of chatUsers) {
      await ctx.sql(`begin;
        ${ctx.claims(admin)}
        insert into public.chat_channel_members(org_id, channel_id, user_id)
        values ($1, $2, $3)
        on conflict (channel_id, user_id) do nothing;
        ${ctx.claims(null)}
        commit;`, [ctx.orgId, actualChId, uid])
    }

    for (const [idx, body] of messages.entries()) {
      const msgId = ctx.id("chat-msg", key, idx)
      if (idx === 0) firstMsgByChannel[key] = { chId: actualChId, msgId }
      const author = chatUsers[idx % chatUsers.length]
      await ctx.sql(`begin;
        ${ctx.claims(author)}
        insert into public.chat_messages(id, org_id, channel_id, author_id, body)
        values ($1, $2, $3, $4, $5)
        on conflict (id) do nothing;
        ${ctx.claims(null)}
        commit;`, [msgId, ctx.orgId, actualChId, author, body])
    }
  }

  const reminderSpecs = [
    ["rem-owner-1", "ops", owner, 2],
    ["rem-owner-2", "supply", owner, 6],
    ["rem-qa-1", "quality", qa, 3],
    ["rem-qa-2", "ops", qa, 24],
  ]
  for (const [key, chKey, uid, hoursAhead] of reminderSpecs) {
    const ref = firstMsgByChannel[chKey]
    if (!ref) continue
    await ctx.sql(`begin;
      ${ctx.claims(uid)}
      insert into public.chat_reminders(id, org_id, channel_id, message_id, user_id, remind_at)
      values ($1, $2, $3, $4, $5, now() + ($6::int || ' hours')::interval)
      on conflict (id) do nothing;
      ${ctx.claims(null)}
      commit;`, [ctx.id("chat-reminder", key), ctx.orgId, ref.chId, ref.msgId, uid, hoursAhead])
  }

  // 5. 4 Knowledge notes
  for (const [slug, title, body] of KNOWLEDGE_NOTES) {
    await ctx.sql(`insert into public.knowledge_notes(id, org_id, slug, title, body, kind, visibility, author_id, updated_by)
      values ($1, $2, $3, $4, $5, 'note', 'workspace', $6, $6)
      on conflict (org_id, slug) do nothing`, [ctx.id("knowledge-note", slug), ctx.orgId, slug, title, body, admin])
  }

  // 6. 2 Synthetic OCR receipt drafts awaiting review
  for (const [key, result] of OCR_DRAFTS) {
    await ctx.sql(`insert into public.agent_ocr_results(id, org_id, user_id, result)
      values ($1, $2, $3, $4::jsonb)
      on conflict (id) do nothing`, [ctx.id("ocr-draft", key), ctx.orgId, owner, result])
  }

  return ctx.json(`select json_build_object(
    'drive_files', (select count(*) from public.drive_files where org_id = $1 and trashed_at is null),
    'dms_sops', (select count(distinct document_code) from public.dms_document_versions where org_id = $1 and approved_by is not null),
    'video_meetings', (select count(*) from public.video_meetings where org_id = $1),
    'chat_channels', (select count(*) from public.chat_channels where org_id = $1),
    'chat_messages', (select count(*) from public.chat_messages where org_id = $1),
    'chat_reminders', (select count(*) from public.chat_reminders where org_id = $1),
    'knowledge_notes', (select count(*) from public.knowledge_notes where org_id = $1),
    'ocr_drafts', (select count(*) from public.agent_ocr_results where org_id = $1))`, [ctx.orgId])
}
