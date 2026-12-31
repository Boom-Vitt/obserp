import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { SupplyChainTab } from "../components/erp-suite/SupplyChainTab";
import type { ErpLotRecall } from "../lib/erpSuiteApi";
import { fire } from "./fakeDom";
import { elements, mountAiPage } from "./mountAiPage";

const hit = (lot: string): ErpLotRecall => ({
  stock: [{
    lot_number: lot, sku: "TEST-SKU", name: "Test stock", quantity: 1, unit: "box",
    warehouse_code: "TEST-WH", warehouse_name: "Test warehouse", expiry_date: null, moves: [],
  }],
});

async function mount(locale = "en", permissions = ["inventory:access"], isBusy = false) {
  const pending: Array<(reply: ErpLotRecall | null | Error) => void> = [];
  const lookup = vi.fn((_lot: string) => new Promise<ErpLotRecall | null>((resolve, reject) => {
    pending.push(reply => reply instanceof Error ? reject(reply) : resolve(reply));
  }));
  const { find, get, click, fetcher, container } = await mountAiPage(
    <AuthContext.Provider value={{
      ready: true, status: "authenticated", session: { authenticated: true, permissions },
      signOut: async () => {}, clearLanding() {}, landing: false,
    }}>
      <SupplyChainTab data={{ lots: [], three_way_matches: [], rfqs: [] }} asOf="2026-01-01" onLookupRecall={lookup} isBusy={isBusy} />
    </AuthContext.Provider>,
    () => { throw new Error("Unexpected request"); },
    () => window.localStorage.setItem("obserp:locale", locale),
  );
  const edit = (value: string) => fire(get("recall-lot-input"), "onChange", { target: { value } });
  const submit = () => click("recall-trace-btn");
  const reply = async (index: number, value: ErpLotRecall | null | Error) => {
    await act(async () => pending[index](value));
  };
  const feedback = () => ({
    hit: find("recall-trace-result")?.textContent,
    miss: find("recall-not-found")?.textContent,
    error: elements(container).find(el => el.getAttribute("role") === "alert")?.textContent,
  });
  return { edit, submit, reply, feedback, lookup, find, fetcher, get, container };
}

describe("Lot recall feedback belongs to the latest unedited submission", () => {
  it.each([
    ["en", "Lot number", "Enter a lot number.", "Looking up lot…", "Lot lookup failed. Try again.", "No movements yet", "No lot with this number in your organisation."],
    ["th", "เลขล็อต", "กรุณากรอกเลขล็อต", "กำลังค้นหาล็อต…", "ค้นหาล็อตไม่สำเร็จ กรุณาลองอีกครั้ง", "ยังไม่มีการเคลื่อนไหว", "ไม่พบเลขล็อตนี้ในองค์กร"],
  ])("guides blank submissions and retries safely in %s", async (locale, label, required, pending, failure, empty, miss) => {
    const ui = await mount(locale);
    const input = ui.get("recall-lot-input");
    const status = () => ui.get("recall-status").textContent;
    for (const value of ["", "   "]) {
      if (value) await ui.edit(value);
      await ui.submit();
      expect(ui.feedback()).toEqual({ error: required });
      expect(input.getAttribute("aria-invalid")).toBe("true");
      expect(input.getAttribute("aria-describedby")).toBe("recall-validation");
      expect(elements(ui.container).find(el => el.getAttribute("id") === "recall-validation")?.textContent).toBe(required);
      expect(input.ownerDocument?.activeElement).toBe(input);
      expect(ui.lookup).not.toHaveBeenCalled();
    }
    expect(input.getAttribute("id")).toBeTruthy();
    expect(elements(ui.container).some(el => el.nodeName === "LABEL" && el.textContent === label &&
      el.getAttribute("for") === input.getAttribute("id"))).toBe(true);
    await ui.edit(" TEST-A ");
    expect(ui.feedback()).toEqual({});
    expect(input.hasAttribute("aria-invalid")).toBe(false);
    expect(input.hasAttribute("aria-describedby")).toBe(false);
    await ui.submit();
    expect(status()).toBe(pending);
    await ui.reply(0, new Error("private diagnostic"));
    expect(ui.feedback()).toEqual({ error: failure });
    expect(ui.container.textContent).not.toContain("private diagnostic");
    expect(status()).toBe("");
    await ui.submit();
    expect(ui.feedback()).toEqual({});
    expect(status()).toBe(pending);
    await ui.reply(1, null);
    expect(ui.feedback()).toEqual({ miss });
    await ui.submit();
    await ui.reply(2, hit("TEST-A"));
    expect(ui.feedback()).toEqual({ hit: expect.stringContaining(empty) });
    expect(ui.lookup.mock.calls).toEqual([["TEST-A"], ["TEST-A"], ["TEST-A"]]);
    expect(ui.fetcher).not.toHaveBeenCalled();
  });

  it("guards direct form submission while busy", async () => {
    const ui = await mount("en", ["inventory:access"], true);
    await ui.edit("TEST-A");
    const button = ui.get("recall-trace-btn");
    expect(button.hasAttribute("disabled")).toBe(true);
    await fire(button.parentNode as typeof button, "onSubmit", { preventDefault() {} });
    expect(ui.lookup).not.toHaveBeenCalled();
  });

  it("distinguishes a hit without movements from no search, then clears it on edit", async () => {
    const ui = await mount();
    expect(ui.feedback()).toEqual({});
    await ui.edit("   ");
    await ui.submit();
    await ui.edit("  TEST-A  ");
    expect(ui.lookup).not.toHaveBeenCalled();
    await ui.submit();
    await ui.reply(0, hit("TEST-A"));
    expect(ui.feedback()).toEqual({ hit: expect.stringMatching(/TEST-A.*No movements yet/) });
    await ui.edit("TEST-B");
    expect(ui.feedback()).toEqual({});
    expect(ui.lookup.mock.calls).toEqual([["TEST-A"]]);
    expect(ui.fetcher).not.toHaveBeenCalled();
  });

  it("clears a no-match message even on a whitespace-only edit", async () => {
    const ui = await mount("th");
    await ui.edit("TEST-A");
    await ui.submit();
    await ui.reply(0, null);
    expect(ui.feedback()).toEqual({ miss: "ไม่พบเลขล็อตนี้ในองค์กร" });
    await ui.edit("TEST-A ");
    expect(ui.feedback()).toEqual({});
  });

  it("clears a failed lookup when the input is emptied", async () => {
    const ui = await mount();
    await ui.edit("TEST-A");
    await ui.submit();
    await ui.reply(0, new Error("Test failure"));
    expect(ui.feedback()).toEqual({ error: "Lot lookup failed. Try again." });
    expect(ui.container.textContent).not.toContain("Test failure");
    await ui.edit("");
    expect(ui.feedback()).toEqual({});
  });

  it("ignores the first reply after A → B → A without a new submission", async () => {
    const ui = await mount();
    await ui.edit("TEST-A");
    await ui.submit();
    await ui.edit("TEST-B");
    await ui.edit("TEST-A");
    await ui.reply(0, hit("TEST-A"));
    expect(ui.feedback()).toEqual({});
    expect(ui.lookup).toHaveBeenCalledTimes(1);
  });

  it.each([null, new Error("Test failure")])("ignores a late %s after clearing", async value => {
    const ui = await mount();
    await ui.edit("TEST-A");
    await ui.submit();
    await ui.edit("");
    await ui.reply(0, value);
    expect(ui.feedback()).toEqual({});
    expect(ui.get("recall-status").textContent).toBe("");
  });

  it.each([hit("TEST-A"), null, new Error("Old failure")])("keeps a newer hit after old reply %#", async value => {
    const ui = await mount();
    await ui.edit("TEST-A");
    await ui.submit();
    await ui.edit("TEST-B");
    await ui.submit();
    await ui.reply(1, hit("TEST-B"));
    await ui.reply(0, value);
    expect(ui.feedback()).toEqual({ hit: expect.stringContaining("TEST-B") });
  });

  it("ignores an older same-query success while pending and lets the current failure be retried", async () => {
    const ui = await mount();
    await ui.edit("TEST-A");
    await ui.submit();
    await ui.submit();
    await ui.reply(0, hit("TEST-A"));
    expect(ui.feedback()).toEqual({});
    expect(ui.get("recall-status").textContent).toBe("Looking up lot…");
    await ui.reply(1, new Error("Retry"));
    expect(ui.feedback()).toEqual({ error: "Lot lookup failed. Try again." });
    await ui.submit();
    expect(ui.feedback()).toEqual({});
    await ui.reply(2, null);
    expect(ui.feedback()).toEqual({ miss: "No lot with this number in your organisation." });
  });

  it("hides the lookup without inventory access", async () => {
    const ui = await mount("en", []);
    expect(ui.find("recall-lot-input")).toBeNull();
    expect(ui.find("recall-trace-btn")).toBeNull();
    expect(ui.lookup).not.toHaveBeenCalled();
  });
});
