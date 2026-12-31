import { act, useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import SelfServicePage from "../routes/self-service";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...await original<typeof import("@tanstack/react-router")>(),
  Link: ({ children, to }: { children: string; to: string }) => <a href={to}>{children}</a>,
}));

const day = "2026-12-17";
const other = "2026-12-18";
const receipt = "00000000-0000-4000-8000-000000000001";
const reviewed = "b".repeat(64);
const expense_reviews = [{ date: day, amount_satang: 1234, reviewed }];
const overlap = "ยังยื่นลาไม่ได้ วันที่ที่เลือกซ้ำซ้อนกับคำขอลาที่มีอยู่แล้ว";
const ok = () => json({ id: "new", status: "PENDING", claim_no: "EXP-NEW" });
const refused = (message?: string, error = "request_rejected") => json({ error, message }, 422);
function delayed() {
  let resolve!: (r: Response) => void;
  const result = new Promise<Response>((done) => { resolve = done; });
  return { result, async finish(r: Response) { await act(async () => resolve(r)); await settle(); } };
}

type Input = FakeElement & { value: string; name: string };
const props = (el: FakeElement) =>
  (el as unknown as Record<string, Record<string, unknown>>)[Object.keys(el).find(k => k.startsWith("__reactProps$"))!];

async function mount(reply: () => Response | Promise<Response> = ok, locale = "th", role = "owner", permissions: string[] = []) {
  const posts: unknown[] = [];
  const rows = ["leave", "ot", "expense", "expense"].map((kind, id) => ({
    id: kind === "expense" ? "same-prefix-" + (id - 1) : String(id), kind, date: day, status: "APPROVED",
    days: kind === "leave" ? 2 : undefined,
    minutes: kind === "ot" ? 51 : undefined,
    amount_satang: id === 2 ? 1234 : null,
  }));
  const read = vi.fn((): Response | Promise<Response> => json({ payslips: [], leave_balances: [], requests: rows, expense_reviews }));
  // Node's FormData doesn't read the repository's fake DOM.
  vi.stubGlobal("FormData", class {
    constructor(private form: FakeElement) {}
    get(name: string) { return (elements(this.form) as Input[]).find(el => el.name === name)?.value ?? ""; }
  });
  let switchViewer!: (email: string) => void;
  function Viewer() {
    const [email, setEmail] = useState("test@example.invalid");
    switchViewer = setEmail;
    return <AuthContext.Provider key={email} value={{ status: "authenticated", ready: true, landing: false, clearLanding() {}, signOut: async () => {},
      session: { authenticated: true, email, role, permissions } }}>
      <SelfServicePage />
    </AuthContext.Provider>;
  }
  const ui = await mountAiPage(
    <Viewer />,
    (url, init) => {
      if (url === "/api/v2/erp/ess/me" && !init?.method) return read();
      if (url !== "/api/v2/erp/ess/requests" || init?.method !== "POST") throw Error("Unexpected ESS call");
      posts.push(JSON.parse(String(init.body)));
      return reply();
    },
    () => localStorage.setItem("obserp:locale", locale),
  );
  const all = () => elements(ui.container);
  const tag = (name: string) => all().find(el => el.tagName === name)!;
  const input = (name: string) => (all() as Input[]).find(el => el.name === name)!;
  const kind = (value: string) => fire(tag("SELECT"), "onChange", { target: { value } });
  const type = async (name: string, value: string) => {
    const el = input(name);
    el.value = value;
    if (props(el).onChange) await fire(el, "onChange", { target: el, currentTarget: el });
  };
  const fill = async (value: string, date = day) => { await type("date", date); await type("quantity", value); };
  const submit = () => fire(tag("FORM"), "onSubmit", { currentTarget: tag("FORM"), preventDefault() {} });
  const note = (name: string) => {
    const el = input(name);
    expect(el.getAttribute("aria-invalid")).toBe("true");
    const id = el.getAttribute("aria-describedby");
    expect(id).toBeTruthy();
    return all().find(n => n.getAttribute("id") === id)!.textContent;
  };
  const feedback = (role: string) => elements(tag("FORM")).filter(n => n.getAttribute("role") === role).map(n => n.textContent).join(" ");
  const disabled = () => tag("BUTTON").hasAttribute("disabled");
  return { ...ui, posts, read, tag, input, kind, type, fill, submit, note, disabled,
    async nextViewer() {
      // Mirror AuthGate's query clear and authenticated subtree remount.
      await act(async () => { ui.client.clear(); switchViewer("next@example.invalid"); });
      await settle();
    },
    alert: () => feedback("alert"), status: () => feedback("status"), options: () => all().filter(n => n.tagName === "OPTION").map(n => n.getAttribute("value")) };
}

describe("ESS 212–213 and follow-up 344–353 (synthetic requests only)", () => {
  it("removes the displayed leave refusal immediately when editing its date", async () => {
    const f = await mount(() => refused(overlap));
    await f.fill("1");
    await f.submit();
    expect(f.alert()).toContain("ซ้ำ");
    await f.type("date", other);
    expect(f.alert()).toBe("");
    await f.type("date", day);
    expect(f.alert()).toBe("");
  });

  it("never shows the overtime refusal on a blank expense form", async () => {
    const f = await mount(() => refused());
    await f.kind("ot");
    await f.fill("1");
    await f.submit();
    expect(f.alert()).toBeTruthy();
    await f.kind("expense");
    expect(f.alert()).toBe("");
    expect(f.posts).toEqual([{ kind: "ot", date: day, minutes: 1 }]);
  });

  it("ignores a late refusal across type changes and translates the current overlap into English", async () => {
    const pending = delayed();
    const f = await mount(vi.fn().mockImplementationOnce(() => pending.result).mockImplementation(() => refused(overlap)), "en");
    await f.fill("1");
    await f.submit();
    await f.kind("expense");
    await f.kind("leave");
    await pending.finish(refused(overlap));
    expect(f.alert()).toBe("");
    await f.fill("1");
    await f.submit();
    expect(f.note("date")).toMatch(/overlap/i);
    expect(f.status()).toBe("");
  });

  it.each([["leave", "", "1"], ["leave", day, "367"], ["ot", day, "1441"], ["expense", day, "1,2"]])(
    "rejects %s with date %j and quantity %j before fetch", async (kind, date, quantity) => {
      const f = await mount();
      await f.kind(kind);
      await f.fill(quantity, date);
      await f.submit();
      expect(f.posts).toEqual([]);
    },
  );

  it.each(["leave", "ot", "expense"])("%s names both missing fields, focuses the date and rejects impossible dates", async kind => {
    const f = await mount();
    await f.kind(kind);
    await f.submit();
    expect(f.posts).toEqual([]);
    expect(f.tag("FORM").hasAttribute("noValidate")).toBe(true);
    expect(f.note("date")).toContain("วันที่");
    expect(f.note("quantity")).toContain(kind === "leave" ? "วัน" : kind === "ot" ? "นาที" : "บาท");
    expect(document.activeElement).toBe(f.input("date"));
    for (const date of ["   ", "2026-02-29", "2026-12", "0000-01-01"]) {
      await f.fill("1", date);
      await f.submit();
      expect(f.posts).toEqual([]);
      expect(f.note("date")).toContain("วันที่");
    }
  });

  it.each([
    ["leave", "366", "วัน"], ["ot", "1440", "นาที"], ["expense", "", "บาท"],
  ])("%s blocks invalid quantities and links localized guidance", async (kind, max, unit) => {
    const f = await mount();
    await f.kind(kind);
    const invalid = max ? ["1.5", String(Number(max) + 1)] : ["0.001", "90071992547409.92", "1,2", "1 2", "1฿2"];
    for (const value of ["", "  ", "0", "-1", "1e2", ...invalid]) {
      await f.fill(value);
      await f.submit();
      expect(f.posts, value).toEqual([]);
      expect(f.note("quantity")).toContain(unit);
      expect(f.note("quantity")).toContain(max || "1,250.50");
      expect(document.activeElement).toBe(f.input("quantity"));
      expect(f.status()).toBe("");
    }
  });

  it.each([
    ["leave", "366", { days: 366 }], ["ot", "1440", { minutes: 1440 }],
    ["expense", "0.01", { amount_satang: 1 }], ["expense", "฿1,250.50", { amount_satang: 125050 }],
    ["expense", "90071992547409.91", { amount_satang: Number.MAX_SAFE_INTEGER }],
  ] as const)("sends %s %s exactly once, refreshes and clears success on edit", async (kind, value, body) => {
    const f = await mount();
    await f.kind(kind);
    await f.fill(value, "2028-02-29");
    await f.submit();
    expect(f.posts).toEqual([{ kind, date: "2028-02-29", ...body }]);
    expect(f.read).toHaveBeenCalledTimes(2);
    expect(f.status()).toContain("ส่งคำขอแล้ว");
    await f.submit();
    expect(f.posts).toHaveLength(1);
    await f.type("quantity", "2");
    expect(f.status()).toBe("");
    expect(f.disabled()).toBe(false);
  });

  it("keeps rejected leave values, clears a duplicate on date edit, and retries the same form", async () => {
    const f = await mount(vi.fn().mockImplementationOnce(() => refused(overlap))
      .mockImplementationOnce(() => refused(undefined, "leave_allowance_not_set")).mockImplementation(ok));
    await f.fill("1");
    await f.submit();
    expect(f.status()).toBe("");
    expect(f.note("date")).toContain("ซ้ำ");
    expect(document.activeElement).toBe(f.input("date"));
    expect(f.input("quantity").value).toBe("1");
    expect(f.input("date").value).toBe(day);
    await f.type("date", other);
    expect(f.alert()).toBe("");
    expect(f.input("date").getAttribute("aria-invalid")).not.toBe("true");
    await f.submit();
    expect(f.alert()).toMatch(/วันลา.*ผู้อนุมัติ.*ฝ่ายบุคคล/);
    expect(f.alert()).not.toMatch(/ซ้ำ|HTTP|ผูก/);
    expect(f.status()).toBe("");
    expect(f.read).toHaveBeenCalledTimes(1);
    await f.submit();
    expect(f.posts).toEqual([day, other, other].map(date => ({ kind: "leave", date, days: 1 })));
    expect(f.status()).toContain("ส่งคำขอแล้ว");
    expect(f.alert()).toBe("");
    await f.kind("ot");
    expect(f.status()).toBe("");
  });

  it("clears leave HR guidance and a bare one-minute 422 across type changes in both directions", async () => {
    const f = await mount(vi.fn().mockImplementationOnce(() => refused(undefined, "employee_record_not_linked")).mockImplementation(() => refused()));
    await f.fill("1");
    await f.submit();
    expect(f.alert()).toMatch(/ผูก.*ฝ่ายบุคคล/);
    await f.kind("ot");
    expect(f.alert()).toBe("");
    await f.fill("1");
    await f.submit();
    expect(f.alert()).toMatch(/ล่วงเวลา.*วันที่.*นาที/);
    expect(f.alert()).toContain("ช่วงที่ฝ่ายบุคคลเปิดรับ");
    expect(f.alert()).not.toMatch(/request_rejected|HTTP|ผู้อนุมัติ|ผูก|ซ้ำ/);
    expect(f.status()).toBe("");
    await f.kind("expense");
    expect(f.alert()).toBe("");
    await f.submit();
    expect(f.note("quantity")).toContain("บาท");
    expect(f.posts).toEqual([{ kind: "leave", date: day, days: 1 }, { kind: "ot", date: day, minutes: 1 }]);
    await f.kind("ot");
    expect(f.alert()).toBe("");
    expect(f.status()).toBe("");
  });

  it.each(["date", "quantity", "kind"])("isolates a late 422 after a %s round trip, including duplicate attempts", async field => {
    const pending = delayed();
    const f = await mount(() => pending.result);
    await f.fill("1");
    await f.submit();
    expect(f.disabled()).toBe(true);
    await f.submit();
    expect(f.posts).toHaveLength(1);
    if (field === "kind") {
      await f.kind("ot");
      expect(f.disabled()).toBe(false);
      await f.kind("leave");
      await f.fill("1");
    } else {
      await f.type(field, field === "date" ? other : "2");
      expect(f.disabled()).toBe(false);
      await f.type(field, field === "date" ? day : "1");
    }
    expect(f.disabled()).toBe(true);
    await f.submit();
    expect(f.posts).toHaveLength(1);
    await pending.finish(refused(overlap));
    expect(f.alert()).toBe("");
    expect(f.status()).toBe("");
    expect(f.disabled()).toBe(false);
    expect(f.read).toHaveBeenCalledTimes(1);
  });

  it.each([200, 502])("keeps the detached %i outcome and blocks a second 100-baht POST", async status => {
    const pending = delayed();
    const f = await mount(vi.fn().mockImplementationOnce(() => pending.result).mockImplementation(ok));
    await f.kind("expense");
    await f.fill("100");
    await f.submit();
    await f.type("quantity", "1000");
    expect(f.disabled()).toBe(true);
    await f.submit();
    expect(f.posts).toHaveLength(1);
    await f.type("quantity", "100");
    expect(f.disabled()).toBe(true);
    await pending.finish(status === 200 ? ok() : json({ error: "private" }, status));
    expect.soft(f.status()).toBe(status === 200 ? "ส่งคำขอแล้ว · รอดำเนินการ · EXP-NEW" : "");
    expect.soft(f.alert()).toMatch(status === 200 ? /^$/ : /ยืนยัน.*ตรวจสอบคำขอของฉัน/);
    expect.soft(f.disabled()).toBe(true);
    await f.submit();
    expect(f.posts).toEqual([{ kind: "expense", date: day, amount_satang: 10000 }]);
    await f.type("quantity", "100.00");
    expect(f.disabled()).toBe(true);
    await f.submit();
    expect(f.posts).toHaveLength(1);
    expect(f.read).toHaveBeenCalledTimes(status === 200 ? 2 : 1);
  });

  it.each(["date", "kind"])("protects an equivalent expense after a %s round trip and an explicit fresh start", async field => {
    const pending = delayed();
    const f = await mount(vi.fn().mockImplementationOnce(() => pending.result).mockImplementation(ok), "en");
    await f.kind("expense");
    await f.fill("100");
    await f.type("receipt_ref", receipt);
    await f.submit();
    if (field === "date") await f.type("date", other);
    else await f.kind("ot");
    await pending.finish(field === "date" ? ok() : json({ message: "private" }, 502));
    expect(f.status()).toBe("");
    expect(f.alert()).toBe("");
    if (field === "kind") await f.kind("expense");
    expect(f.input("receipt_ref").value).toBe("");
    await f.fill("100.00");
    await f.type("receipt_ref", " " + receipt + " ");
    expect(f.disabled()).toBe(true);
    if (field === "date") expect(f.status()).toContain("Request sent");
    else expect(f.alert()).toMatch(/unconfirmed.*check my requests/i);
    await f.submit();
    const claim = { kind: "expense", date: day, amount_satang: 10000, receipt_ref: receipt };
    expect(f.posts).toEqual([claim]);
    const fresh = elements(f.tag("FORM")).find(el => el.tagName === "BUTTON" && /new request/i.test(el.textContent))!;
    expect(fresh.getAttribute("type")).toBe("button");
    await f.click(fresh);
    expect(f.posts).toHaveLength(1);
    expect(f.status()).toBe("");
    expect(f.alert()).toBe("");
    expect(f.input("receipt_ref").value).toBe("");
    expect(f.input("quantity").value).toBe("");
    expect(document.activeElement).toBe(f.input("date"));
    await f.fill("100");
    await f.type("receipt_ref", receipt);
    await f.submit();
    if (field === "kind") {
      expect(f.posts).toEqual([claim]);
      expect(f.alert()).toMatch(/unconfirmed.*check my requests/i);
      f.read.mockReturnValueOnce(json({ requests: [], expense_reviews: [] }));
      await f.click("ess-expense-recheck");
      expect(f.posts).toEqual([claim]);
      await f.submit();
      expect(f.posts).toEqual([claim]);
      await fire(f.input("separate_bill"), "onChange", { target: { checked: true } });
      await f.submit();
    }
    expect(f.posts).toEqual([claim, claim]);
    expect(f.status()).toContain("Request sent");
  });

  it.each([true, false])("keeps each concurrent result with its own payload (leave first: %s)", async first => {
    const leave = delayed(), ot = delayed();
    const f = await mount(vi.fn().mockImplementationOnce(() => leave.result).mockImplementationOnce(() => ot.result), "en");
    await f.fill("1");
    await f.submit();
    await f.kind("ot");
    await f.fill("1");
    await f.submit();
    if (first) await leave.finish(ok());
    await ot.finish(json({ message: "private" }, 502));
    if (!first) await leave.finish(ok());
    expect(f.alert()).toMatch(/unconfirmed.*check my requests/i);
    expect(f.status()).toBe("");
    expect(f.disabled()).toBe(true);
    await f.submit();
    await f.kind("leave");
    await f.fill("01");
    expect(f.status()).toContain("Request sent");
    expect(f.alert()).toBe("");
    expect(f.disabled()).toBe(true);
    await f.submit();
    await f.kind("ot");
    await f.fill("01");
    expect(f.alert()).toMatch(/unconfirmed.*check my requests/i);
    expect(f.status()).toBe("");
    await f.submit();
    expect(f.posts).toEqual([{ kind: "leave", date: day, days: 1 }, { kind: "ot", date: day, minutes: 1 }]);
    expect(f.read).toHaveBeenCalledTimes(2);
  });

  it("keeps a receipt on a format-only edit and resets it on a new draft after a timeout", async () => {
    const f = await mount(() => json({ message: "private" }, 408), "en");
    await f.kind("expense");
    await f.fill("100");
    await f.type("receipt_ref", receipt);
    await f.submit();
    await f.type("quantity", "100.00");
    expect(f.input("receipt_ref").value).toBe(receipt);
    expect(f.alert()).toMatch(/check my requests/i);
    expect(f.disabled()).toBe(true);
    await f.submit();
    expect(f.posts).toEqual([{ kind: "expense", date: day, amount_satang: 10000, receipt_ref: receipt }]);
    await f.type("quantity", "101");
    expect(f.input("receipt_ref").value).toBe("");
    expect(f.alert()).toBe("");
    expect(f.disabled()).toBe(true);
    expect(f.tag("FORM").textContent).toMatch(/100\.00.*2026-12-17/);
    await f.submit();
    expect(f.posts).toHaveLength(1);
    await fire(f.input("new_bill"), "onChange", { target: { checked: true } });
    expect(f.disabled()).toBe(false);
    await f.type("quantity", "102");
    expect(f.disabled()).toBe(true);
    await f.type("quantity", "100");
    expect(f.alert()).toMatch(/unconfirmed/i);
    expect(f.input("new_bill")).toBeUndefined();
  });

  it("does not persist results or carry a previous viewer's completed or late submission into a new form", async () => {
    const pending = delayed();
    const f = await mount(vi.fn().mockImplementationOnce(ok).mockImplementationOnce(() => pending.result).mockImplementation(ok));
    const before = new Map(f.memory);
    await f.kind("expense");
    await f.fill("100");
    await f.type("receipt_ref", receipt);
    await f.submit();
    expect(f.status()).toContain("ส่งคำขอแล้ว");
    await f.fill("101");
    await f.submit();
    expect(f.posts[1]).toEqual({ kind: "expense", date: day, amount_satang: 10100 });
    expect(f.memory).toEqual(before);
    await f.nextViewer();
    await f.kind("expense");
    await f.fill("101");
    await pending.finish(json({ message: "private" }, 502));
    expect(f.alert()).toBe("");
    expect(f.disabled()).toBe(false);
    await f.fill("100");
    await f.type("receipt_ref", receipt);
    expect(f.status()).toBe("");
    await f.submit();
    expect(f.posts).toHaveLength(3);
    expect(f.posts[2]).toEqual(f.posts[0]);
    expect(f.memory).toEqual(before);
  });

  it("keeps the new session's pending claim locked when a previous account's POST returns late", async () => {
    const first = delayed(), second = delayed();
    const f = await mount(vi.fn().mockImplementationOnce(() => first.result).mockImplementationOnce(() => second.result), "en");
    await f.kind("expense");
    await f.fill("100");
    await f.submit();
    await f.nextViewer();
    await f.kind("expense");
    await f.fill("100");
    await f.type("vendor", "Another seller");
    await f.submit();
    await first.finish(json({}, 502));
    expect(f.alert()).toBe("");
    await f.type("vendor", "Corrected seller");
    await f.submit();
    expect(f.posts).toHaveLength(2);
    await second.finish(json({}, 408));
    expect(f.alert()).toContain("Submission unconfirmed");
  });

  it("keeps a newer overtime refusal when an older leave succeeds and refreshes", async () => {
    const pending = delayed();
    const f = await mount(vi.fn().mockImplementationOnce(() => pending.result).mockImplementation(() => refused("SQLSTATE private")));
    await f.fill("1");
    await f.submit();
    await f.kind("ot");
    await f.fill("1");
    await f.submit();
    expect(f.posts).toHaveLength(2);
    await pending.finish(ok());
    expect(f.alert()).toContain("ล่วงเวลา");
    expect(f.alert()).not.toMatch(/SQLSTATE|private|HTTP|request_rejected/);
    expect(f.status()).toBe("");
    expect(f.read).toHaveBeenCalledTimes(2);
    await f.kind("leave");
    await f.fill("1");
    expect(f.status()).toContain("ส่งคำขอแล้ว");
    expect(f.alert()).toBe("");
    await f.submit();
    expect(f.posts).toHaveLength(2);
  });

  it("does not replace a newer success or steal focus when the earlier date is refused", async () => {
    const pending = delayed();
    const f = await mount(vi.fn().mockImplementationOnce(() => pending.result).mockImplementation(ok));
    await f.fill("1");
    await f.submit();
    await f.type("date", other);
    await f.submit();
    f.input("quantity").focus();
    await pending.finish(refused(overlap));
    expect(f.status()).toContain("ส่งคำขอแล้ว");
    expect(f.alert()).toBe("");
    expect(document.activeElement).toBe(f.input("quantity"));
    expect(f.posts).toEqual([day, other].map(date => ({ kind: "leave", date, days: 1 })));
    expect(f.read).toHaveBeenCalledTimes(2);
  });

  it.each([
    ["ยังยื่นลาไม่ได้ ประเภทการลานี้ยังไม่เปิดใช้งาน กรุณาติดต่อฝ่ายบุคคล", /leave type.*HR/i],
    ["ยังยื่นลาไม่ได้ ระบบปฏิเสธคำขอลานี้ กรุณาตรวจสอบข้อมูลหรือติดต่อฝ่ายบุคคล", /check.*HR/i],
    ["ยังยื่นลาไม่ได้ เพราะยังไม่ได้ตั้งวันลาและผู้อนุมัติของคุณสำหรับปีนี้ กรุณาติดต่อฝ่ายบุคคล", /allowance.*HR/i],
    ["ยังยื่นลาไม่ได้ ลาพักร้อน คงเหลือ 2.5 วัน ไม่พอสำหรับจำนวนวันที่ขอ", /2.5 days/i],
    ["internal HR SQLSTATE " + overlap, /check the date and number of days/i],
  ] as const)("limits translated leave guidance to known reasons (%s)", async (message, expected) => {
    const f = await mount(() => refused(message), "en");
    await f.fill("3");
    await f.submit();
    expect(f.alert()).toMatch(expected);
    expect(f.alert()).not.toMatch(/SQLSTATE|overlap|HTTP|request_rejected/);
    expect(f.status()).toBe("");
    if (message.startsWith("internal")) expect(f.alert()).not.toContain("HR");
  });

  it("does not carry an in-flight receipt into an expense with another date", async () => {
    const pending = delayed();
    const f = await mount(vi.fn().mockImplementationOnce(() => pending.result).mockImplementation(ok));
    await f.kind("expense");
    await f.fill("15");
    await f.type("receipt_ref", receipt);
    await f.submit();
    await f.type("date", other);
    await f.submit();
    expect(f.posts).toHaveLength(1);
    expect(f.input("receipt_ref").value).toBe("");
    await fire(f.input("new_bill"), "onChange", { target: { checked: true } });
    await f.submit();
    await pending.finish(refused());
    expect(f.posts[1]).toEqual({ kind: "expense", date: other, amount_satang: 1500 });
    expect(f.status()).toContain("ส่งคำขอแล้ว");
    expect(f.alert()).toBe("");
  });

  it("keeps an optional receipt on rejection, isolates edits and drops it when leaving expense", async () => {
    const pending = delayed();
    const f = await mount(vi.fn().mockImplementationOnce(() => refused(undefined, "approver_not_assigned"))
      .mockImplementationOnce(() => pending.result).mockImplementation(ok), "en");
    await f.kind("expense");
    await f.fill("0.29");
    await f.type("receipt_ref", " " + receipt + " ");
    await f.submit();
    expect(f.alert()).toMatch(/approver.*HR/i);
    expect(f.input("receipt_ref").value.trim()).toBe(receipt);
    expect(f.posts[0]).toEqual({ kind: "expense", date: day, amount_satang: 29, receipt_ref: receipt });
    await f.submit();
    await f.type("receipt_ref", "new-draft");
    await pending.finish(ok());
    expect(f.input("receipt_ref").value).toBe("new-draft");
    expect(f.status()).toBe("");
    await f.kind("leave");
    await f.fill("1");
    await f.submit();
    await f.kind("expense");
    await f.fill("1.1");
    await f.submit();
    expect(f.posts.slice(2)).toEqual([{ kind: "leave", date: day, days: 1 }, { kind: "expense", date: day, amount_satang: 110 }]);
    expect(f.status()).toContain("Request sent");
  });

  it("does not reuse the previous successful expense receipt", async () => {
    const f = await mount();
    await f.kind("expense");
    await f.fill("10");
    await f.type("receipt_ref", receipt);
    await f.submit();
    await f.type("quantity", "11");
    await f.submit();
    expect(f.posts[1]).toEqual({ kind: "expense", date: day, amount_satang: 1100 });
  });

  it("omits a whitespace-only receipt and guards a double submit before the next render", async () => {
    const pending = delayed();
    const f = await mount(() => pending.result);
    await f.kind("expense");
    await f.fill("0.10");
    await f.type("receipt_ref", "   ");
    const form = f.tag("FORM");
    const send = props(form).onSubmit as (event: object) => void;
    const event = { currentTarget: form, preventDefault() {} };
    await act(async () => { send(event); send(event); });
    await settle();
    expect(f.posts).toEqual([{ kind: "expense", date: day, amount_satang: 10 }]);
    await pending.finish(refused("private", "employee_record_not_linked"));
    expect(f.alert()).toMatch(/เบิก.*จำนวนเงิน/);
    expect(f.alert()).not.toMatch(/private|ผูก|ฝ่ายบุคคล|HTTP/);
    expect(f.status()).toBe("");
  });

  it("uses English minute limits and keeps a restricted submission generic", async () => {
    const f = await mount(() => json({ error: "forbidden", message: "private" }, 403), "en");
    await f.kind("ot");
    await f.fill("0");
    await f.submit();
    expect(f.note("quantity")).toMatch(/minutes.*1.*1440/);
    expect(f.posts).toHaveLength(0);
    await f.type("quantity", "1");
    await f.submit();
    expect(f.alert()).toMatch(/access/);
    expect(f.alert()).not.toMatch(/private|HTTP|forbidden/);
    expect(f.status()).toBe("");
    expect(f.posts).toHaveLength(1);
  });

  it("keeps an expense 403 generic and allows retry of the same rejected claim", async () => {
    const f = await mount(vi.fn().mockImplementationOnce(() => json({ error: "forbidden", message: "private" }, 403)).mockImplementation(ok));
    await f.kind("expense");
    await f.fill("100");
    await f.type("receipt_ref", receipt);
    await f.submit();
    expect(f.alert()).toContain("สิทธิ์");
    expect(f.alert()).not.toMatch(/private|HTTP|ใบเสร็จ|ผู้อื่น|ฝ่ายบุคคล/);
    expect(f.disabled()).toBe(false);
    await f.submit();
    const claim = { kind: "expense", date: day, amount_satang: 10000, receipt_ref: receipt };
    expect(f.posts).toEqual([claim, claim]);
    expect(f.alert()).toBe("");
    expect(f.status()).toContain("ส่งคำขอแล้ว");
  });

  it.each([
    [401, "en", /sign in/i], [404, "en", /unavailable/i], [429, "en", /wait/i],
    [401, "th", /เข้าสู่ระบบ/], [404, "th", /ไม่พบ/], [429, "th", /รอ/],
  ] as const)("separates %i from input errors in %s", async (status, locale, expected) => {
    const f = await mount(() => json({ error: "request_rejected", message: "private" }, status), locale);
    const unauthorized = vi.fn();
    f.win.addEventListener("obserp:unauthorized", unauthorized);
    await f.fill("1");
    await f.submit();
    expect(f.alert()).toMatch(expected);
    expect(f.alert()).not.toMatch(/private|date|days|HTTP|HR|วันที่|ฝ่ายบุคคล/);
    expect(unauthorized).toHaveBeenCalledTimes(status === 401 ? 1 : 0);
    expect(f.disabled()).toBe(false);
    expect(f.status()).toBe("");
  });

  it("reports an interrupted expense without claiming success and reloads only the four fixture rows", async () => {
    const f = await mount(() => { throw new TypeError("private connection detail"); }, "en");
    await f.kind("expense");
    await f.submit();
    expect(f.note("date")).toMatch(/date/i);
    expect(f.note("quantity")).toMatch(/baht/i);
    expect(f.posts).toHaveLength(0);
    await f.fill("0.5");
    await f.submit();
    expect(f.alert()).toMatch(/check.*requests/i);
    expect(f.alert()).not.toContain("private");
    expect(f.status()).toBe("");
    expect(f.read).toHaveBeenCalledTimes(1);
    await act(async () => { await f.client.refetchQueries({ queryKey: ["ess", "me"] }); });
    await settle();
    expect(f.read).toHaveBeenCalledTimes(2);
    expect(f.container.textContent.match(/Approved/g)).toHaveLength(4);
    expect(f.status()).toBe("");
    await f.type("quantity", "0.50");
    expect(f.alert()).toMatch(/check.*requests/i);
    expect(f.disabled()).toBe(true);
    await f.submit();
    expect(f.posts).toHaveLength(1);
  });

  it.each([
    ["internal_audit", [], ["leave", "expense"]],
    ["member", ["expenses:access", "expenses:create"], ["expense"]],
    ["member", ["leave:access", "leave:create"], ["leave", "ot"]],
    ["member", [], []],
  ] as const)("preserves visible types for %s %j", async (role, permissions, kinds) => {
    const f = await mount(ok, "th", role, [...permissions]);
    expect(f.options()).toEqual(kinds);
    expect(Boolean(f.tag("FORM"))).toBe(kinds.length > 0);
  });
});

it.each(["th", "en"])("shows recorded quantities without treating missing money as zero (%s)", async locale => {
  const f = await mount(ok, locale);
  expect(f.container.textContent).toContain(locale === "th" ? "2 วัน" : "2 days");
  expect(f.container.textContent).toContain(locale === "th" ? "51 นาที" : "51 minutes");
  expect(f.container.textContent).toContain("฿12.34");
  expect(f.container.textContent).not.toContain("฿0.00");
});

it.each([["not_saved", 500, "บันทึก"], ["choose_operating_site", 422, "เลือกสาขา"]])(
  "says nothing was saved on %s and lets the same request be sent again", async (error, status, words) => {
  const f = await mount(vi.fn().mockImplementationOnce(() => json({ error }, status)).mockImplementation(ok));
  await f.kind("expense");
  await f.fill("100");
  await f.submit();
  expect(f.alert()).toContain(words);
  expect(f.alert()).not.toContain("ยืนยันผลการส่งไม่ได้");
  expect(f.disabled()).toBe(false);
  await f.submit();
  expect(f.posts).toHaveLength(2);
  expect(f.status()).toContain("ส่งคำขอแล้ว");
});

it("identifies each expense and issued number without additional reads", async () => {
  const f = await mount(() => json({ id: "new", claim_no: "EXP-602", status: "PENDING" }), "en");
  // The raw id shows only while a claim has no number.
  expect(f.container.textContent).toContain("Claim ID same-prefix-1");
  expect(f.container.textContent).toContain("Claim ID same-prefix-2");
  await f.kind("expense");
  await f.fill("1");
  await f.submit();
  expect(f.status()).toContain("EXP-602");
  expect(f.status()).not.toContain("Claim ID");
  expect(f.read).toHaveBeenCalledTimes(2);
  await f.nextViewer();
  expect(f.container.textContent).not.toContain("EXP-602");
  expect(f.container.textContent).not.toContain("Claim ID new");
});

it.each([
  ["leave", "APPROVED", "Approved"],
  ["ot", "REJECTED", "Rejected"],
  ["expense", "APPROVED", "Approved"],
])("refreshes the sent %s status from the same request and kind", async (kind, status, label) => {
  const f = await mount(ok, "en");
  await f.kind(kind);
  await f.fill("1");
  await f.submit();
  expect(f.status()).toContain("Pending");
  f.read.mockReturnValueOnce(json({ payslips: [], leave_balances: [], requests: [
    { id: "new", kind: kind === "leave" ? "ot" : "leave", date: day, status: "PENDING" },
    { id: "new", kind, date: day, status },
  ] }));
  await f.click(elements(f.container).find(n => n.tagName === "BUTTON" && n.textContent === "Refresh requests")!);
  await settle();
  expect(f.status()).toContain(label);
  expect(f.posts).toHaveLength(1);
});

it("refreshes an old request and displays the return reason in the list", async () => {
  const f = await mount();
  f.read.mockReturnValueOnce(json({payslips:[],leave_balances:[],requests:[
    {id:receipt,kind:"expense",date:day,status:"REJECTED",amount_satang:1234,claim_no:"EXP-609",note:"แนบใบเสร็จแท็กซี่"}
  ]}));
  const reload = elements(f.container).find(n=>n.tagName==="BUTTON" && n.textContent==="อัปเดตคำขอ");
  expect(reload).toBeDefined();
  await f.click(reload!);
  await settle();
  expect(f.container.textContent).toContain("EXP-609");
  expect(f.container.textContent).toContain("ส่งกลับให้แก้ไข");
  expect(f.container.textContent).toContain("แนบใบเสร็จแท็กซี่");
});

it.each([{ id: "new", status: "PENDING" }, { id: " ", status: "PENDING", claim_no: "EXP-1" },
  { id: "new", status: "PAID", claim_no: "EXP-1" }])("locks unconfirmed expense replies until a validated read, even after edits", async result => {
  const f = await mount(() => json(result), "en");
  await f.kind("expense");
  await f.fill("100");
  await f.submit();
  await f.type("vendor", "New shop");
  await f.type("document_no", "New number");
  await f.submit();
  expect(f.posts).toHaveLength(1);
  expect(f.status()).toBe("");
  expect(f.alert()).toMatch(/unconfirmed/i);
  f.read.mockReturnValueOnce(json({ error: "unreachable" }, 503));
  await f.click("ess-expense-recheck");
  expect(f.disabled()).toBe(true);
  f.read.mockReturnValueOnce(json({ requests: [{ id: "old", kind: "expense", status: "PENDING", date: day, amount_satang: 10000 }], expense_reviews: [] }));
  await f.click("ess-expense-recheck");
  expect(f.disabled()).toBe(true);
  f.read.mockReturnValueOnce(json({ requests: [], expense_reviews: [] }));
  await f.click("ess-expense-recheck");
  expect(f.disabled()).toBe(true);
  expect(f.status()).toContain("No pending, approved or paid match");
  expect(f.tag("FORM").textContent).toContain("the first claim was not saved or this is a different receipt");
  await fire(f.input("separate_bill"), "onChange", { target: { checked: true } });
  expect(f.disabled()).toBe(false);
  expect(f.posts).toHaveLength(1);
});

it("shows seller and receipt number only for active matching claims without a detail grant", async () => {
  const f = await mount(ok, "en", "internal_audit", []);
  await f.kind("expense");
  const requests = ["PENDING", "APPROVED", "REJECTED", "PAID"].map((status, n) => ({
    id: receipt.slice(0, -1) + n, kind: "expense", status, claim_no: "EXP-" + n, date: day, amount_satang: n === 3 ? 9900 : 1234,
    vendor: "Shop " + n, document_no: "DOC-" + n,
  }));
  f.read.mockReturnValueOnce(json({ requests, expense_reviews, decisions: [] }));
  await f.click(elements(f.container).find(n => n.tagName === "BUTTON" && n.textContent === "Refresh requests")!);
  await f.fill("12.34");
  expect(f.tag("FORM").textContent).toMatch(/Shop 0.*DOC-0.*Shop 1.*DOC-1/);
  expect(f.tag("FORM").textContent).not.toMatch(/Shop [23]|DOC-[23]|Open claim/);
});

it("shows an earlier matching expense before accepting a different receipt", async () => {
  const f = await mount();
  await f.kind("expense");
  await f.fill("12.34");
  await f.submit();
  expect(f.posts).toHaveLength(0);
  expect(f.tag("FORM").textContent).toContain("วันและยอดเงินตรงกัน");
  const confirm = () => fire(f.input("separate_bill"), "onChange", { target: { checked: true } });
  await confirm();
  await f.type("quantity", "99");
  await f.fill("12.34");
  await f.submit();
  expect(f.posts).toHaveLength(0);
  await f.type("vendor", " City cab ");
  await f.type("document_no", "S-112");
  await f.type("category", "Taxi");
  await confirm();
  await f.submit();
  expect(f.posts).toEqual([{ kind: "expense", date: day, amount_satang: 1234,
    expense: { vendor: "City cab", document_no: "S-112", category: "Taxi", reviewed } }]);
});

it("checks linked drafts against every current match and posts only the compact acknowledgement", async () => {
  const f = await mount();
  await f.kind("expense");
  await f.fill("12.34");
  await f.type("vendor", "City cab");
  await f.type("receipt_ref", receipt);
  await f.submit();
  expect(f.posts).toHaveLength(0);
  const confirm = () => fire(f.input("separate_bill"), "onChange", { target: { checked: true } });
  await confirm();
  const current = "c".repeat(64);
  const requests = Array.from({ length: 130 }, (_, i) => ({
    id: `00000000-0000-4000-8000-${String(i).padStart(12, "0")}`, kind: "expense", date: day,
    amount_satang: 1234, status: i % 2 ? "PENDING" : "PAID", claim_no: "EXP-" + i,
  }));
  f.read.mockReturnValueOnce(json({ payslips: [], leave_balances: [], requests,
    expense_reviews: [{ ...expense_reviews[0], reviewed: current }] }));
  await f.click(elements(f.container).find(n => n.tagName === "BUTTON" && n.textContent === "อัปเดตคำขอ")!);
  await settle();
  expect(f.tag("FORM").textContent).toContain("EXP-129");
  await f.submit();
  expect(f.posts).toHaveLength(0);
  await confirm();
  await f.submit();
  expect(f.posts).toEqual([{ kind: "expense", date: day, amount_satang: 1234, receipt_ref: receipt, expense: { reviewed: current } }]);
  expect(JSON.stringify(f.posts[0]).length).toBeLessThan(4096);
});

it("keeps the submitted claim and its decision when both reviewed expenses are returned", async () => {
  const f = await mount(() => json({ id: "new", status: "PENDING", claim_no: "EXP-711" }));
  await f.kind("expense");
  await f.fill("12.34");
  await fire(f.input("separate_bill"), "onChange", { target: { checked: true } });
  await f.submit();
  expect(f.status()).toContain("EXP-711");
  f.read.mockReturnValueOnce(json({ payslips: [], leave_balances: [], requests: [
    { id: receipt, kind: "expense", date: day, status: "REJECTED", amount_satang: 1234, claim_no: "EXP-710" },
    { id: "new", kind: "expense", date: day, status: "REJECTED", amount_satang: 1234, claim_no: "EXP-711" },
  ] }));
  await f.click(elements(f.container).find(n => n.tagName === "BUTTON" && n.textContent === "อัปเดตคำขอ")!);
  await settle();
  expect(f.status()).toContain("EXP-711");
  expect(f.status()).toContain("ส่งกลับให้แก้ไข");
  await f.submit();
  expect(f.posts).toHaveLength(1);
});

it("keeps the receipt editable but explains why a duplicate cannot be submitted", async () => {
  const f = await mount(() => refused(undefined, "expense_receipt_exists"), "th");
  await f.kind("expense");
  await f.fill("135");
  await f.type("vendor", "รถรับส่งสาธิต");
  await f.type("document_no", "A-204");
  await f.submit();
  expect(f.alert()).toContain("ผู้ขายและเลขที่ใบเสร็จตรงกับใบเบิกเดิม");
  expect(f.input("document_no").value).toBe("A-204");
  expect(f.posts).toHaveLength(1);
});

it("drops a stale review if a refresh leaves no matching receipt to confirm", async () => {
  const f = await mount();
  await f.kind("expense");
  await f.fill("12.34");
  await fire(f.input("separate_bill"), "onChange", { target: { checked: true } });
  f.read.mockReturnValueOnce(json({ payslips: [], leave_balances: [], requests: [] }));
  await f.click(elements(f.container).find(n => n.tagName === "BUTTON" && n.textContent === "อัปเดตคำขอ")!);
  await settle();
  expect(f.tag("FORM").textContent).not.toContain("วันและยอดเงินตรงกัน");
  await f.submit();
  expect(f.posts).toEqual([{ kind: "expense", date: day, amount_satang: 1234 }]);
});

it("updates the employee's own list on a stale receipt review and never sends fields with a linked draft", async () => {
  const f = await mount(() => refused(undefined, "expense_review_required"), "en");
  await f.kind("expense");
  await f.fill("40");
  await f.type("vendor", "City cab");
  await f.submit();
  expect(f.read).toHaveBeenCalledTimes(2);
  expect(f.alert()).toContain("Check My requests");
  await f.type("receipt_ref", receipt);
  await f.submit();
  expect(f.posts[1]).toEqual({kind:"expense",date:day,amount_satang:4000,receipt_ref:receipt});
});

type Task = "leave" | "ot" | "expense" | "requests";
const employee: SessionInfo = { authenticated: true, org_id: "demo", user_id: "staff", session_id: "s", role: "member",
  permissions: ["leave:access", "leave:create", "expenses:access", "expenses:create", "assistant:access"] };
async function chatTask(task: Task, viewer: Partial<SessionInfo> = {}, reply: () => Response | Promise<Response> = ok) {
  const posts: unknown[] = [];
  let change!: (value: { task: Task; session: SessionInfo }) => void;
  function Viewer() {
    const [view, set] = useState({ task, session: { ...employee, ...viewer } });
    change = set;
    return <AuthContext.Provider value={{ status: "authenticated", ready: true, landing: false, clearLanding() {}, signOut: async () => {},
      session: view.session }}><SelfServicePage chatTask={view.task} /></AuthContext.Provider>;
  }
  const read = vi.fn((): Response | Promise<Response> => json({
    payslips: [{ period: "2026-12", gross_satang: 999900, net_pay_satang: 999900, deductions: [] }],
    decisions: [{ kind: "leave", id: "private", name: "Another employee", date: day, days: 1 }],
    requests: [{ kind: "expense", id: receipt, claim_no: "EXP-PREV", date: day, amount_satang: 1234, status: "PENDING",
      vendor: "Other seller", document_no: "A55" }, { kind: "leave", id: "leave", date: day, days: 1, status: "PENDING" }],
    expense_reviews, leave_balances: [], approver: { assigned: true, name: "Head" },
  }));
  const ui = await mountAiPage(<Viewer />, (url, init) => {
    if (url.endsWith("/ess/me")) return read();
    if (url.endsWith("/expenses/approver")) return json({ assigned: true, name: "Head" });
    if (url.endsWith("/ess/requests") && init?.method === "POST") {
      posts.push(JSON.parse(String(init.body)));
      return reply();
    }
    throw Error("Unexpected request");
  }, () => localStorage.setItem("obserp:locale", "en"));
  const form = () => elements(ui.container).find(el => el.tagName === "FORM");
  const input = (name: string) => (elements(ui.container) as Input[]).find(el => el.name === name)!;
  const fill = async (quantity: string) => {
    await fire(input("date"), "onChange", { target: { value: day } });
    await fire(input("quantity"), "onChange", { target: { value: quantity } });
  };
  const submit = () => fire(form()!, "onSubmit", { preventDefault() {} });
  const open = async (task: Task, session = employee) => {
    await act(async () => change({ task, session }));
    await settle();
  };
  return { ...ui, posts, read, form, input, fill, submit, open };
}

it.each(["leave", "ot", "expense", "requests"] as const)("keeps the %s chat task private and isolated", async task => {
  const f = await chatTask(task);
  expect(f.container.textContent).not.toMatch(/payslip|9,999|Another employee|Request type|cancel/i);
  expect(f.client.getQueryData(["ess", "me"])).toBeUndefined();
  expect(JSON.stringify(f.client.getQueryCache().getAll().map(q => q.state.data))).not.toMatch(/payslips|decisions|999900|Another employee/);
  expect(f.posts).toEqual([]);
  if (task === "requests") {
    expect(f.form()).toBeUndefined();
    expect(f.container.textContent).toContain("EXP-PREV");
    const buttons = elements(f.container).filter(el => el.tagName === "BUTTON");
    expect(buttons.map(el => el.textContent)).toEqual(["Refresh requests"]);
    expect(elements(f.container).some(el => el.tagName === "A")).toBe(false);
    await f.click(buttons[0]);
    expect(f.read).toHaveBeenCalledTimes(2);
    expect(f.posts).toEqual([]);
    return;
  }
  expect(f.form()).toBeDefined();
  expect(f.container.textContent).not.toContain("EXP-PREV");
  await f.fill(task === "expense" ? "12.34" : "1");
  if (task === "expense") {
    await f.submit();
    expect(f.posts).toEqual([]);
    expect(f.container.textContent).toContain("Other seller");
    await fire(f.input("separate_bill"), "onChange", { target: { checked: true } });
  }
  await f.submit();
  expect(f.posts).toEqual([{ kind: task, date: day, ...(task === "expense" ? { amount_satang: 1234, expense: { reviewed } }
    : task === "leave" ? { days: 1 } : { minutes: 1 }) }]);
});

it.each([
  ["leave", { permissions: ["leave:access"] }], ["expense", { permissions: ["expenses:access", "expenses:create"] }],
  ["ot", { role: "internal_audit" }], ["requests", { user_id: "" }], ["expense", { bot_only_mode: true }],
  ["requests", { authenticated: false }], ["leave", { org_id: "" }], ["expense", { session_id: "" }],
] satisfies [Task, Partial<SessionInfo>][])("denies an unavailable chat task %s before loading the statement", async (task, viewer) => {
  const f = await chatTask(task, viewer);
  expect(f.form()).toBeUndefined();
  expect(f.fetcher).not.toHaveBeenCalled();
});

it.each([true, false])("requires a fresh own-statement read after a site switch with a lost reply (committed: %s)", async committed => {
  const f = await chatTask("expense", { operating_site: "A" }, () => json({}, 502));
  await f.fill("25.50");
  await fire(f.input("vendor"), "onChange", { target: { value: "Shop in A" } });
  await f.submit();
  expect(f.container.textContent).toContain("Submission unconfirmed");
  const loading = delayed();
  f.read.mockImplementationOnce(() => loading.result);
  await f.open("expense", { ...employee, operating_site: "B" });
  expect(f.form()).toBeUndefined();
  await loading.finish(json({}, 503));
  expect(f.form()).toBeUndefined();
  expect(f.posts).toHaveLength(1);
  const row = { kind: "expense", id: receipt, date: day, amount_satang: 2550, status: "PENDING", claim_no: "EXP-25" };
  f.read.mockReturnValueOnce(json({ requests: committed ? [row] : [],
    expense_reviews: committed ? [{ date: day, amount_satang: 2550, reviewed }] : [] }));
  await f.click(elements(f.container).find(el => el.textContent === "Try again" && el.tagName === "BUTTON")!);
  expect(f.input("vendor").value).not.toBe("Shop in A");
  await f.fill("25.50");
  expect(f.posts).toHaveLength(1);
  await f.submit();
  expect(f.posts).toHaveLength(1);
  expect(!!f.input("separate_bill")).toBe(true);
  if (!committed) {
    await f.fill("27.00");
    expect(!!f.input("separate_bill")).toBe(false);
    await f.fill("25.50");
    await fire(f.input("separate_bill"), "onChange", { target: { checked: true } });
    f.read.mockReturnValueOnce(json({ requests: [{ ...row, status: "REJECTED", vendor: "Returned bill" }], expense_reviews: [] }));
    await act(async () => { await f.client.invalidateQueries({ queryKey: ["ess", "me"] }); });
    await settle();
    expect(f.container.textContent).toContain("Returned bill");
    await f.submit();
    expect(f.posts).toHaveLength(1);
    await fire(f.input("separate_bill"), "onChange", { target: { checked: true } });
    await f.submit();
    expect(f.posts[1]).toEqual({ kind: "expense", date: day, amount_satang: 2550 });
  }
});

it.each(["user_id", "session_id", "org_id", "logout"])("does not carry an outstanding site submission across %s", async field => {
  const old = delayed();
  const f = await chatTask("expense", { operating_site: "A" }, vi.fn().mockImplementationOnce(() => old.result).mockImplementation(ok));
  const before = new Map(f.memory);
  await f.fill("25.50");
  await f.submit();
  expect(f.posts).toHaveLength(1);
  await act(async () => {
    if (field === "logout") f.win.dispatchEvent(new Event("obserp:unauthorized"));
    f.client.clear();
  });
  const session = field === "logout" ? employee : { ...employee, [field]: "another" };
  await f.open("expense", { ...session, operating_site: "B" });
  await f.fill("25.50");
  await f.submit();
  await old.finish(json({}, 502));
  expect(f.posts).toHaveLength(2);
  expect(f.container.textContent).not.toContain("Submission unconfirmed");
  expect(f.memory).toEqual(before);
});

it("drops chat drafts on task and identity changes instead of submitting across contexts", async () => {
  const f = await chatTask("leave");
  await f.fill("1");
  await f.open("expense");
  await f.submit();
  expect(f.posts).toEqual([]);
  await f.fill("5.00");
  await f.open("expense", { ...employee, session_id: "new" });
  await f.submit();
  expect(f.posts).toEqual([]);
});

it("lets the chat form refresh a missing review token without opening the full statement", async () => {
  const f = await chatTask("requests");
  f.read.mockReturnValueOnce(json({ requests: [{ id: receipt, kind: "expense", date: day, amount_satang: 1234,
    status: "PENDING", claim_no: "EXP-PREV" }], expense_reviews: [] }));
  await f.open("expense");
  await f.fill("12.34");
  await f.submit();
  expect(f.posts).toEqual([]);
  const reload = elements(f.container).find(el => el.tagName === "BUTTON" && el.textContent === "Refresh requests");
  expect(reload).toBeDefined();
  await f.click(reload!);
  expect(f.input("separate_bill")).toBeDefined();
  expect(f.input("receipt_ref").getAttribute("aria-describedby")).not.toBe("ess-receipt-help");
  await f.submit();
  expect(f.posts).toEqual([]);
});

it("keeps the original expense locked when the user changes the amount during a manual recheck", async () => {
  const f = await mount(() => json({}, 408), "en");
  await f.kind("expense");
  await f.fill("140");
  await f.submit();
  const read = delayed();
  f.read.mockImplementationOnce(() => read.result);
  await f.click("ess-expense-recheck");
  await f.type("quantity", "150");
  await read.finish(json({ requests: [], expense_reviews: [] }));
  expect(f.alert()).toBe("");
  expect(f.status()).toBe("");
  await f.type("quantity", "140");
  expect(f.alert()).toContain("Submission unconfirmed");
  await f.submit();
  expect(f.posts).toHaveLength(1);
});

it.each(["REJECTED", "DRAFT"])("requires a separate-bill check after a lost reply even when the claim is now %s", async status => {
  const f = await mount(vi.fn().mockImplementationOnce(() => json({}, 502)).mockImplementation(ok), "en");
  await f.kind("expense");
  await f.fill("140");
  await f.submit();
  const row = { id: receipt, kind: "expense", date: day, amount_satang: 14000, status,
    claim_no: "EXP-RETURN", vendor: "Earlier shop", document_no: "A-140" };
  f.read.mockImplementation(() => json({ requests: [row], expense_reviews: [] }));
  const otherForm = ["ess", "me", "chat", "synthetic-expense"];
  f.client.setQueryData(otherForm, { requests: [] });
  await f.click("ess-expense-recheck");
  expect(f.client.getQueryState(otherForm)?.isInvalidated).toBe(true);
  expect(f.tag("FORM").textContent).toMatch(/EXP-RETURN.*Earlier shop.*A-140/);
  expect(elements(f.tag("FORM")).some(el => el.tagName === "A")).toBe(false);
  expect(f.container.textContent).toContain("Open claim");
  await f.type("quantity", "150");
  await f.type("quantity", "140");
  await f.submit();
  expect(f.posts).toHaveLength(1);
  if (status === "DRAFT") await f.type("receipt_ref", receipt);
  await fire(f.input("separate_bill"), "onChange", { target: { checked: true } });
  await f.submit();
  expect(f.posts[1]).toEqual({ kind: "expense", date: day, amount_satang: 14000, ...(status === "DRAFT" && { receipt_ref: receipt }) });
});

it.each(["manual", "chat"])("protects a cached %s expense draft during a refresh and after a failed read", async location => {
  const f = location === "chat" ? await chatTask("expense") : await mount(ok, "en");
  if ("kind" in f) await f.kind("expense");
  await f.fill("140");
  const read = delayed();
  f.read.mockImplementationOnce(() => read.result);
  await act(async () => { void f.client.invalidateQueries({ queryKey: ["ess", "me"] }); });
  await settle();
  const send = () => elements(f.container).find(el => el.tagName === "BUTTON" && el.textContent === "Submit request")!;
  expect(send().hasAttribute("disabled")).toBe(true);
  await f.submit();
  expect(f.posts).toHaveLength(0);
  await read.finish(json({}, 503));
  expect(send().hasAttribute("disabled")).toBe(true);
  await f.submit();
  expect(f.posts).toHaveLength(0);
  await f.click(elements(f.container).find(el => el.tagName === "BUTTON" && el.textContent === "Refresh requests")!);
  expect(f.posts).toHaveLength(0);
  await f.submit();
  expect(f.posts).toEqual([{ kind: "expense", date: day, amount_satang: 14000 }]);
});

it.each([["leave", "en"], ["ot", "en"], ["expense", "en"], ["leave", "th"], ["ot", "th"], ["expense", "th"]])(
  "shows the missing approver guidance for a refused %s in %s", async (kind, locale) => {
  const f = await mount(() => refused("private", "approver_not_assigned"), locale);
  await f.kind(kind);
  await f.fill("1");
  await f.submit();
  expect(f.alert()).toMatch(locale === "en" ? /no approver.*HR/i : /ไม่มีผู้อนุมัติ.*ฝ่ายบุคคล/);
  expect(f.alert()).not.toContain("private");
});

it.each([["leave", { status: "PENDING" }], ["ot", { id: "new" }], ["ot", { id: "new", status: "PENDING", kind: "leave" }]] as const)(
  "never reports an incomplete or contradictory %s HTTP 200 reply as success", async (kind, reply) => {
    const f = await mount(() => json(reply), "en");
    await f.kind(kind);
    await f.fill("1");
    await f.submit();
    expect(f.status()).toBe("");
    expect(f.alert()).toContain("Submission unconfirmed");
    await f.submit();
    expect(f.posts).toHaveLength(1);
  });
