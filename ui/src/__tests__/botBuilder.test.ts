import { describe, expect, it } from "vitest";
import type { AiBot } from "../lib/aiBotsApi";
import { applyBotPatch, buildBotDraft, STARTER_SOUL_MD, toggleItem, validBotName, visibilityOptions } from "../components/ai/botBuilderForm";

describe("bot builder form helpers", () => {
  it("offers only private unless the user may publish, keeping a current wider value", () => {
    expect(visibilityOptions(false)).toEqual(["private"]);
    expect(visibilityOptions(false, "org")).toEqual(["private", "org"]);
    expect(visibilityOptions(true)).toEqual(["private", "roles", "branches", "org"]);
  });

  it("validates the trimmed name length 1-80", () => {
    expect(validBotName("   ")).toBe(false);
    expect(validBotName(" a ")).toBe(true);
    expect(validBotName("x".repeat(80))).toBe(true);
    expect(validBotName("x".repeat(81))).toBe(false);
  });

  it("trims the draft and drops an empty model", () => {
    const draft = buildBotDraft({
      name: "  Sales ",
      description: " d ",
      icon_key: "bot",
      soul_md: STARTER_SOUL_MD,
      model_id: "  ",
      visibility: "private",
      tools: ["a"],
      rag_scope: { include_kb: true },
    });
    expect(draft.name).toBe("Sales");
    expect(draft.description).toBe("d");
    expect("model_id" in draft).toBe(false);
    expect(buildBotDraft({ ...draft, model_id: " m1 " }).model_id).toBe("m1");
  });

  it("toggles list membership", () => {
    expect(toggleItem(["a", "b"], "a")).toEqual(["b"]);
    expect(toggleItem(["a"], "b")).toEqual(["a", "b"]);
  });

  it("applies a patch for optimistic display without losing rag scope", () => {
    const bot = { id: "1", name: "A", tools: [], rag_scope: { include_kb: true }, revision: 3 } as unknown as AiBot;
    const next = applyBotPatch(bot, { name: "B" });
    expect(next.name).toBe("B");
    expect(next.rag_scope).toEqual({ include_kb: true });
    expect(next.revision).toBe(3);
  });

  it("starter SOUL has persona, tone and boundary headings", () => {
    expect(STARTER_SOUL_MD).toMatch(/# ตัวตน[\s\S]*# น้ำเสียง[\s\S]*# ขอบเขต/);
  });
});
