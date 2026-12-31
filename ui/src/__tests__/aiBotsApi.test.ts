import { afterEach, describe, expect, it, vi } from "vitest";
import { HttpError } from "../lib/api";
import {
  AI_BOT_CHANGED_EVENT,
  type AiBot,
  botErrorText,
  botFolder,
  filterBots,
  getActiveBotId,
  resolveActiveBot,
  setActiveBotId,
} from "../lib/aiBotsApi";

const bot = (over: Partial<AiBot>): AiBot => ({
  id: "b",
  org_id: "o",
  name: "Bot",
  description: "",
  icon_key: "bot",
  color_hex: "#2563EB",
  soul_md: "",
  visibility: "private",
  is_system_default: false,
  tools: [],
  effective_tools: [],
  rag_scope: {},
  memory_enabled: true,
  revision: 1,
  pinned: false,
  sort_order: 0,
  can_manage: true,
  memory_count: 0,
  ...over,
});

const central = bot({ id: "sys", name: "ผู้ช่วยกลาง obserp", is_system_default: true, visibility: "org" });
const mine = bot({ id: "mine", name: "Tax helper", pinned: true, last_thread: { id: "t", title: "VAT", updated_at: "", preview: "ภาษีซื้อเดือนนี้" } });
const team = bot({ id: "team", name: "ฝ่ายขาย", visibility: "roles", description: "Sales SOP" });

describe("aiBotsApi helpers", () => {
  afterEach(() => setActiveBotId(null));

  it("files bots into system, personal and shared folders", () => {
    expect([central, mine, team].map(botFolder)).toEqual(["system", "personal", "shared"]);
  });

  it("filters by name, description and last preview, and by pinned", () => {
    const all = [central, mine, team];
    expect(filterBots(all, "ภาษีซื้อ").map((b) => b.id)).toEqual(["mine"]);
    expect(filterBots(all, "sales").map((b) => b.id)).toEqual(["team"]);
    expect(filterBots(all, "  ").length).toBe(3);
    expect(filterBots(all, "", true).map((b) => b.id)).toEqual(["mine"]);
  });

  it("keeps the active bot when listed, else falls back to the system default", () => {
    expect(resolveActiveBot([mine, central], "mine")?.id).toBe("mine");
    expect(resolveActiveBot([mine, central], "gone")?.id).toBe("sys");
    expect(resolveActiveBot([mine], null)?.id).toBe("mine");
    expect(resolveActiveBot([], "x")).toBeNull();
  });

  it("announces the active bot once per change", () => {
    vi.stubGlobal("window", new EventTarget());
    const seen = vi.fn();
    window.addEventListener(AI_BOT_CHANGED_EVENT, seen);
    setActiveBotId("mine");
    setActiveBotId("mine");
    window.removeEventListener(AI_BOT_CHANGED_EVENT, seen);
    expect(getActiveBotId()).toBe("mine");
    expect(seen).toHaveBeenCalledTimes(1);
    vi.unstubAllGlobals();
  });

  it("explains API failures in Thai without leaking codes", () => {
    expect(botErrorText(new HttpError(422, "x", "bot_content_blocked"), true)).toContain("ความปลอดภัย");
    expect(botErrorText(new HttpError(409, "x", "revision_conflict"), true)).toContain("บันทึกอีกครั้ง");
    expect(botErrorText(new HttpError(403, "x"), true)).toBe("คุณไม่มีสิทธิ์ทำรายการนี้");
    expect(botErrorText(new Error("boom"), false)).toBe("Save failed. Try again.");
  });
});
