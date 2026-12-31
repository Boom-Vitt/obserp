import type { AiBot, BotDraft, BotVisibility } from "../../lib/aiBotsApi";

/** Pure form helpers shared by BotCreateModal and BotInspectorDrawer. */

export const STARTER_SOUL_MD = `# ตัวตน
คุณคือผู้ช่วยขององค์กร ทำหน้าที่ช่วยตอบคำถามและสรุปข้อมูลให้ทีมงาน

# น้ำเสียง
สุภาพ กระชับ ตรงประเด็น ใช้ภาษาไทยเป็นหลัก

# ขอบเขต
- ตอบเฉพาะเรื่องที่อยู่ในหน้าที่ของบอทนี้
- ไม่เปิดเผยข้อมูลส่วนบุคคลหรือข้อมูลที่ผู้ใช้ไม่มีสิทธิ์เห็น
- หากไม่แน่ใจ ให้บอกตรงๆ และแนะนำแหล่งข้อมูลที่ควรตรวจสอบ
`;

export const VISIBILITY_LABELS: Record<BotVisibility, [string, string]> = {
  private: ["ส่วนตัว (เฉพาะฉัน)", "Private (only me)"],
  roles: ["ตามบทบาท", "By role"],
  branches: ["ตามสาขา", "By branch"],
  org: ["ทั้งองค์กร", "Whole organization"],
};

export const AUDIENCE_HINTS: Record<BotVisibility, [string, string]> = {
  private: ["ตั้งใจใช้บอทเป็นการส่วนตัว", "Intended for personal use."],
  roles: ["เลือกตามบทบาท แต่ยังไม่ได้ระบุบทบาทในแบบฟอร์มนี้", "By role. No specific roles are set in this form."],
  branches: ["เลือกตามสาขา แต่ยังไม่ได้ระบุสาขาในแบบฟอร์มนี้", "By branch. No specific branches are set in this form."],
  org: ["กลุ่มเป้าหมายคือทั้งองค์กร", "The intended audience is the whole organization."],
};

/** Private is always allowed; publishing wider needs catalog.can_publish. The current value stays selectable. */
export function visibilityOptions(canPublish: boolean, current?: BotVisibility): BotVisibility[] {
  if (canPublish) return ["private", "roles", "branches", "org"];
  return current && current !== "private" ? ["private", current] : ["private"];
}

export function toggleItem<T>(list: readonly T[], item: T): T[] {
  return list.includes(item) ? list.filter((x) => x !== item) : [...list, item];
}

export function validBotName(name: string): boolean {
  const n = name.trim().length;
  return n >= 1 && n <= 80;
}

/** Trims text fields and drops an empty model so the server keeps its default. */
export function buildBotDraft(form: BotDraft): BotDraft {
  const { model_id, ...rest } = form;
  const draft: BotDraft = { ...rest, name: form.name.trim(), description: form.description.trim() };
  if (model_id?.trim()) draft.model_id = model_id.trim();
  return draft;
}

/** Applies a patch to a cached bot for optimistic display. */
export function applyBotPatch(bot: AiBot, patch: Partial<BotDraft>): AiBot {
  return { ...bot, ...patch, rag_scope: patch.rag_scope ?? bot.rag_scope };
}
