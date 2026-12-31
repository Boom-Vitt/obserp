import type { Access } from "../../lib/access";

const commands = {
  start: ["เริ่มเคส", "เปิดเคส", "เริ่มขั้นตอนงาน", "เริ่มเวิร์กโฟลว์", "start a case", "start workflow", "trigger workflow"],
  note: ["บันทึกงาน", "ลงบันทึก", "จดบันทึก", "new note", "add a note"],
  work: ["งานของฉัน", "งานของผม", "my work", "my tasks"],
  handoff: ["ส่งต่องาน", "ส่งงานต่อ", "ส่งมอบงาน", "hand over work", "hand off work", "handoff work", "handover work", "handoff", "handover"],
  today: ["ภาพรวมวันนี้", "today's overview", "today overview", "today"],
  leave: ["ขอลา", "ขอลางาน", "request leave", "apply for leave"],
  overtime: ["ขอโอที", "ขอot", "ขอทำงานล่วงเวลา", "request overtime", "request ot"],
  expense: ["ขอเบิก", "ขอเบิกค่าใช้จ่าย", "claim an expense", "expense claim", "request expense", "request reimbursement"],
  requests: ["คำขอของฉัน", "คำขอของผม", "my requests"],
};
export type StaffTask = keyof typeof commands;

// Only a note may carry free text. Keep it literal until the author confirms the form.
export function noteDraft(text: string) {
  const draft = /^(?:(?:จดบันทึก|ลงบันทึก|บันทึกงาน)(?:\s*[:：]\s*|\s+)|(?:new note|add a note)\s*:\s*)(.+)$/iu.exec(text.trim())?.[1].trim();
  return draft && !/^(?:หน่อย)?(?:ครับ|ค่ะ)$/.test(draft) ? draft : undefined;
}

// Only a whole command can open a page. Never extract people, dates or amounts from chat.
export function staffTaskFor(text: string): StaffTask | undefined {
  if (noteDraft(text)) return "note";
  const phrase = text.trim().toLowerCase().replace(/[.!。]+$/, "").replace(/\s+/g, " ").trim();
  const key = /[ก-๙]/.test(phrase)
    ? phrase.replaceAll(" ", "").replace(/^(?:ช่วย|กรุณา)?(?:เปิด(?!เคส)|แสดง|ดู)?/, "").replace(/(?:ครับ|ค่ะ)$/, "").replace(/หน่อย$/, "")
    : phrase.replace(/^(?:please )?(?:open |show )?/, "").replaceAll("’", "'");
  return (Object.keys(commands) as StaffTask[]).find(task => commands[task].includes(key));
}

export function staffTaskPath(task: StaffTask) {
  if (task === "note") return "/notes";
  if (task === "work" || task === "handoff" || task === "start") return "/my-work";
  return task === "today" ? "/today" : "/self-service";
}

export function canOpenStaffTask(access: Access, task: StaffTask) {
  if (!access.canPath(staffTaskPath(task))) return false;
  if (task === "note") return access.can("notes", "create");
  if (task === "expense") return access.auditor || access.can("expenses", "create");
  if (task === "leave" || task === "overtime") return access.auditor ? task === "leave" : access.can("leave", "create");
  return true;
}
