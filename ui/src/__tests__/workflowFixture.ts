import type { WorkflowDefinition, WorkflowStep } from "../lib/workflow";

const DONE = { key: "done", name_th: "เสร็จแล้ว", name_en: "Done" };
const step = (key: string, name_th: string, name_en: string, role: string, after: string[], minutes: number, escalate_role: string, patch: Partial<WorkflowStep> = {}): WorkflowStep => ({
  key, block: "task", name_th, name_en, role, assignee: null, after, when: null, minutes, escalate_role, place: "obserp", outcomes: [DONE],
  max_rounds: null, locked: false, skill: null, ...patch,
});
const insured = { when: { fact: "insured", is: true }, max_rounds: 3 };

/** The built-in discharge workflow, as the database template holds it. */
export const discharge = (): WorkflowDefinition => structuredClone({
  trigger: "manual", facts: [{ key: "insured", name_th: "มีประกัน", name_en: "Insured" }],
  steps: [
    step("summary", "ลงนามสรุปการรักษา", "Sign the summary", "practitioner", [], 60, "ward_head", { place: "his" }),
    step("medicine", "เตรียมยากลับบ้าน", "Prepare take-home medicine", "pharmacist", [], 30, "pharmacy_head", { place: "his" }),
    step("bill", "ปิดบิล", "Close the bill", "ipd_billing", ["medicine"], 20, "acct_manager", { place: "his" }),
    step("teach", "สอนการดูแลที่บ้าน", "Teach home care", "ward_nurse", ["medicine"], 20, "ward_head"),
    step("check_pack", "ตรวจชุดเอกสารเคลม", "Check the claim pack", "ar_claims_acct", ["summary", "bill"], 15, "acct_manager", { ...insured, locked: true }),
    step("send", "ส่งให้บริษัทประกัน", "Send to the insurer", "ar_claims_acct", ["check_pack"], 10, "acct_manager", insured),
    step("record_reply", "บันทึกคำตอบบริษัทประกัน", "Record the insurer reply", "ar_claims_acct", ["send"], 120, "acct_manager", { ...insured, locked: true, outcomes: [
      { key: "accept", name_th: "รับตามผล", name_en: "Accept" }, { key: "patient_pays", name_th: "ผู้ป่วยจ่ายเอง", name_en: "Patient pays" },
      { key: "more_info", name_th: "ขอข้อมูลเพิ่ม", name_en: "More information needed", goto: "check_pack" }] }),
    step("collect", "เก็บเงินส่วนผู้ป่วย", "Collect the patient share", "cashier", ["bill", "record_reply"], 10, "acct_manager", { locked: true, place: "his" }),
    step("release", "ให้ผู้ป่วยกลับบ้าน", "Release the patient", "ward_nurse", ["collect", "teach"], 10, "ward_head", { locked: true }),
  ],
});
