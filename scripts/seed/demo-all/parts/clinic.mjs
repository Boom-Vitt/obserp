// Clinic charts: twenty restricted charts (synthetic patients, hospital numbers HN-000101 to HN-000120), each with a
// care team of two ward nurses at its branch, and one to three SOAP visit notes since July written by a care-team
// nurse. Charts are registered by the workspace admin and notes go through create_clinic_visit_note, so names,
// summaries and note text land in the protected value store like any other chart.
//
// The chart list shows only charts the caller treats (practitioner role and care team, #662). The demo owner is
// given the practitioner role and a seat on every care team as the group's medical director, so the owner view of
// /clinic-charts is not empty. Remove with: delete from public.health_care_team / user_roles where user_id = <owner>.
export const after = ["org"]

const PRACTITIONERS = ["nursedirector", "nurseb1", "opdnurseb1", "icunurseb1", "erheadb1", "ornurseb1", "nurseb2"]
const TEAM = { "00001": ["nurseb1", "opdnurseb1"], "00002": ["nurseb2", "nursedirector"], "00003": ["icunurseb1", "erheadb1"], "00000": ["nursedirector", "ornurseb1"] }
const FIRST = ["สมชาย", "สมศรี", "ประเสริฐ", "วันเพ็ญ", "บุญมี", "จันทร์แรม", "ทองดี", "มณีรัตน์", "สุขสันต์", "ดวงดาว"]
const LAST = ["ทดลองดี", "สาธิตสุข", "สมมติกุล", "ตัวอย่างงาม", "จำลองศรี"]
// Problem, objective finding, assessment and plan for each visit.
const CASES = [
  ["เบาหวานชนิดที่ 2 ติดตามระดับน้ำตาล", "FBS 142 mg/dL, HbA1c 7.4%", "เบาหวานควบคุมได้ปานกลาง", "ปรับยา metformin นัดเจาะเลือด 3 เดือน"],
  ["ความดันโลหิตสูง มาตามนัด", "BP 148/92 mmHg ชีพจร 78", "ความดันยังสูงกว่าเป้าหมาย", "แนะนำลดเค็ม วัดความดันที่บ้าน นัด 1 เดือน"],
  ["ไอ มีเสมหะ 5 วัน", "T 37.8 C ปอดมีเสียง crepitation เล็กน้อย", "หลอดลมอักเสบเฉียบพลัน", "ให้ยาละลายเสมหะ ดื่มน้ำมาก นัดถ้าไม่ดีขึ้น"],
  ["ปวดเข่าขวาเวลาเดินขึ้นบันได", "เข่าบวมเล็กน้อย ไม่แดงร้อน", "ข้อเข่าเสื่อมระยะต้น", "กายภาพบำบัด ยาแก้ปวดตามอาการ"],
  ["ตรวจสุขภาพประจำปี", "BMI 24.1 ผลเลือดปกติ", "สุขภาพแข็งแรง", "ตรวจซ้ำปีหน้า แนะนำออกกำลังกาย"],
  ["แผลผ่าตัดไส้ติ่ง ตัดไหม", "แผลแห้งดี ไม่มีหนอง", "แผลหายตามปกติ", "ตัดไหม นัดติดตามตามอาการ"],
]

export async function seed(ctx) {
  const { people } = ctx
  const admin = people.kbadmin, owner = people.owner
  const nurses = PRACTITIONERS.filter((k) => people[k])
  if (!admin || !owner || nurses.length < PRACTITIONERS.length) throw new Error("clinic: hospital pack staff or the workspace owner is missing")
  const today = new Date(Date.now() + 7 * 3600e3).toISOString().slice(0, 10)
  const year = Number(today.slice(0, 4))
  const branchCodes = Object.keys(TEAM)

  const charts = Array.from({ length: 20 }, (_, i) => {
    const hn = `HN-${String(101 + i).padStart(6, "0")}`
    const c = CASES[i % CASES.length]
    const name = `${i % 2 ? "นาง" : "นาย"}${FIRST[i % FIRST.length]} ${LAST[i % LAST.length]}`
    return { hn, name, summary: `ผู้ป่วยสมมติ (ข้อมูลสาธิต) ${c[0]}`, branch: branchCodes[i % branchCodes.length], c, visits: 1 + (i % 3) }
  })

  // Roles and charts as the admin; the owner joins as practitioner.
  await ctx.sql(`begin;
    insert into public.user_roles(org_id, user_id, role_key) select $1, u::uuid, 'practitioner' from jsonb_array_elements_text($2::jsonb) u on conflict do nothing;
    ${ctx.claims(admin)}
    ${charts.map((_, i) => `select public.register_health_record($1, $${i * 3 + 3}, $${i * 3 + 4}, $${i * 3 + 5})
      where not exists (select 1 from public.health_records where org_id = $1 and hn = $${i * 3 + 3});`).join("\n")}
    ${ctx.claims(null)} commit;`, [ctx.orgId, [owner, ...nurses.map((k) => people[k])], ...charts.flatMap((c) => [c.hn, c.name, c.summary])])

  // Care teams and notes; each note is keyed by its encounter reference.
  for (const [i, chart] of charts.entries()) {
    const team = TEAM[chart.branch].map((k) => people[k])
    const visits = Array.from({ length: chart.visits }, (_, v) => {
      const d = new Date(Date.UTC(year, 6 + ((i + v * 2) % 5), 3 + ((i * 7 + v * 11) % 24)))
      const date = d.toISOString().slice(0, 10) <= today ? d.toISOString().slice(0, 10) : today
      return { ref: `ENC-${chart.hn.slice(3)}-${v + 1}`, date, template: v ? "follow_up" : "general", author: team[v % 2] }
    })
    await ctx.sql(`begin;
      insert into public.health_care_team(org_id, record_id, user_id)
        select $1, r.id, u::uuid from public.health_records r, jsonb_array_elements_text($3::jsonb) u
        where r.org_id = $1 and r.hn = $2 and not exists (select 1 from public.health_care_team t where t.org_id = $1 and t.record_id = r.id and t.user_id = u::uuid);
      ${visits.map((v, k) => `${ctx.claims(v.author)}
      select public.create_clinic_visit_note($1, r.id, $${k * 4 + 4}::date, $${k * 4 + 5}, $${k * 4 + 6}, $${k * 4 + 7}, ${"$" + (visits.length * 4 + 4)}, ${"$" + (visits.length * 4 + 5)}, ${"$" + (visits.length * 4 + 6)})
        from public.health_records r where r.org_id = $1 and r.hn = $2
        and not exists (select 1 from public.clinic_visit_notes n where n.org_id = $1 and n.record_id = r.id and n.encounter_ref = $${k * 4 + 5});`).join("\n")}
      ${ctx.claims(null)} commit;`,
    [ctx.orgId, chart.hn, [owner, ...team], ...visits.flatMap((v) => [v.date, v.ref, v.template, `${chart.c[0]} (ข้อมูลสาธิต)`]), chart.c[1], chart.c[2], chart.c[3]])
  }

  return ctx.json(`select json_build_object(
    'charts', (select count(*) from public.health_records where org_id = $1),
    'care_team_seats', (select count(*) from public.health_care_team where org_id = $1),
    'visit_notes', (select count(*) from public.clinic_visit_notes where org_id = $1),
    'practitioners', (select count(*) from public.user_roles where org_id = $1 and role_key = 'practitioner'),
    'owner_charts', (select count(*) from public.health_care_team where org_id = $1 and user_id = $2))`, [ctx.orgId, owner])
}
