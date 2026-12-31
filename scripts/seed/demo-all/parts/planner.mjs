// Executive plans for /planner (แผนงานผู้บริหาร): shared improvement plans at every branch, saved through the
// product API (/api/v2/ops/plans) by the workspace admin. A step may only name someone currently placed at the
// plan's branch and the step's team (private.planner_people), so สาขา 3, whose seed staff hold no team binding,
// first gets its cook and driver placed with the self-service role (dept_requester: leave, expenses,
// requisitions, tickets, documents, read-only planner), signed like the QA employee's binding in org.mjs.
// Plans are keyed by title: a second run writes nothing.
export const after = ["org"]

// [site, plan team, title, steps as [team, seed person key, title], edges as "from>to" step numbers]
const PLANS = [
  ["00000", "FIN", "ปิดงบการเงินเดือนพฤศจิกายน 2569 ทุกสาขา", [
    ["FIN", "apofficer", "รวบรวมใบแจ้งหนี้ผู้ขายและใบเสร็จจาก 4 สาขา"],
    ["FIN", "finmanager", "กระทบยอดบัญชีธนาคารและเงินสดย่อย"],
    ["FIN", "apofficer", "ตรวจทานภาษีหัก ณ ที่จ่ายและยื่น ภ.ง.ด.53"],
    ["FIN", "cfo", "อนุมัติงบทดลองและส่งคณะผู้บริหาร"]], "1>2 1>3 2>4 3>4"],
  ["00000", "PUR", "จัดซื้อเครื่องมือแพทย์ไตรมาส 1/2570", [
    ["PUR", "purmanager", "รวบรวมความต้องการเครื่องมือแพทย์จากสาขา 1–3"],
    ["FIN", "finmanager", "ตรวจวงเงินงบลงทุนปี 2570"],
    ["PUR", "buyer", "ขอใบเสนอราคาจากผู้ขายอย่างน้อย 3 ราย"],
    ["QUA", "qualitymgr", "กำหนดเกณฑ์ตรวจรับตามมาตรฐานความปลอดภัย"],
    ["PUR", "purmanager", "สรุปผลคัดเลือกผู้ขายและออกใบสั่งซื้อ"]], "1>2 1>3 2>5 3>5 4>5"],
  ["00000", "IT", "ย้ายระบบสำรองข้อมูลไปศูนย์ข้อมูลสำรอง", [
    ["IT", "itmanager", "ประเมินปริมาณข้อมูลและเวลากู้คืนที่ยอมรับได้"],
    ["IT", "dpo", "ทบทวนการเข้ารหัสและสิทธิ์เข้าถึงตาม PDPA"],
    ["IT", "helpdesk", "ทดสอบกู้คืนข้อมูลจากสำเนาสำรอง"],
    ["QUA", "auditor", "ตรวจหลักฐานการทดสอบกู้คืน"]], "1>2 1>3 2>4 3>4"],
  ["00000", "HR", "สรรหาพยาบาลวิชาชีพเพิ่ม 12 อัตรา", [
    ["HR", "hrdirector", "ยืนยันกรอบอัตรากำลังพยาบาลกับผู้บริหาร"],
    ["HR", "hrofficer", "ประกาศรับสมัครและคัดกรองใบสมัคร"],
    ["FIN", "finmanager", "ตรวจงบประมาณค่าจ้างปี 2570"],
    ["HR", "training", "จัดปฐมนิเทศพยาบาลใหม่"],
    ["HR", "payroll", "ตั้งค่าเงินเดือนและประกันสังคมพนักงานใหม่"]], "1>2 1>3 2>4 3>5 4>5"],
  ["00000", "QUA", "เตรียมรับการประเมินคุณภาพ HA ปี 2570", [
    ["QUA", "qualitymgr", "ประเมินตนเองตามมาตรฐาน HA ทุกหมวด"],
    ["QUA", "doccontrol", "ปรับเอกสารคุณภาพเป็นฉบับปัจจุบัน"],
    ["HR", "training", "อบรมทบทวนความปลอดภัยผู้ป่วยแก่หัวหน้างาน"],
    ["IT", "itmanager", "เตรียมรายงานตัวชี้วัดจากระบบสารสนเทศ"],
    ["QUA", "auditor", "ตรวจติดตามภายในก่อนวันประเมิน"]], "1>2 1>3 1>4 2>5 3>5 4>5"],
  ["00001", "OPD", "ลดเวลารอคอยผู้ป่วยนอกให้ไม่เกิน 45 นาที", [
    ["OPD", "opdnurseb1", "วัดเวลารอคอยแต่ละจุดบริการ 2 สัปดาห์"],
    ["OPD", "receptionb1", "เปิดนัดหมายล่วงหน้าทางโทรศัพท์และไลน์"],
    ["LAB", "labb1", "แยกช่องเจาะเลือดผู้ป่วยนัดล่วงหน้า"],
    ["PHA", "pharmb1", "เตรียมยาผู้ป่วยโรคเรื้อรังล่วงหน้า"],
    ["OPD", "opdnurseb1", "สรุปเวลารอคอยหลังปรับปรุง"]], "1>2 1>3 1>4 2>5 3>5 4>5"],
  ["00001", "OR", "เปิดใช้ห้องผ่าตัดห้องที่ 11", [
    ["ENG", "engb1", "ติดตั้งระบบปรับอากาศแรงดันบวกและไฟฉุกเฉิน"],
    ["OR", "ornurseb1", "จัดชุดเครื่องมือและรายการตรวจสอบก่อนผ่าตัด"],
    ["PHA", "pharmb1", "สำรองยาระงับความรู้สึกและยาฉุกเฉิน"],
    ["NUR", "nursedirector", "จัดตารางเวรพยาบาลห้องผ่าตัดเพิ่ม"],
    ["OR", "ornurseb1", "ซ้อมเปิดห้องผ่าตัดก่อนใช้งานจริง"]], "1>2 1>3 2>5 3>5 4>5"],
  ["00001", "ER", "ซ้อมแผนรับผู้บาดเจ็บจำนวนมาก (MCI) ปลายปี", [
    ["ER", "erheadb1", "ทบทวนแผนรับอุบัติเหตุหมู่และจุดคัดแยก"],
    ["ICU", "icunurseb1", "เตรียมเตียงวิกฤตสำรอง 4 เตียง"],
    ["OR", "ornurseb1", "เตรียมห้องผ่าตัดฉุกเฉิน 2 ห้อง"],
    ["LAB", "labb1", "สำรองเลือดและชุดตรวจด่วน"],
    ["RAD", "radb1", "จัดคิวเอกซเรย์และซีทีด่วน"],
    ["ER", "erheadb1", "ซ้อมแผนร่วมและสรุปบทเรียน"]], "1>2 1>3 1>4 1>5 2>6 3>6 4>6 5>6"],
  ["00001", "RAD", "บำรุงรักษาเครื่องซีทีสแกนประจำปี", [
    ["RAD", "radb1", "เลือกช่วงหยุดเครื่องที่กระทบผู้ป่วยน้อยที่สุด"],
    ["ENG", "engb1", "ประสานช่างผู้ผลิตและตรวจระบบไฟฟ้า"],
    ["OPD", "receptionb1", "แจ้งเลื่อนนัดผู้ป่วยที่ได้รับผลกระทบ"],
    ["RAD", "radb1", "ทดสอบคุณภาพภาพหลังบำรุงรักษา"]], "1>2 1>3 2>4"],
  ["00001", "IPD", "ป้องกันผู้ป่วยพลัดตกหกล้มในหอผู้ป่วยใน", [
    ["IPD", "nurseb1", "ประเมินความเสี่ยงพลัดตกผู้ป่วยรับใหม่ทุกราย"],
    ["ENG", "engb1", "ติดตั้งราวจับและไฟส่องทางในห้องน้ำ"],
    ["NUR", "nursedirector", "อบรมพยาบาลเรื่องการเคลื่อนย้ายผู้ป่วย"],
    ["IPD", "nurseb1", "ติดตามอุบัติการณ์รายเดือน"]], "1>4 2>4 3>4"],
  // The QA employee (qa, dept_requester at 00001/HK) is the only person placed on สาขา 1's housekeeping team, so
  // these are the shared plans a staff login reads on /planner.
  ["00001", "HK", "ทำความสะอาดเชิงรุกช่วงไข้หวัดใหญ่ระบาด สาขา 1", [
    ["HK", "qa", "เช็ดฆ่าเชื้อจุดสัมผัสร่วมทุก 2 ชั่วโมงในหอผู้ป่วย"],
    ["HK", "qa", "ตรวจนับน้ำยาฆ่าเชื้อและผ้าไมโครไฟเบอร์รายสัปดาห์"],
    ["HK", "qa", "บันทึกผลตรวจความสะอาดห้องแยกโรคส่งหัวหน้างาน"]], "1>3 2>3"],
  ["00001", "HK", "จัดการผ้าเปื้อนและขยะติดเชื้อ สาขา 1", [
    ["HK", "qa", "แยกถุงผ้าเปื้อนติดเชื้อตามสีที่กำหนด"],
    ["HK", "qa", "นัดรอบรถเก็บขยะติดเชื้อกับผู้รับจ้าง"],
    ["HK", "qa", "สรุปปริมาณขยะติดเชื้อรายเดือน"]], "1>2 2>3"],
  ["00002", "OPD", "ขยายคลินิกเบาหวานวันเสาร์", [
    ["OPD", "contactb2", "สำรวจผู้ป่วยเบาหวานที่สะดวกมาวันเสาร์"],
    ["PHA", "pharmb2", "เตรียมยาและอินซูลินสำหรับคลินิกวันเสาร์"],
    ["IPD", "nurseb2", "จัดพยาบาลสอนการฉีดอินซูลิน"],
    ["OPD", "contactb2", "เปิดนัดหมายและแจ้งผู้ป่วย"]], "1>2 1>3 2>4 3>4"],
  ["00002", "ER", "ปรับเส้นทางรถพยาบาลฉุกเฉินช่วงน้ำหลาก", [
    ["ER", "erb2", "ทบทวนเวลาออกเหตุ 3 เดือนที่ผ่านมา"],
    ["TRN", "transportb2", "สำรวจเส้นทางเลี่ยงจุดน้ำท่วม"],
    ["ER", "erb2", "ซ้อมออกเหตุตามเส้นทางใหม่"]], "1>2 2>3"],
  ["00003", "KIT", "อาหารและรถรับส่งผู้ป่วยฟอกไต สาขา 3", [
    ["KIT", "kitchenb3", "จัดเมนูอาหารโซเดียมต่ำสำหรับผู้ป่วยฟอกไต"],
    ["TRN", "driverb3", "จัดรอบรถรับส่งผู้ป่วยฟอกไตเช้าและบ่าย"],
    ["KIT", "kitchenb3", "เตรียมอาหารว่างหลังฟอกไตตามรอบรถ"]], "1>3 2>3"],
  ["00003", "TRN", "ตรวจสภาพรถรับส่งก่อนเทศกาลปีใหม่", [
    ["TRN", "driverb3", "ตรวจสภาพรถตู้และอุปกรณ์ปฐมพยาบาล"],
    ["KIT", "kitchenb3", "จัดน้ำดื่มและอาหารสำรองประจำรถ"],
    ["TRN", "driverb3", "บันทึกระยะทางและค่าน้ำมันรายสัปดาห์"]], "1>3 2>3"],
]

// สาขา 3's cook and driver, placed at their own team.
const PLACEMENTS = [["kitchenb3", "KIT"], ["driverb3", "TRN"]]

// The POST bodies for the plans not saved yet. Throws if a step names someone not placed at the plan's branch
// and the step's team, which the API would refuse with a bare 403.
export function planBodies(people, ids, existingTitles) {
  return PLANS.filter(([, , title]) => !existingTitles.has(title)).map(([site, team, title, steps, edges]) => ({
    revision: 0, title, site, team, shared: true,
    steps: steps.map(([stepTeam, key, stepTitle], i) => {
      const person = ids[key]
      if (!people.some((p) => p.site === site && p.team === stepTeam && p.person === person))
        throw new Error(`planner: ${key} is not placed at ${site}/${stepTeam} for "${title}"`)
      return { id: `s${i + 1}`, title: stepTitle, person, team: stepTeam }
    }),
    edges: edges.split(" ").map((e) => { const [from, to] = e.split(">"); return { from: "s" + from, to: "s" + to } }),
  }))
}

export async function seed(ctx) {
  const { kbadmin, exec } = ctx.people
  const placed = PLACEMENTS.map(([key]) => ctx.people[key])
  if (!kbadmin || !exec || !ctx.people.qa || placed.includes(undefined)) throw new Error("planner: hospital pack or QA accounts are missing")
  await ctx.sql(`begin;
    insert into public.user_roles(org_id, user_id, role_key) select $1, u, 'dept_requester' from unnest(array[$2, $3]::uuid[]) u on conflict do nothing;
    ${ctx.claims(kbadmin)}
    insert into public.staff_role_bindings(org_id, user_id, role_key, site_codes, department_codes, requested_by)
      values ($1, $2, 'dept_requester', '{00003}', array[$4], $6), ($1, $3, 'dept_requester', '{00003}', array[$5], $6) on conflict do nothing;
    ${ctx.claims(exec)}
    update public.staff_role_bindings set active = true, approved_by = $7
      where org_id = $1 and user_id in ($2, $3) and role_key = 'dept_requester' and not active;
    ${ctx.claims(null)}
    commit;`, [ctx.orgId, ...placed, PLACEMENTS[0][1], PLACEMENTS[1][1], kbadmin, exec])

  const dir = await ctx.api("GET", "/api/v2/ops/plans")
  const bodies = planBodies(dir.people, ctx.people, new Set(dir.plans.map((p) => p.title)))
  for (const body of bodies) await ctx.api("POST", "/api/v2/ops/plans", body)
  ctx.log(`saved ${bodies.length} new plans`)

  return ctx.json(`select json_build_object('plans', count(*), 'branches', count(distinct site), 'steps', sum(jsonb_array_length(steps)))
    from private.executive_plans where org_id = $1 and shared and title = any(array(select jsonb_array_elements_text($2::jsonb)))`,
  [ctx.orgId, PLANS.map((p) => p[2])])
}
