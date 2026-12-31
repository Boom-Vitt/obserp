import { neutralAiText } from "../../lib/aiNames";
import type { DataFactoryProfileCounts, DataFactoryRecommendation } from "./dataFactoryClient";

const statusTh = {
  ready: "พร้อมใช้งาน",
  prep: "ต้องเตรียมข้อมูล",
  more: "ต้องเพิ่มตัวอย่าง",
  missing: "ยังไม่ได้เก็บข้อมูล",
  no: "ไม่แนะนำ",
};

// Match Recommendations in export.go by ID. Counts and readiness come from the overview.
function thaiAdvice(rec: DataFactoryRecommendation, profile: DataFactoryProfileCounts) {
  switch (rec.id) {
    case "search":
      return [
        "ค้นหาคำถามและคำตอบที่ผ่านมา",
        "ค้นหาตามความหมายได้ทั้งภาษาไทยและภาษาอังกฤษ",
        "สร้างดัชนีด้วยโมเดลแปลงข้อความเป็นเวกเตอร์แล้วค้นหาได้โดยไม่ต้องฝึกโมเดล",
      ];
    case "eval_test":
      return [
        "ทดสอบโมเดลก่อนเปลี่ยนมาใช้",
        "ลองส่งคำขอจริงของคุณให้โมเดลใหม่เพื่อตรวจว่าตอบได้ตรงตามที่ต้องการหรือไม่",
        `เลือกคำขอที่หลากหลาย${rec.target > 0 ? ` ${rec.target.toLocaleString("th")} รายการ` : ""} กันไว้ทดสอบเท่านั้น ห้ามใช้ฝึกโมเดล`,
      ];
    case "prompt_router":
      return [
        "แยกคำขอที่ง่ายให้โมเดลต้นทุนต่ำ",
        "โมเดลขนาดเล็กช่วยตัดสินว่าคำขอใดจำเป็นต้องใช้โมเดลที่มีต้นทุนสูงกว่า",
        "ระบุว่าคำขอแต่ละรายการง่ายหรือยาก โดยให้โมเดลขนาดใหญ่ช่วยจัดกลุ่มได้",
      ];
    case "report_writer":
      return [
        "เขียนรายงานตามรูปแบบของคุณ",
        "เปลี่ยนโจทย์งานเป็นรายงานผลตามรูปแบบที่ทีมใช้",
        "ข้อมูลนี้ใช้สอนรูปแบบรายงานได้ แต่ไม่ได้บันทึกวิธีใช้เครื่องมือในการตรวจสอบ",
      ];
    case "summariser":
      return [
        "สรุปบทสนทนายาว",
        "ย่อบทสนทนาให้ผู้ช่วยนำไปทำงานต่อได้",
        "เชื่อมสรุปแต่ละรายการกับบทสนทนาต้นฉบับ",
      ];
    case "thai_assistant":
      return [
        "ผู้ช่วยภาษาไทยที่ใช้สำนวนของคุณ",
        "ตอบคำขอภาษาไทยตามแนวคำถามและคำตอบที่คุณต้องการ",
        "เก็บตัวอย่างต่อและนำเข้าประวัติการสนทนากับผู้ช่วย AI",
      ];
    case "thai_ocr":
      return [
        "อ่านข้อความภาษาไทยจากภาพ (OCR)",
        "ใช้โมเดลขนาดเล็กอ่านข้อความแทนบริการ OCR แบบเสียเงิน" +
          (profile.ocr == null ? "" : ` พบการเรียกใช้ OCR ${profile.ocr.toLocaleString("th")} ครั้ง`),
        rec.have === 0
          ? "สร้างดัชนีจากโฟลเดอร์ที่มีภาพและข้อความที่ถูกต้องของแต่ละภาพ"
          : profile.ocr_test == null
            ? "ข้อมูลชุดทดสอบห้ามใช้ฝึกโมเดล"
            : `กันไว้ทดสอบอีก ${profile.ocr_test.toLocaleString("th")} คู่ ห้ามใช้ฝึกโมเดล`,
      ];
    case "thai_stt":
      return [
        "ถอดเสียงพูดภาษาไทยเป็นข้อความ",
        "ถอดเสียงภาษาไทยและภาษาถิ่นโดยไม่ต้องใช้บริการแบบเสียเงิน",
        "เพิ่มไฟล์เสียงพร้อมคำถอดเสียงที่ถูกต้อง",
      ];
    case "coding_agent":
      return [
        "ใช้โมเดลในเครื่องแทนผู้ช่วยเขียนโค้ด",
        "ให้โมเดลแก้ไขโค้ดและเรียกใช้เครื่องมือได้เหมือนผู้ช่วย AI",
        "ไม่มีบันทึกการเรียกใช้เครื่องมือ และโมเดลในเครื่องยังทำงานได้ไม่เทียบเท่าผู้ช่วยเหล่านี้",
      ];
  }
}

// Translate the surrounding guidance without pinning model names or sizes in the UI.
function thaiModel(hint: string) {
  return hint
    .replace("Works with any model", "ใช้ได้กับทุกโมเดล")
    .replace(/^Use (.+) as they are$/, "ใช้ $1 ได้เลย")
    .replace(/^Start from /, "เริ่มจาก ")
    .replace(", the smallest current Gemma, as a classifier", " เพื่อจำแนกคำขอ")
    .replace(" with LoRA", " ร่วมกับ LoRA")
    .replace(". For speed: ", " หากเน้นความเร็ว ใช้ ")
    .replace(" active)", " ที่ใช้งาน)")
    .replace(". Smaller: ", " รุ่นที่เล็กกว่า ได้แก่ ")
    .replace("; test their Thai first", " ควรทดสอบภาษาไทยก่อน")
    .replace("; Typhoon Isan for the Isan dialect", " หรือ Typhoon Isan สำหรับภาษาอีสาน")
    .replaceAll(" or ", " หรือ ");
}

function countText(rec: DataFactoryRecommendation, th: boolean, ready: boolean) {
  if (rec.have == null) return null;
  const locale = th ? "th" : "en";
  const have = rec.have.toLocaleString(locale);
  if (!rec.target) {
    if (rec.id !== "search") return null;
    return th ? `ค้นหาได้จาก ${have} ข้อความ` : `${have} messages to search`;
  }
  const target = rec.target.toLocaleString(locale);
  if (rec.have < rec.target) return th ? `${have} จาก ${target} ตัวอย่าง` : `${have} of ${target} examples`;
  if (th) return `มี ${have} ตัวอย่าง ครบตามเป้าหมาย ${target} ตัวอย่างแล้ว`;
  return ready ? `${have} examples; ${target} is enough` : `${have} examples (target ${target})`;
}

export function recommendationLabels(rec: DataFactoryRecommendation, profile: DataFactoryProfileCounts, th: boolean) {
  const advice = thaiAdvice(rec, profile);
  const status = advice && Object.hasOwn(statusTh, rec.status) ? rec.status : null;
  const [title, what, next] = th && advice
    ? advice
    : [rec.title, rec.what, rec.next_step].map(neutralAiText);
  const model = neutralAiText(rec.model || "");
  return {
    title, what, next, status,
    count: countText(rec, th, status === "ready"),
    model: th ? thaiModel(model) : model,
    label: status ? (th ? statusTh[status] : rec.status_label) : (th ? "ไม่ทราบสถานะ" : "Unknown status"),
  };
}
