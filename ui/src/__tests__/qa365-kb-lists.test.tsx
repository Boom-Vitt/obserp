import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import { AuthContext, useAuthSession } from "../components/AuthGate";
import KbManagePage from "../routes/kb-manage";
import { type FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const at = "2026-09-21T07:12:00Z";
const published = Array.from({ length: 100 }, (_, i) => ({
  id: `hidden-id-${i}`, status: "published", title: `Handbook ${i}`, confidentiality: "internal",
  audience_everyone: false, tags: ["hidden-tag"], category: "hidden-category", updated_at: at,
  review_note: i === 99 ? "ทบทวนเดือนหน้า" : null, audience_roles: ["hidden-role"],
}));
const articles = [
  ...published, { ...published[0], id: "draft", status: "draft", title: "First draft", audience_everyone: true },
  { ...published[0], id: "pending", status: "in_review", title: "Pending approval" },
  { ...published[0], id: "old", status: "archived", title: "Removed guide" },
];
const publishing = Array.from({ length: 100 }, (_, i) => ({
  at, action: i === 0 ? "send_back" : "publish", actor_name: i === 0 ? "" : "Reviewer",
  title: i === 0 ? null : `Policy ${i}`, confidentiality: "confidential",
  reason: i === 99 ? "ปรับถ้อยคำ" : null, article_id: "hidden-article", actor_id: "hidden-actor",
}));
const asks = Array.from({ length: 100 }, (_, i) => ({
  at, asker: "a9b0c1d2e3f4", question: i === 0 ? "[REDACTED]" : `Question ${i}`, refused: i === 0,
  cited_article_ids: i === 1 ? [] : ["hidden-citation"], answer: "hidden-answer",
}));

function value(el: FakeElement) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, { value: string }>)[key].value;
}

async function mount(permissions: string[], en = false, respond?: (path: string) => Response | Promise<Response>,
  options: { write?: (path: string, init: RequestInit) => Response | Promise<Response>; page?: React.ReactNode } = {}) {
  const ui = await mountAiPage(options.page ?? <KbManagePage />, (url, init) => {
    const path = url.replace("/api/v2/kb/manage/", "");
    if (init?.method === "POST" && options.write) return options.write(path, init);
    if (init?.method && init.method !== "GET") throw new Error("Unexpected write");
    if (path === "context") return json({ permissions, departments: [] });
    if (path.endsWith("/history")) return json([{ version: 1, action: "create", created_at: at, reason: "hidden-history" }]);
    if (respond) return respond(path);
    if (path === "articles") return json({ articles });
    if (path === "audit") return json({ publishing, asks });
    throw new Error("Unexpected request " + url);
  }, () => { if (en) localStorage.setItem("obserp:locale", "en"); });
  const filter = (name: string) => {
    const nodes = elements(ui.get(`kb-${name}-filter`));
    const input = nodes.find(el => el.nodeName === "INPUT")!;
    const count = nodes.find(el => el.getAttribute("role") === "status")!;
    const label = nodes.find(el => el.nodeName === "LABEL")!;
    expect(input).toHaveProperty("type", "search");
    expect(input.getAttribute("autoComplete") ?? input.getAttribute("autocomplete")).toBe("off");
    expect(input.getAttribute("id")).toBeTruthy();
    expect(count.getAttribute("id")).toBeTruthy();
    expect(label.getAttribute("for")).toBe(input.getAttribute("id"));
    expect(input.getAttribute("aria-describedby")).toBe(count.getAttribute("id"));
    return {
      input, label, count,
      search: (value: string) => fire(input, "onChange", { target: { value } }),
      clear: () => ui.click(elements(ui.get(`kb-${name}-filter`)).find(el => el.nodeName === "BUTTON")!),
    };
  };
  const titles = () => elements(ui.get("kb-list")).filter(el => el.getAttribute("class") === "kb-item-title");
  const reason = () => value(ui.get("kb-reason"));
  const typeReason = (text: string) => fire(ui.get("kb-reason"), "onChange", { target: { value: text } });
  const replace = async (key: "context" | "articles", data: unknown) => {
    await act(async () => { ui.client.setQueryData(["kb", "manage", key], data); });
    await settle();
  };
  return { ...ui, filter, titles, reason, typeReason, replace };
}

it("filters only the loaded published summaries in Thai, counts matches and clears without requests or storage", async () => {
  const ui = await mount(["kb:publish"]);
  expect(ui.find("kb-tab-audit")).toBeNull();
  await ui.click("kb-tab-published");
  const memory = [...ui.memory];
  const f = ui.filter("articles");
  expect(f.label.textContent).toContain("เผยแพร่แล้ว");
  expect(f.count.textContent).toContain("100 จาก 100");
  await f.search("  HANDBOOK 99 ");
  expect(ui.titles()).toHaveLength(1);
  expect(f.count.textContent).toContain("1 จาก 100");
  await f.search("ทบทวน");
  expect(ui.titles()[0].textContent).toContain("Handbook 99");
  await f.search("ภายใน");
  expect(ui.titles()).toHaveLength(100);
  for (const hidden of ["hidden-", "First draft", "Pending approval", "Removed guide", "internal", at]) {
    await f.search(hidden);
    expect(f.count.textContent).toMatch(/ไม่พบ.*0 จาก 100/);
    expect(ui.titles()).toHaveLength(0);
  }
  await f.clear();
  expect(document.activeElement).toBe(f.input);
  expect(ui.titles()).toHaveLength(100);
  expect([...ui.memory]).toEqual(memory);
  expect(ui.fetcher).toHaveBeenCalledTimes(2);
});

it("discloses real details, keeps a matching selection, drops hidden selections and protects archive", async () => {
  const ui = await mount(["kb:author", "kb:publish"], true);
  const [first] = ui.titles();
  expect(first.getAttribute("aria-expanded")).toBe("false");
  expect(first.textContent).toContain("Show details");
  await ui.click(first);
  expect(first.getAttribute("aria-expanded")).toBe("true");
  expect(first.textContent).toContain("Hide details");
  expect(ui.get("kb-history")).toBeTruthy();
  await ui.click(first);
  expect(first.getAttribute("aria-expanded")).toBe("false");
  expect(ui.find("kb-history")).toBeNull();
  await ui.click(first);
  const beforeFilter = ui.fetcher.mock.calls.length;
  await ui.click("kb-archive");
  expect(ui.get("kb-confirm").textContent).toContain("First draft");
  await ui.click("kb-stay");
  const f = ui.filter("articles");
  await f.search("everyone");
  expect(f.count.textContent).toContain("1 of 2");
  expect(ui.get("kb-submit")).toBeTruthy();
  await f.search("hidden-history");
  expect(f.count.textContent).toContain("No matches");
  expect(ui.find("kb-history")).toBeNull();
  await f.clear();
  expect(ui.titles()[0].getAttribute("aria-expanded")).toBe("false");
  expect(ui.fetcher).toHaveBeenCalledTimes(beforeFilter);
  await ui.click(ui.titles()[1]);
  await f.search("pending");
  await ui.click("kb-tab-review");
  expect(ui.filter("articles").count.textContent).toContain("1 of 1");
  expect(ui.find("kb-history")).toBeNull();
  await ui.click("kb-tab-mine");
  expect(ui.titles()).toHaveLength(2);
  expect(ui.titles()[1].getAttribute("aria-expanded")).toBe("false");
  expect(ui.fetcher).toHaveBeenCalledTimes(beforeFilter + 1);
});

it("marks the audit read-only, jumps to redacted questions and shows legible dates and reasons", async () => {
  const ui = await mount(["kb:audit"]);
  const audit = ui.get("kb-audit");
  expect(audit.textContent).toContain("อ่านอย่างเดียว");
  expect(audit.textContent).toContain("บทความลับ (ไม่แสดงหัวข้อ)");
  expect(audit.textContent).toContain("เหตุผล: ปรับถ้อยคำ");
  expect(audit.textContent).toContain("ไม่พบคำตอบ");
  expect(audit.textContent).toContain("อ้างอิง 0 บทความ");
  expect(audit.textContent).toContain("อ้างอิง 1 บทความ");
  const nodes = elements(audit);
  const date = nodes.find(el => el.nodeName === "TIME")!;
  expect(date.textContent).toBe(new Date(at).toLocaleString("th-TH"));
  expect(nodes.some(el => el.getAttribute("class") === "kb-note" || el.hasAttribute("aria-expanded"))).toBe(false);
  const jump = nodes.find(el => el.nodeName === "BUTTON" && el.textContent.includes("ไปที่คำถาม"))!;
  await ui.click(jump);
  const heading = nodes.find(el => el.nodeName === "H2" && el.textContent.includes("ปิดบังข้อมูลแล้ว"))!;
  expect(heading.getAttribute("tabindex")).toBe("-1");
  expect(document.activeElement).toBe(heading);
  expect(ui.fetcher).toHaveBeenCalledTimes(2);
});

it("filters publication and AI summaries independently without indexing hidden answers, codes or identifiers", async () => {
  const ui = await mount(["kb:audit"], true);
  const audit = ui.get("kb-audit");
  const p = ui.filter("publishing"), q = ui.filter("questions");
  expect(p.label.textContent).toContain("publication");
  expect(q.label.textContent).toContain("AI questions");
  expect(audit.textContent).toContain("Read-only");
  expect(audit.textContent).not.toContain("hidden-");
  await p.search("ปรับถ้อยคำ");
  expect(p.count.textContent).toContain("1 of 100");
  expect(audit.textContent).toContain("Policy 99");
  await p.search("ปรับถ้อยค\u0e4d\u0e32");
  expect(p.count.textContent).toContain("1 of 100");
  expect(audit.textContent).toContain("ปรับถ้อยคำ");
  await q.search("redacted");
  expect(q.count.textContent).toContain("1 of 100");
  expect(audit.textContent).toContain("No answer found");
  expect(audit.textContent).not.toContain("cited");
  await p.search("title withheld");
  expect(p.count.textContent).toContain("1 of 100");
  expect(audit.textContent).toContain("Confidential");
  await p.search("confidential");
  expect(p.count.textContent).toContain("1 of 100");
  await q.search("1 article cited");
  expect(q.count.textContent).toContain("98 of 100");
  for (const hidden of ["hidden-", "send_back", at]) {
    await p.search(hidden);
    await q.search(hidden);
    expect(p.count.textContent).toMatch(/No matches.*0 of 100/);
    expect(q.count.textContent).toMatch(/No matches.*0 of 100/);
  }
  await p.clear();
  expect(p.count.textContent).toContain("100 of 100");
  expect(q.count.textContent).toContain("0 of 100");
  await q.clear();
  expect(q.count.textContent).toContain("100 of 100");
  expect(ui.fetcher).toHaveBeenCalledTimes(2);
});

it("keeps an empty redacted question distinct from an empty list and ignores any citations on a refusal", async () => {
  const ui = await mount(["kb:audit"], false, () => json({ publishing: [], asks: [{ ...asks[0], question: "" }] }));
  const audit = ui.get("kb-audit");
  expect(ui.filter("publishing").count.textContent).toContain("ไม่มีรายการ");
  const q = ui.filter("questions");
  expect(q.count.textContent).toContain("1 จาก 1");
  expect(audit.textContent).toContain("ไม่พบคำตอบ");
  expect(audit.textContent).not.toContain("อ้างอิง");
  await q.search("อ้างอิง");
  expect(q.count.textContent).toContain("0 จาก 1");
  expect(ui.fetcher).toHaveBeenCalledTimes(2);
});

it("drops the selected audit when its permission disappears and does not silently reopen it", async () => {
  const ui = await mount(["kb:author", "kb:audit"]);
  await ui.click("kb-tab-audit");
  expect(ui.get("kb-audit").textContent).toContain("Question 99");
  const changePermissions = async (permissions: string[]) => {
    await act(async () => { ui.client.setQueryData(["kb", "manage", "context"], { permissions }); });
    await settle();
  };
  await changePermissions(["kb:author"]);
  expect(ui.find("kb-tab-audit")).toBeNull();
  expect(ui.find("kb-audit")).toBeNull();
  expect(ui.get("kb-tab-mine").getAttribute("aria-selected")).toBe("true");
  expect(ui.titles()).toHaveLength(2);
  expect(ui.container.textContent).not.toContain("Question 99");
  await changePermissions(["kb:author", "kb:audit"]);
  expect(ui.get("kb-tab-audit").getAttribute("aria-selected")).toBe("false");
  expect(ui.find("kb-audit")).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(3);
});

it.each(["audit", "articles"])("distinguishes loading and empty %s from no matches", async path => {
  let finish!: (response: Response) => void;
  const response = new Promise<Response>(resolve => { finish = resolve; });
  const audit = path === "audit";
  const ui = await mount([audit ? "kb:audit" : "kb:author"], true, () => response);
  expect(ui.container.textContent).toContain("Loading");
  await act(async () => finish(json({ articles: [], asks: [], publishing: [] })));
  await settle();
  const names = audit ? ["questions", "publishing"] : ["articles"];
  for (const name of names) expect(ui.filter(name).count.textContent).toMatch(/No entries.*0 of 0/);
});

it.each(["audit", "articles"])("hides stale %s results on failed refresh and recovers without reopening details", async path => {
  const audit = path === "audit";
  let failed = false;
  const ui = await mount([audit ? "kb:audit" : "kb:author"], true, () =>
    failed ? json({}, 503) : json({ articles, asks, publishing }));
  const refresh = async () => {
    await act(async () => ui.client.refetchQueries({ queryKey: ["kb", "manage", path] }));
    await settle();
  };
  const text = audit ? "Question 99" : "First draft";
  expect(ui.container.textContent).toContain(text);
  const name = audit ? "questions" : "articles";
  await ui.filter(name).search(text);
  if (!audit) await ui.click(ui.titles()[0]);
  failed = true;
  await refresh();
  expect(elements(ui.container).some(el => el.getAttribute("role") === "alert")).toBe(true);
  expect(ui.container.textContent).not.toContain(text);
  expect(ui.find(audit ? "kb-questions-filter" : "kb-articles-filter")).toBeNull();
  failed = false;
  await refresh();
  expect(ui.container.textContent).toContain(text);
  expect(ui.find("kb-history")).toBeNull();
  expect(value(ui.filter(name).input)).toBe("");
});

const pending = { ...published[0], id: "review-a", status: "in_review", title: "คำขอ" };
const other = { ...pending, id: "review-b", title: "Other" };

it("recovers independent send-back reasons after filtering without searching, persisting or posting them", async () => {
  const ui = await mount(["kb:publish"], true, () => json({ articles: [pending, other] }));
  const memory = [...ui.memory];
  await ui.click(ui.titles()[0]);
  await ui.typeReason("Private draft A");
  const f = ui.filter("articles");
  await f.search("Private draft A");
  expect(ui.titles()).toHaveLength(0);
  expect(ui.find("kb-reason")).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(3);
  await f.clear();
  await ui.click(ui.titles()[1]);
  expect(ui.reason()).toBe("");
  await ui.typeReason("Private draft B");
  await ui.click(ui.titles()[0]);
  expect(ui.reason()).toBe("Private draft A");
  expect(ui.get("kb-send-back").textContent).toContain("Send back");
  expect(ui.get("kb-publish").textContent).toBe("Publish");
  expect(ui.get("kb-reason").parentNode?.textContent).toContain("Reason");
  await ui.click(ui.titles()[1]);
  expect(ui.reason()).toBe("Private draft B");
  expect([...ui.memory]).toEqual(memory);
  expect(ui.fetcher.mock.calls.every(([, init]) => !init?.method || init.method === "GET")).toBe(true);
});

it.each([503, 403])("hides failed lists and recovers unpublish text only after a transient failure (%i)", async status => {
  let failed = false;
  const ui = await mount(["kb:publish"], false, () => failed ? json({}, status) : json({ articles: published.slice(0, 2) }));
  await ui.click("kb-tab-published");
  await ui.filter("articles").search("Handbook 0");
  await ui.click(ui.titles()[0]);
  await ui.typeReason("รอแก้ไข");
  for (const fail of [true, false]) {
    failed = fail;
    await act(async () => ui.client.refetchQueries({ queryKey: ["kb", "manage", "articles"] }));
    await settle();
    expect(ui.find("kb-reason")).toBeNull();
    expect(ui.find("kb-history")).toBeNull();
    if (failed) expect(ui.titles()).toHaveLength(0);
  }
  expect(ui.titles()).toHaveLength(2);
  expect(value(ui.filter("articles").input)).toBe("");
  await ui.click(ui.titles()[0]);
  expect(ui.reason()).toBe(status === 503 ? "รอแก้ไข" : "");
  expect(ui.get("kb-unpublish").hasAttribute("disabled")).toBe(status === 403);
});

it("forgets a publisher's search, selection and reason on revocation and restoration", async () => {
  const permissions = ["kb:author", "kb:publish"];
  const ui = await mount(permissions, true);
  await ui.click("kb-tab-review");
  await ui.filter("articles").search("approval");
  await ui.click(ui.titles()[0]);
  await ui.typeReason("publisher only");
  for (const grants of [["kb:author"], permissions]) {
    await ui.replace("context", { permissions: grants, departments: [] });
    expect(ui.get("kb-tab-mine").getAttribute("aria-selected")).toBe("true");
    expect(value(ui.filter("articles").input)).toBe("");
    expect(ui.titles()).toHaveLength(2);
    expect(ui.find("kb-history")).toBeNull();
    expect(ui.find("kb-reason")).toBeNull();
  }
  await ui.click("kb-tab-review");
  await ui.click(ui.titles()[0]);
  expect(ui.reason()).toBe("");
});

it("drops reasons on tab changes, status transitions or removal even when the original row returns", async () => {
  const ui = await mount(["kb:author", "kb:publish"], false, () => json({ articles: [pending] }));
  await ui.click(ui.titles()[0]);
  await ui.typeReason("mine");
  await ui.click("kb-tab-review");
  await ui.click(ui.titles()[0]);
  expect(ui.reason()).toBe("");
  for (const replacement of [{ ...pending, status: "draft" }, { ...pending, id: "another" }]) {
    await ui.typeReason("do not restore");
    await ui.replace("articles", { articles: [replacement] });
    expect(ui.find("kb-reason")).toBeNull();
    if (ui.titles().length) {
      await ui.click(ui.titles()[0]);
      expect(ui.reason()).toBe("");
    }
    await ui.replace("articles", { articles: [pending] });
    await ui.click(ui.titles()[0]);
    expect(ui.reason()).toBe("");
  }
});

it("forgets text when a selected row becomes a draft or the KB authorization context changes in place", async () => {
  const permissions = ["kb:author", "kb:publish"];
  const ui = await mount(permissions, false, () => json({ articles: [pending] }));
  await ui.click(ui.titles()[0]);
  await ui.typeReason("old review");
  await ui.replace("articles", { articles: [{ ...pending, status: "draft" }] });
  expect(ui.find("kb-reason")).toBeNull();
  await ui.replace("articles", { articles: [pending] });
  expect(ui.reason()).toBe("");
  await ui.typeReason("old scope");
  await ui.filter("articles").search("ค\u0e4d\u0e32ขอ");
  expect(ui.titles()[0].textContent).toContain("คำขอ");
  await ui.replace("context", { permissions, departments: [{ id: "other", name: "Other" }] });
  expect(value(ui.filter("articles").input)).toBe("");
  expect(ui.find("kb-history")).toBeNull();
  await ui.click(ui.titles()[0]);
  expect(ui.reason()).toBe("");
});

it("resets the active search and reason for another signed-in identity with identical grants", async () => {
  function SwitchUser() {
    const auth = useAuthSession();
    const [user, setUser] = useState("one");
    return <AuthContext.Provider value={{ ...auth, session: { ...auth.session!, user_id: user } }}>
      <button data-testid="switch" onClick={() => setUser(user === "one" ? "two" : "one")} />
      <KbManagePage />
    </AuthContext.Provider>;
  }
  const ui = await mount(["kb:publish"], false, undefined, { page: <SwitchUser /> });
  await ui.filter("articles").search("approval");
  await ui.click(ui.titles()[0]);
  await ui.typeReason("private");
  for (let i = 0; i < 2; i++) {
    await ui.click("switch");
    expect(value(ui.filter("articles").input)).toBe("");
    expect(ui.find("kb-history")).toBeNull();
    await ui.click(ui.titles()[0]);
    expect(ui.reason()).toBe("");
  }
});

it("posts only the current unpublish reason and discards it on access refusal", async () => {
  const write = vi.fn(() => json({}, 403));
  const ui = await mount(["kb:publish"], true, () => json({ articles: [published[0]] }), { write });
  await ui.click("kb-tab-published");
  await ui.click(ui.titles()[0]);
  await ui.typeReason("withdraw");
  await ui.click("kb-unpublish");
  expect(write).toHaveBeenCalledWith("articles/hidden-id-0/unpublish", expect.objectContaining({ body: '{"reason":"withdraw"}' }));
  expect(ui.reason()).toBe("");
  expect(ui.get("kb-unpublish").textContent).toBe("Unpublish");
  expect(ui.get("kb-unpublish").hasAttribute("disabled")).toBe(true);
});

it("keeps a failed reason for retry, and clears only the submitted row after a late success", async () => {
  let finish!: (response: Response) => void;
  const late = new Promise<Response>(resolve => { finish = resolve; });
  const write = vi.fn().mockReturnValueOnce(json({}, 503)).mockReturnValueOnce(late);
  const ui = await mount(["kb:publish"], false, () => json({ articles: [pending, other] }), { write });
  await ui.click(ui.titles()[1]);
  await ui.typeReason("keep B");
  await ui.click(ui.titles()[0]);
  await ui.typeReason("send A");
  await ui.click("kb-send-back");
  expect(ui.get("kb-error").textContent).toContain("503");
  expect(ui.reason()).toBe("send A");
  await ui.click("kb-send-back");
  expect(ui.get("kb-reason").hasAttribute("disabled")).toBe(true);
  await ui.click(ui.titles()[1]);
  expect(ui.reason()).toBe("keep B");
  await act(async () => finish(json({})));
  await settle();
  expect(write).toHaveBeenCalledTimes(2);
  for (const call of write.mock.calls) {
    expect(call).toEqual(["articles/review-a/send_back", expect.objectContaining({ body: JSON.stringify({ reason: "send A" }) })]);
  }
  expect(ui.titles()[1].getAttribute("aria-expanded")).toBe("true");
  expect(ui.reason()).toBe("keep B");
  await ui.click(ui.titles()[0]);
  expect(ui.reason()).toBe("");
});

it.each([false, true])("explains an admin-only view without requesting any list (English %s)", async en => {
  const ui = await mount(["kb:admin"], en);
  const status = elements(ui.container).find(el => el.getAttribute("role") === "status");
  expect(status?.textContent).toContain(en ? "No tabs" : "ไม่มีแท็บ");
  expect(status?.textContent).toContain(en ? "audit" : "ตรวจสอบ");
  expect(elements(ui.container).some(el => el.getAttribute("role") === "tab" || el.nodeName === "BUTTON")).toBe(false);
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
});
