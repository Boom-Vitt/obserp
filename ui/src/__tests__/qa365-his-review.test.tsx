import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, StrictMode, type ComponentProps } from "react";
import type { Root } from "react-dom/client";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { sampleMessages } from "../components/hospital/fixtures";
import { TieOutPanel, type IngestLogEntry } from "../components/hospital/TieOutPanel";
import type { EntitySummary, TieOutReport } from "../lib/hospitalApi";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, FakeElement, fire } from "./fakeDom";

const day = "2026-01-02";
const empty: TieOutReport = {
  hospital_id: "TEST", business_date: day, messages_posted: 0, duplicates_ignored: 0, messages_rejected: 0,
  his_net_satang: 0, erp_gl_satang: 0, diff_satang: 0, tied: true, by_payer: [],
};
const entity: EntitySummary = {
  id: "VIEW", name_en: "Example group", name_th: "กลุ่มตัวอย่าง", kind: "GROUP", tie_out: empty,
  revenue_satang: 0, exempt_revenue_satang: 0, vatable_revenue_satang: 0, output_vat_satang: 0,
  receivable_satang: 0, payer_mix: [],
};
const result: IngestLogEntry = {
  seq: 1, source: "live",
  data: {
    status: "posted", hospital_id: "TEST", sending_app: "FAKE", msg_control_id: "ID-1", business_date: day,
    entry_ref: "REF-1", posted_satang: 123, tie_out: { ...empty, messages_posted: 1 },
  },
};
const session = { authenticated: true, role: "member", permissions: ["hospital_finance:access", "hospital_finance:create"] };
const key = ["hospital", "overview"];
const samples = sampleMessages("synthetic seed", day);
const send = vi.fn(async (_reader: () => string | null): Promise<"refused" | undefined> => undefined);
let doc: FakeDocument;
let root: Root;
let cache: QueryClient;
let createRoot: typeof import("react-dom/client").createRoot;

beforeAll(async () => {
  doc = new FakeDocument();
  doc.defaultView = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {} });
  vi.stubGlobal("window", doc.defaultView);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", vi.fn());
  ({ createRoot } = await import("react-dom/client"));
});
beforeEach(() => {
  cache = new QueryClient();
  cache.setQueryData(key, { source: "live", data: { demo: true } });
  send.mockClear();
  root = createRoot(doc.body as unknown as HTMLElement);
});
afterEach(async () => {
  await act(async () => root.unmount());
  cache.clear();
  expect(fetch).not.toHaveBeenCalled();
});
afterAll(() => vi.unstubAllGlobals());

async function render(props: Partial<ComponentProps<typeof TieOutPanel>> = {}, auth = session, strict = false) {
  const panel = (
    <QueryClientProvider client={cache}>
      <AuthContext.Provider value={{ status: "authenticated", ready: true, session: auth, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
        <I18nProvider>
          <TieOutPanel entity={entity} entities={[]} asOf={day} samples={samples} loadedSample={() => samples}
            log={[]} isPending={false} error={null} onIngest={send} {...props} />
        </I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>
  );
  await act(async () => root.render(strict ? <StrictMode>{panel}</StrictMode> : panel));
}
const get = (id: string) => byTestId(doc.body, "hl7-" + id);
const click = (id: string) => fire(get(id)!, "onClick");
const change = (value: string, id = "message") => fire(get(id)!, "onChange", { target: { value } });
const editor = () => (get("message") as unknown as HTMLTextAreaElement).value;
function reviewHandler(id: "confirm" | "cancel") {
  const button = get(id)!;
  const prop = Object.keys(button).find((k) => k.startsWith("__reactProps$"))!;
  return (button as unknown as Record<string, { onClick: () => void }>)[prop].onClick;
}
const confirmHandler = () => reviewHandler("confirm");
function elements(node: FakeElement, tag: string): FakeElement[] {
  return node.childNodes.flatMap((child): FakeElement[] => child instanceof FakeElement
    ? [...(child.tagName === tag ? [child] : []), ...elements(child, tag)] : []);
}
const heading = () => elements(doc.body, "H2").find((el) => el.getAttribute("id") === "hx-sim-h")!;
const notice = () => get("notice")?.textContent ?? "";

describe.each(["th", "en"])("HIS review in %s", (locale) => {
  const th = locale === "th";
  beforeEach(() => {
    Object.assign(window, { localStorage: { getItem: (k: string) => k === "obserp:locale" ? locale : null } });
  });

  const expired = th ? "ไม่ได้ส่งข้อความครั้งนี้ กรุณาตรวจทานอีกครั้งก่อนส่ง" : "Message not sent this time. Review it again before sending.";
  const cleared = th ? "ล้างการแก้ไขข้อความแล้ว" : "Message edits were cleared.";

  it.each(["send", "replay", "round trip"])("explains a stale %s even without an overview render", async (action) => {
    await render();
    await change("synthetic edit");
    const replay = action === "replay";
    if (replay) {
      await click("send");
      await click("confirm");
    }
    await click(replay ? "replay" : "send");
    const stale = confirmHandler();
    const staleCancel = reviewHandler("cancel");
    get("confirm")!.focus();
    const same = cache.getQueryData(key);
    if (action === "round trip") cache.setQueryData(key, { source: "demo" });
    cache.setQueryData(key, same);
    await act(async () => { stale(); stale(); });
    expect(send).toHaveBeenCalledTimes(replay ? 1 : 0);
    expect(get("review")).toBeNull();
    expect(notice()).toBe(expired);
    expect(get("notice")!.getAttribute("role")).toBe("status");
    expect(doc.activeElement === heading()).toBe(true);
    expect(editor()).toBe("synthetic edit");
    expect(get("log")!.textContent).toBe("");
    await click(replay ? "replay" : "send");
    expect(notice()).toBe("");
    await act(async () => { stale(); staleCancel(); });
    expect(doc.activeElement === get("review")).toBe(true);
    const fresh = confirmHandler();
    await act(async () => { fresh(); fresh(); });
    expect(send).toHaveBeenCalledTimes(replay ? 2 : 1);
    expect(doc.activeElement === heading()).toBe(true);
    expect(notice()).toBe("");
  });

  it.each(["refresh", "pending", "date"])("returns focus when %s cancels a review", async (kind) => {
    await render();
    await click("send");
    const stale = confirmHandler();
    get("confirm")!.focus();
    if (kind === "refresh") cache.setQueryData(key, cache.getQueryData(key));
    await render(kind === "date" ? { asOf: "2026-01-03" } : { isPending: kind === "pending" });
    expect(get("review")).toBeNull();
    expect(doc.activeElement === heading()).toBe(true);
    expect(heading().getAttribute("tabindex")).toBe("-1");
    expect(notice()).toBe(expired);
    await change("new edit");
    expect(notice()).toBe("");
    await act(async () => stale());
    expect(send).not.toHaveBeenCalled();
  });

  it.each(["access", "session", "source", "entity"])("clears edits privately on %s reset", async (kind) => {
    await render();
    await change("synthetic edit");
    await click("send");
    await click("confirm");
    const reader = send.mock.calls[0][0];
    await click("replay");
    const stale = confirmHandler();
    get("cancel")!.focus();
    if (kind === "source") cache.setQueryData(key, { source: "demo" });
    if (kind === "entity") await render({ entity: { ...entity, id: "NEXT" } });
    else if (kind === "access") await render({ onIngest: undefined });
    else await render({}, kind === "session" ? { ...session } : session);
    expect(reader()).toBeNull();
    expect(editor()).toBe(samples[0].hl7);
    expect(get("review")).toBeNull();
    expect(notice()).toBe(cleared);
    expect(get("notice")!.getAttribute("role")).toBe("status");
    expect(doc.activeElement === heading()).toBe(true);
    await act(async () => stale());
    expect(send).toHaveBeenCalledTimes(1);
    await change("credit", "sample");
    expect(notice()).toBe("");
  });

  it("only reports an actual edit reset, even on StrictMode mount", async () => {
    await render({}, session, true);
    expect(notice()).toBe("");
    await render({ onIngest: undefined }, session, true);
    expect(notice()).toBe("");
    await change("synthetic edit");
    get("message")!.focus();
    await render({}, session, true);
    expect(notice()).toBe(cleared);
    expect(doc.activeElement === get("message")).toBe(true);
    await render({ onIngest: undefined }, session, true);
    expect(notice()).toBe("");
    expect(editor()).toBe(samples[0].hl7);
  });

  it("drops stale feedback with the old scope and leaves focus outside the review alone", async () => {
    await render();
    await click("send");
    get("sample")!.focus();
    cache.setQueryData(key, cache.getQueryData(key));
    await click("confirm");
    expect(doc.activeElement === get("sample")).toBe(true);
    expect(notice()).toBe(expired);
    await render({}, { ...session, role: "admin" });
    expect(notice()).toBe("");
    expect(doc.activeElement === get("sample")).toBe(true);
    expect(send).not.toHaveBeenCalled();
  });

  it("replaces an expired review notice when access clears an edit", async () => {
    await render();
    await change("synthetic edit");
    await click("send");
    cache.setQueryData(key, cache.getQueryData(key));
    await click("confirm");
    expect(notice()).toBe(expired);
    await render({ onIngest: undefined });
    expect(notice()).toBe(cleared);
    expect(editor()).toBe(samples[0].hl7);
    expect(get("send")).toBeNull();
    expect(send).not.toHaveBeenCalled();
  });

  it("shows journal lines without an empty reference or separator and keeps a real fallback", async () => {
    const lines = [{ account: "A", account_name: "Example", debit_satang: 0, credit_satang: 0 }];
    const label = th ? "สมุดรายวัน" : "Journal";
    const view = th ? "ดูรายการ" : "View lines";
    for (const ref of [undefined, "", "   "]) {
      const journal = { date: day, total_satang: 0, lines, entry_ref: ref };
      // The response can omit the field at runtime even though the wire type requires it.
      const data = { ...result.data, journal, entry_ref: ref } as IngestLogEntry["data"];
      await render({ log: [{ ...result, data }] });
      expect(elements(get("log")!, "SUMMARY")[0].textContent).toBe(th ? "ดูรายการสมุดรายวัน" : "View journal lines");
      await render({ log: [{ ...result, data: { ...data, entry_ref: "REF-1" } }] });
      expect(elements(get("log")!, "SUMMARY")[0].textContent).toBe(`${label} REF-1 · ${view}`);
      await render({ log: [{ ...result, data: { ...data, journal: undefined } }] });
      expect(get("log")!.textContent).not.toContain(label);
    }
  });

  it("distinguishes no posts from balanced activity, preserving warnings even without posts", async () => {
    const status = async (patch: Partial<TieOutReport>) => {
      await render({ entity: { ...entity, tie_out: { ...empty, ...patch } } });
      return elements(doc.body, "SPAN").find((el) => el.getAttribute("class")?.startsWith("hx-status"))!;
    };
    const none = await status({});
    expect(none.textContent).toContain(th ? "ยังไม่มีข้อความ HIS ที่ลงบัญชี" : "No HIS messages posted");
    expect(none.getAttribute("class")).toContain("is-info");
    for (const patch of [{ messages_posted: 2 }, { his_net_satang: 123, erp_gl_satang: 123 }]) {
      expect((await status(patch)).textContent).toContain(th ? "ตรงกับ GL พอดี" : "agree exactly");
    }
    for (const patch of [{ tied: false }, { diff_satang: 1 }, { erp_gl_satang: 1 }]) {
      expect((await status(patch)).getAttribute("class")).toContain("is-crit");
    }
    const offset = await status({ by_payer: [
      { payer_type: "SSO", his_satang: 1, gl_satang: 0, diff_satang: 1 },
      { payer_type: "SELF_PAY", his_satang: -1, gl_satang: 0, diff_satang: -1 },
    ] });
    expect(offset.getAttribute("class")).toContain("is-crit");
  });

  it("reviews the server and current view without copying the draft, cancels to the editor and confirms once", async () => {
    await render();
    await change("synthetic edit");
    await click("send");
    expect(send).not.toHaveBeenCalled();
    const review = get("review")!;
    expect(doc.activeElement === review).toBe(true);
    expect(review.getAttribute("tabindex")).toBe("-1");
    expect(review.getAttribute("aria-labelledby")).toBe(elements(review, "H3")[0].getAttribute("id"));
    expect(review.textContent).toContain(th ? "เซิร์ฟเวอร์ ERP" : "ERP server");
    expect(review.textContent).toContain(th ? "กลุ่มตัวอย่าง" : "Example group");
    expect(review.textContent).toContain(th ? "อาจลงบัญชี" : "may post");
    expect(review.textContent).not.toMatch(/synthetic|฿/);
    const cancelled = confirmHandler();
    await click("cancel");
    expect(doc.activeElement === get("message")).toBe(true);
    expect((get("message")!.parentNode as unknown as HTMLDetailsElement).open).toBe(true);
    expect(editor()).toBe("synthetic edit");
    await click("send");
    await act(async () => cancelled());
    expect(send).not.toHaveBeenCalled();
    const confirm = confirmHandler();
    await act(async () => { confirm(); confirm(); });
    expect(send).toHaveBeenCalledTimes(1);
    expect(send.mock.calls[0][0]()).toBe("synthetic edit");
    expect(get("log")!.textContent).toBe("");
    await click("replay");
    expect(send).toHaveBeenCalledTimes(1);
    expect(get("review")!.textContent).toContain(th ? "ส่งซ้ำ" : "Resend");
    await click("cancel");
    expect(send).toHaveBeenCalledTimes(1);
    await click("replay");
    await click("confirm");
    expect(send).toHaveBeenCalledTimes(2);
    expect(send.mock.calls[1][0]()).toBe("synthetic edit");
    await render({ log: [{ ...result, data: { ...result.data, status: "duplicate_ignored", posted_satang: 0 } }] });
    expect(get("log")!.textContent).toContain(th ? "ข้อความซ้ำ ไม่ลงบัญชี" : "Duplicate, nothing posted");
    expect(get("log")!.textContent).toContain("REF-1");
  });

  it("names the browser demo destination from the current overview, even with a server log", async () => {
    cache.setQueryData(key, { source: "demo" });
    await render({ log: [result] });
    await click("send");
    expect(send).not.toHaveBeenCalled();
    expect(get("review")!.textContent).toContain(th ? "สาธิตในเบราว์เซอร์" : "browser demo");
    await click("confirm");
    expect(send).toHaveBeenCalledTimes(1);
  });

  it("provides keyboard inspection of returned journal lines, with full labels and values", async () => {
    const account = "Z".repeat(54);
    const name = "SuppliedName".repeat(20);
    const center = "CENTER".repeat(16);
    const journal = { entry_ref: "JE-2", date: day, total_satang: 123, lines: [
      { account, account_name: name, cost_center: center, debit_satang: 123, credit_satang: 0 },
      { account: "OTHER", account_name: "Provided", debit_satang: 0, credit_satang: 123 },
    ] };
    await render({ log: [{ ...result, data: { ...result.data, journal } }] });
    const log = get("log")!;
    const summary = elements(log, "SUMMARY")[0];
    expect(summary?.textContent).toContain("JE-2");
    expect(summary.textContent).toContain(th ? "สมุดรายวัน" : "Journal");
    const region = elements(log, "DIV").find((el) => el.getAttribute("role") === "region")!;
    expect(summary.getAttribute("id")).toBeTruthy();
    expect(region.getAttribute("tabindex")).toBe("0");
    expect(region.getAttribute("aria-labelledby")).toBe(summary.getAttribute("id"));
    region.focus();
    expect(doc.activeElement === region).toBe(true);
    expect(elements(region, "TH").filter((el) => el.getAttribute("scope") === "col").map((el) => el.textContent))
      .toEqual(th ? ["รหัสบัญชี", "ชื่อบัญชี", "เดบิต (บาท)", "เครดิต (บาท)"] : ["Account code", "Account name", "Debit (THB)", "Credit (THB)"]);
    expect(elements(region, "TH").some((el) => el.textContent === account)).toBe(true);
    expect(elements(region, "TD").map((el) => el.textContent)).toEqual([name + center, "฿1.23", "", "Provided", "", "฿1.23"]);
  });
});

it("keeps focus on the mounted heading through a pending submit and leaves other controls alone", async () => {
  await render();
  await click("send");
  get("confirm")!.focus();
  await click("confirm");
  await render({ isPending: true });
  expect(get("send")!.hasAttribute("disabled")).toBe(true);
  expect(doc.activeElement === heading()).toBe(true);
  expect(notice()).toBe("");
  await render();
  await click("replay");
  get("sample")!.focus();
  await click("confirm");
  expect(doc.activeElement === get("sample")).toBe(true);
  await click("send");
  get("message")!.focus();
  await change("new edit");
  expect(doc.activeElement === get("message")).toBe(true);
  expect(notice()).toBe("");
  expect(send).toHaveBeenCalledTimes(2);
});

it("never moves focus from another view or back to a panel being unmounted", async () => {
  await render();
  await click("send");
  const other = doc.createElement("button");
  doc.body.appendChild(other);
  other.focus();
  await render({ isPending: true });
  expect(doc.activeElement === other).toBe(true);
  doc.body.removeChild(other);
  await render();
  await click("send");
  const focus = vi.spyOn(heading(), "focus");
  const stale = confirmHandler();
  await act(async () => root.render(null));
  await act(async () => stale());
  expect(focus).not.toHaveBeenCalled();
  expect(send).not.toHaveBeenCalled();
});

it.each(["edit", "sample", "entity", "role", "permission", "pending", "source", "round trip", "cleared", "remount"])(
  "revokes stale confirmation on %s", async (kind) => {
    await render();
    await change("synthetic edit");
    await click("send");
    expect(send).not.toHaveBeenCalled();
    const stale = confirmHandler();
    if (kind === "edit") { await change("changed"); await change("synthetic edit"); }
    if (kind === "sample") await change("credit", "sample");
    if (kind === "entity") await render({ entity: { ...entity, id: "OTHER" } });
    if (kind === "role") await render({}, { ...session, role: "admin" });
    if (kind === "permission") {
      await render({ onIngest: undefined });
      expect(get("send")).toBeNull();
      expect(get("replay")).toBeNull();
    }
    if (kind === "pending") await render({ isPending: true });
    if (kind === "remount") await act(async () => root.render(null));
    // The cache can change before the page sees a new source.
    if (kind === "source") cache.setQueryData(key, { source: "demo" });
    if (kind === "round trip") {
      cache.setQueryData(key, { source: "demo" });
      cache.setQueryData(key, { source: "live" });
    }
    if (kind === "cleared") cache.setQueryData(key, null);
    await act(async () => stale());
    expect(get("review")).toBeNull();
    await render();
    await act(async () => stale());
    expect(send).not.toHaveBeenCalled();
  },
);

it("cannot start a review with a missing destination, empty editor or active request", async () => {
  cache.setQueryData(key, null);
  await render();
  await click("send");
  expect(get("review")).toBeNull();
  cache.setQueryData(key, { source: "live" });
  await render({ isPending: true });
  await click("send");
  expect(get("review")).toBeNull();
  await render();
  await change("  ");
  await click("send");
  expect(get("review")).toBeNull();
  expect(send).not.toHaveBeenCalled();
});

it("revokes a waiting reader on permission loss and clears the matching refused draft", async () => {
  await render();
  await change("first edit");
  await click("send");
  await click("confirm");
  const read = send.mock.calls[0][0];
  await render({ onIngest: undefined });
  expect(read()).toBeNull();
  await render();
  await change("another edit");
  send.mockResolvedValueOnce("refused");
  await click("send");
  await click("confirm");
  expect(send).toHaveBeenCalledTimes(2);
  expect(editor()).toBe(samples[0].hl7);
  expect(send.mock.calls[1][0]()).toBeNull();
  expect(get("replay")!.hasAttribute("disabled")).toBe(true);
});
