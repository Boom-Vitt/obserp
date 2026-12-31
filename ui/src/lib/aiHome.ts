import type { QueryClient } from "@tanstack/react-query";
import { refreshAfterChange } from "./refreshAfterChange";

// View model for the Local AI & Data Factory Home. Every value comes from GET /api/v2/ai/home.
export const AI_HOME_QUERY_KEY = ["ai", "home"] as const;
export const OCR_HISTORY_QUERY_KEY = ["ai", "ocr", "history"] as const;

/** A saved or deleted scan changes both the inbox count and the history list. */
export function refreshOcrQueue(queryClient: QueryClient) {
  return Promise.all([
    refreshAfterChange(queryClient, AI_HOME_QUERY_KEY),
    refreshAfterChange(queryClient, OCR_HISTORY_QUERY_KEY),
  ]);
}

export interface AIHomeStatus {
  org_id: string;
  security: { local_only: boolean; egress: "local" | "linked_mac" | "remote_blocked"; audit_log: boolean };
  edge: { this_device: "desktop" | "phone"; linked_devices?: number | null };
  engine: { provider: string; model: string; ready: boolean; warm: boolean; last_answer_ms: number | null };
  data_factory: { documents: number; chunks: number; graph_links: number | null; last_ingest_at: string | null } | null;
  ocr_pending: number | null;
  /** True when this kernel serves GET /api/v2/ai/kb/conversations. */
  kb_history?: boolean;
  /** Owners and admins only. */
  admin?: { model_path: string; origin: string };
}

const PROVIDERS: Record<string, string> = { mlx: "MLX", llamacpp: "llama.cpp", vllm: "vLLM" };

function bangkokTime(iso: string): string {
  const parts = Object.fromEntries(
    new Intl.DateTimeFormat("th-TH", {
      day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone: "Asia/Bangkok",
    }).formatToParts(new Date(iso)).map((p) => [p.type, p.value]),
  );
  return `${parts.day} ${parts.month} ${parts.year} ${parts.hour}:${parts.minute}`;
}

export function aiHomeTrust(s: AIHomeStatus) {
  const where = !s.engine.ready ? "ไม่พร้อม"
    : s.security.egress === "linked_mac" ? "Mac ขององค์กร (เชื่อมแล้ว)"
    : s.security.egress === "remote_blocked" ? "ปลายทางภายนอก (ถูกบล็อก)" : "เครื่องนี้";
  const egress = s.security.egress === "remote_blocked" ? "บล็อกปลายทางภายนอก" : "เปิด";
  const security = [
    { label: "AI ประมวลผลที่", value: where, ok: s.engine.ready && s.security.local_only },
    { label: "กันข้อมูลออกนอกเครื่อง", value: egress, ok: s.security.local_only },
    { label: "บันทึกการใช้งาน (audit log)", value: s.security.audit_log ? "เปิด" : "ปิด", ok: s.security.audit_log },
  ];
  return { localOnly: s.security.local_only, security };
}

export function aiHomeView(s: AIHomeStatus) {
  const edge = [`เครื่องนี้ (${s.edge.this_device === "phone" ? "มือถือ" : "เดสก์ท็อป"})`];
  if (s.edge.linked_devices != null) edge.push(`อุปกรณ์เชื่อมต่อ ${s.edge.linked_devices}`);

  const engine = s.engine.ready
    ? [
        PROVIDERS[s.engine.provider] ?? s.engine.provider,
        s.engine.model,
        s.engine.warm ? "พร้อมใช้งาน (อุ่นเครื่องแล้ว)" : "พร้อมใช้งาน",
        ...(s.engine.last_answer_ms === null ? [] : [`ตอบล่าสุด ${(s.engine.last_answer_ms / 1000).toFixed(1)} วินาที`]),
      ]
    : ["ยังไม่พร้อม"];

  const df = s.data_factory;
  const factory = df
    ? [
        `เอกสาร ${df.documents}`,
        `ชิ้นข้อมูล ${df.chunks}`,
        ...(df.graph_links === null ? [] : [`ลิงก์กราฟ ${df.graph_links}`]),
        df.last_ingest_at ? `นำเข้าล่าสุด ${bangkokTime(df.last_ingest_at)}` : "ยังไม่เคยนำเข้า",
      ]
    : ["ยังอ่านสถานะไม่ได้"];

  return {
    ...aiHomeTrust(s),
    layers: [
      { key: "edge", name: "Edge Hardware", detail: edge.join(" · "), ok: true },
      { key: "engine", name: "Local AI Engine", detail: engine.filter(Boolean).join(" · "), ok: s.engine.ready },
      { key: "factory", name: "Data Factory", detail: factory.join(" · "), ok: df !== null },
    ],
  };
}
