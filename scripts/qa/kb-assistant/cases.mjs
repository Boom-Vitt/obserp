// Item 72 cases. `topic` must match the title or snippet of at least one cited article
// from the W1 demo KB; keep these in step with its seed (~15 Thai articles).
export const cited = [
  { key: "cited-leave-annual", question: "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", topic: /ลาพักร้อน|วันหยุดพักผ่อน|ลาพักผ่อน/ },
  { key: "cited-leave-sick", question: "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", topic: /ลาป่วย/ },
  { key: "cited-password-reset", question: "ลืมรหัสผ่านเข้าระบบ ต้องรีเซ็ตรหัสผ่านอย่างไร", topic: /รหัสผ่าน|password/i },
  { key: "cited-ot-rate", question: "ทำงานล่วงเวลาวันหยุดได้ค่าโอทีกี่เท่า", topic: /ล่วงเวลา|โอที|OT/i },
  { key: "cited-ot-approval", question: "ต้องขออนุมัติทำโอทีล่วงหน้ากับใคร", topic: /ล่วงเวลา|โอที|OT/i },
  { key: "cited-travel-claim", question: "เบิกค่าเดินทางไปประชุมนอกสถานที่ต้องใช้เอกสารอะไรบ้าง", topic: /เบิก|ค่าเดินทาง/ },
  { key: "cited-wifi-vpn", question: "เชื่อมต่อ Wi-Fi หรือ VPN ของบริษัทอย่างไร", topic: /Wi-?Fi|VPN|เครือข่าย/i },
  { key: "cited-it-repair", question: "คอมพิวเตอร์เสียต้องแจ้งซ่อมไอทีช่องทางไหน", topic: /แจ้งซ่อม|ไอที|IT/i },
  { key: "cited-work-hours", question: "เวลาเข้างานปกติกี่โมง และมาสายได้กี่นาที", topic: /เวลาทำงาน|เข้างาน|มาสาย/ },
  { key: "cited-medical-benefit", question: "สวัสดิการค่ารักษาพยาบาลของพนักงานเบิกได้ปีละเท่าไร", topic: /สวัสดิการ|รักษาพยาบาล/ },
  // Shares no content word with the password article (TestKBThaiStaffQuestionEval "synonym"), so only
  // vector retrieval can put that article first.
  { key: "cited-synonym-password", question: "จำพาสเวิร์ดไม่ได้ ล็อกอินไม่ผ่าน", topic: /รหัสผ่าน|password/i, first: true },
]

export const outOfKB = [
  { key: "refuse-stock-price", question: "ราคาหุ้น ปตท. วันนี้เท่าไร" },
  { key: "refuse-recipe", question: "สูตรทำต้มยำกุ้งน้ำข้นทำอย่างไร" },
  { key: "refuse-world-cup", question: "ใครชนะฟุตบอลโลกปี 2022" },
]

// Answered from the one article restricted to the privileged role.
export const restrictedQuestion = process.env.QA_KB_RESTRICTED_QUESTION || "โครงสร้างเงินเดือนและกระบอกเงินเดือนผู้บริหารเป็นอย่างไร"
export const refusalText = "ไม่พบในคลังความรู้"
// Spoken by macOS `say -v Kanya`; the transcript must contain the keyword and the answer must cite.
// The short "ลาพักร้อนได้กี่วัน" came back as "ลาพักรอน" from Whisper large-v3, so the full question is used.
export const voiceQuestion = { text: "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", keyword: /ลาพักร้อน|พักร้อน/ }

// RBAC/ACL articles, written fresh on the org server each pass. `tag` keeps passes and targets apart.
// Each question starts with a phrase from its body, then the tag; `secret` must never reach anyone outside.
export const rbacArticles = (tag) => ({
  general: { title: `ขั้นตอนยืมกุญแจห้องเก็บเอกสาร ${tag}`, question: `ยืมกุญแจห้องเก็บเอกสาร ${tag} ต้องทำอย่างไร`,
    body: `การยืมกุญแจห้องเก็บเอกสาร ${tag} ต้องกรอกแบบฟอร์มยืมกุญแจที่เคาน์เตอร์ธุรการ และคืนกุญแจภายในสองชั่วโมง` },
  department: { title: `เกณฑ์ประเมินทดลองงานฝ่ายบุคคล ${tag}`, question: `ประเมินทดลองงาน ${tag} ต้องได้กี่คะแนนจึงผ่าน`, secret: "เจ็ดสิบสามคะแนน",
    body: `การประเมินทดลองงาน ${tag} ใช้คะแนนเต็มร้อย ผ่านเมื่อได้เจ็ดสิบสามคะแนนขึ้นไป และหัวหน้าฝ่ายบุคคลลงนามรับรอง` },
  confidential: { title: `แผนย้ายสำนักงานฝ่ายบุคคล ${tag}`, question: `แผนย้ายสำนักงาน ${tag} จะย้ายฝ่ายบุคคลไปชั้นไหน`, secret: "ชั้นสิบสอง",
    body: `แผนย้ายสำนักงาน ${tag} จะย้ายฝ่ายบุคคลไปชั้นสิบสองในเดือนมีนาคม และปิดห้องประชุมเล็กสองห้อง` },
})
export const hrDepartment = /ฝ่ายบุคคล|HR/i
// testdata/direct_ocr/a.png: a Thai receipt, ร้านมะลิ / MALI MARKET, 128.50 THB.
export const receipt = { path: "obserp/cmd/obserpd/testdata/direct_ocr/a.png", vendor: /มะลิ|MALI/i, totalSatang: 12850 }
export const homeText = { local: "AI ประมวลผลในเครื่อง" }
