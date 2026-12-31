import { act } from "react";
import { expect, it, vi } from "vitest";
import KbManagePage from "../routes/kb-manage";
import { fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../components/ai/VoiceToKbButton", async original => ({
  ...await original<typeof import("../components/ai/VoiceToKbButton")>(),
  VoiceToKbButton: ({ onTranscript }: { onTranscript: (s: string) => void }) =>
    <button type="button" data-testid="voice-to-kb-btn" onClick={() => onTranscript("**เสียง**")}>Dictate</button>,
}));

const api = "/api/v2/kb/manage/articles";
const context = {
  permissions: ["kb:author"],
  departments: [{ id: "ops", name: "Operations" }, { id: "sales", name: "Sales" }],
  audience: {
    departments: [{ id: "lab", name: "Laboratory" }], branches: [{ code: "N", name: "North" }],
    roles: ["admin", "member"], reviewers: [{ id: "private-reviewer", name: "Private Reviewer" }],
  },
};
const general = {
  title: "Guide", body: "**Draft**", category: "", tags: [], department_id: "ops", confidentiality: "general",
  audience_everyone: true, audience_roles: [], audience_department_ids: [], audience_branch_codes: [],
};
const scoped = {
  ...general, department_id: "private-owner", confidentiality: "confidential", audience_everyone: false,
  audience_roles: ["private-role", "admin"], audience_department_ids: ["private-dept", "lab"],
  audience_branch_codes: ["N", "private-branch"],
};
const articles = [
  { ...scoped, id: "first", status: "draft", version: 1 },
  { ...general, id: "second", status: "draft", version: 1, body: "Second body" },
];
const toggle = "kb-preview-toggle";
const preview = "kb-preview";
const review = "kb-draft-summary";

async function mount(options: { th?: boolean; ctx?: object; readFirst?: () => Promise<Response> } = {}) {
  const write = vi.fn((_url: string, _init: RequestInit) => json({ id: "saved" }));
  const ui = await mountAiPage(<KbManagePage />, (url, init) => {
    if (init?.method && init.method !== "GET") return write(url, init);
    if (url.endsWith("/context")) return json(options.ctx ?? context);
    if (url === api) return json({ articles });
    if (url.endsWith("/history")) return json([]);
    if (url === api + "/first" && options.readFirst) return options.readFirst();
    const a = articles.find(a => url === api + "/" + a.id);
    if (a) return json(a);
    throw new Error("Unexpected request " + url);
  }, () => localStorage.setItem("obserp:locale", options.th ? "th" : "en"));
  const select = (i: number) => ui.click(elements(ui.get("kb-list")).filter(el => el.getAttribute("class") === "kb-item-title")[i]);
  const edit = async (i: number) => { await select(i); await ui.click("kb-edit"); };
  const change = (id: string, value: string) => fire(ui.get("kb-" + id), "onChange", { target: { value } });
  const check = (id: string, checked: boolean) => fire(ui.get("kb-" + id), "onChange", { target: { checked } });
  const cancel = () => ui.click(elements(ui.get("kb-editor")).find(el =>
    el.nodeName === "BUTTON" && el.textContent === (options.th ? "ยกเลิก" : "Cancel"))!);
  const saved = (path: string, method: string, payload: object) => {
    expect(write).toHaveBeenCalledTimes(1);
    expect(write).toHaveBeenCalledWith(api + path, expect.objectContaining({ method }));
    expect(JSON.parse(String(write.mock.calls[0][1].body))).toEqual(payload);
  };
  const expectAudience = (value: string) => {
    const label = options.th ? "กลุ่มผู้อ่านที่ต้องการ" : "Intended audience";
    const lines = elements(ui.get(review)).map(el => el.textContent).filter(text => text.startsWith(label));
    expect(lines).toEqual([`${label} · ${value}`]);
  };
  return { ...ui, write, select, edit, change, check, cancel, saved, expectAudience };
}

it("offers a keyboard-accessible, labelled local preview without dirtying a blank editor", async () => {
  const ui = await mount();
  await ui.click("kb-new");
  const button = ui.get(toggle);
  const calls = ui.fetcher.mock.calls.length;
  expect(button.nodeName).toBe("BUTTON");
  expect(button.getAttribute("type")).toBe("button");
  expect(button.getAttribute("aria-expanded")).toBe("false");
  expect(button.textContent).toMatch(/show Markdown preview/i);
  expect(ui.get("kb-editor").textContent).toContain("**bold**");
  expect(ui.find(preview)).toBeNull();
  button.focus();
  // The DOM shim has no native key dispatch. Keyboard activation delivers a click with detail 0.
  await fire(button, "onClick", { detail: 0 });
  expect(document.activeElement).toBe(button);
  expect(button.getAttribute("aria-expanded")).toBe("true");
  expect(button.getAttribute("aria-controls")).toBe(ui.get(preview).getAttribute("id"));
  expect(ui.get(preview).getAttribute("aria-label")).toBe("Markdown preview");
  expect(ui.get(preview).textContent).toMatch(/enter.*body/i);
  expect(button.textContent).toMatch(/hide/i);
  await ui.click(toggle);
  expect(ui.find(preview)).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(calls);
  await ui.cancel();
  expect(ui.find("kb-confirm")).toBeNull();
  expect(ui.find("kb-editor")).toBeNull();
  expect(ui.write).not.toHaveBeenCalled();
});

it("uses the Thai editor's latest text and transcript, keeps hostile markup inert and preserves discard guards", async () => {
  const ui = await mount({ th: true });
  await ui.click("kb-new");
  const input = ui.get("kb-body"), voice = ui.get("voice-to-kb-btn");
  const calls = ui.fetcher.mock.calls.length;
  const html = "<script>alert(1)</script><img src=x onerror=alert(2)>";
  const body = "# วิธีใช้\n- **เริ่ม**\n\n" + html + "\n[bad](javascript:alert(3))\n![test](https://example.invalid/pixel)";
  await ui.change("body", body);
  expect(ui.get(toggle).textContent).toMatch(/ดูตัวอย่าง.*Markdown/);
  expect(ui.get("kb-editor").textContent).toContain("**ตัวหนา**");
  expect(elements(ui.get("kb-editor")).some(el => el.tagName === "UL")).toBe(false);
  await ui.click(toggle);
  const panel = ui.get(preview);
  expect(panel.getAttribute("aria-label")).toContain("ตัวอย่าง");
  expect(panel.textContent).toContain(html);
  expect(panel.textContent).toContain("[bad](javascript:alert(3))");
  const nodes = elements(panel);
  expect(nodes.some(el => el.tagName === "LI" && el.textContent === "เริ่ม")).toBe(true);
  expect(nodes.some(el => /^(SCRIPT|IFRAME|OBJECT|EMBED|IMG|VIDEO|AUDIO|SVG|SOURCE|STYLE)$/.test(el.tagName))).toBe(false);
  expect(nodes.filter(el => el.tagName === "A").map(el => el.getAttribute("href"))).toEqual(["https://example.invalid/pixel"]);
  await ui.change("body", "เปลี่ยนแล้ว");
  expect(panel.textContent).toBe("เปลี่ยนแล้ว");
  await ui.click("voice-to-kb-btn");
  expect(elements(panel).some(el => el.tagName === "STRONG" && el.textContent === "เสียง")).toBe(true);
  await ui.click(toggle);
  await ui.click(toggle);
  expect(ui.get("kb-body")).toBe(input);
  expect(ui.get("voice-to-kb-btn")).toBe(voice);
  expect(ui.get(preview).textContent).toBe("เปลี่ยนแล้วเสียง");
  expect(ui.fetcher).toHaveBeenCalledTimes(calls);
  expect([...ui.memory.values()].join("")).not.toContain("เปลี่ยนแล้ว");
  await ui.cancel();
  await ui.click("kb-stay");
  expect(ui.get(preview).textContent).toBe("เปลี่ยนแล้วเสียง");
  expect(ui.write).not.toHaveBeenCalled();
  await ui.click("kb-save");
  ui.saved("", "POST", { ...general, title: "**เสียง**", body: "เปลี่ยนแล้ว\n\n**เสียง**" });
});

it("pairs the default owner, confidentiality and intended audience with Save draft, and updates before POST", async () => {
  const ui = await mount();
  await ui.click("kb-new");
  const summary = ui.get(review);
  expect(ui.get("kb-save").getAttribute("aria-describedby")).toBe(summary.getAttribute("id"));
  expect(summary.textContent).toMatch(/Owning department.*Operations.*Confidentiality.*General.*Intended audience.*Everyone in the organization/);
  expect(summary.textContent).toMatch(/department.*does not limit/i);
  expect(summary.textContent).toMatch(/does not publish/i);
  expect(ui.get("kb-audience").textContent).toMatch(/clear.*choose groups/i);
  await ui.change("department", "sales");
  expect(summary.textContent).toContain("Sales");
  expect(summary.textContent).not.toContain("Operations");
  await ui.change("title", general.title);
  await ui.change("body", general.body);
  await ui.click(toggle);
  await ui.click("kb-save");
  ui.saved("", "POST", { ...general, department_id: "sales" });
});

it("keeps invalid submissions blocked and shows only selected audience labels, with any-group guidance", async () => {
  const ui = await mount();
  await ui.edit(1);
  await ui.change("confidentiality", "internal");
  expect(ui.get("kb-audience-missing").textContent).toMatch(/Internal.*group/i);
  for (const everyone of [true, false]) {
    await ui.check("everyone", everyone);
    expect(ui.get("kb-save").hasAttribute("disabled")).toBe(true);
    await fire(ui.get("kb-editor"), "onSubmit", { preventDefault() {} });
    expect(ui.write).not.toHaveBeenCalled();
  }
  expect(ui.get(review).textContent).toMatch(/no group selected/i);
  ui.expectAudience("No group selected");
  expect(ui.get("kb-audience-missing").textContent).toMatch(/select at least one group/i);
  await ui.check("aud-dept-lab", true);
  await ui.check("aud-branch-N", true);
  await ui.check("aud-role-member", true);
  expect(ui.get("kb-audience").textContent).toMatch(/any.*selected group/i);
  expect(ui.get(review).textContent).toMatch(/Internal.*Department.*Laboratory.*Branch.*North.*Role.*Member/);
  expect(ui.get(review).textContent).not.toMatch(/Everyone|Administrator/);
  await ui.click("kb-save");
  ui.saved("/second", "PUT", { ...general, body: "Second body", confidentiality: "internal", audience_everyone: false,
    audience_department_ids: ["lab"], audience_branch_codes: ["N"], audience_roles: ["member"] });
});

it("shows repeated stored selections once without marking them unavailable or changing the PUT", async () => {
  const draft = { ...scoped, audience_roles: ["admin", "member", "admin"],
    audience_department_ids: ["lab", "lab"], audience_branch_codes: ["N", "N"] };
  const ui = await mount({ readFirst: async () => json({ ...articles[0], ...draft }) });
  await ui.edit(0);
  ui.expectAudience("Department · Laboratory, Branch · North (N), Role · Administrator, Role · Member");
  await ui.click("kb-save");
  ui.saved("/first", "PUT", draft);
});

it("does not let a repeated option or the same value in another group mask a missing role", async () => {
  const draft = { ...general, audience_everyone: false, audience_roles: ["admin", "N"] };
  const ctx = { ...context, audience: { ...context.audience, roles: ["admin", "admin"] } };
  const ui = await mount({ ctx, readFirst: async () => json({ ...articles[0], ...draft }) });
  await ui.edit(0);
  ui.expectAudience("Role · Administrator, Some selections are unavailable");
  await ui.click("kb-save");
  ui.saved("/first", "PUT", draft);
});

it.each([true, false])("never exposes hidden ownership or scope and preserves the exact selections through context changes (Thai %s)", async th => {
  const ui = await mount({ th });
  await ui.edit(0);
  const unavailable = th ? "ไม่สามารถแสดงบางกลุ่มที่เลือกได้" : "Some selections are unavailable";
  const visible = th ? "แผนก · Laboratory, สาขา · North (N), บทบาท · ผู้ดูแลระบบ"
    : "Department · Laboratory, Branch · North (N), Role · Administrator";
  ui.expectAudience(`${visible}, ${unavailable}`);
  if (th) expect(ui.get(review).textContent).toMatch(/แผนกเจ้าของ.*ไม่.*ระดับความลับ.*ลับ.*ผู้อ่าน.*Laboratory.*North.*ผู้ดูแลระบบ/);
  expect(ui.get(review).textContent).not.toMatch(/\d|ทุกคน|พนักงาน|Everyone|Member/);
  expect(ui.get("kb-editor").textContent).not.toMatch(/Private|private-/);
  const missing = elements(ui.get("kb-department")).find(el => el.hasAttribute("disabled"));
  expect(missing?.textContent).toContain(th ? "ไม่อยู่ในรายการ" : "Selected department unavailable");
  await ui.check("everyone", true);
  expect(ui.get("kb-audience-missing").textContent).toContain(th ? "ลับ" : "Confidential");
  ui.expectAudience(th ? "ทุกคนในองค์กร" : "Everyone in the organization");
  expect(ui.get(review).textContent).not.toContain("Laboratory");
  await ui.check("everyone", false);
  await act(async () => { ui.client.setQueryData(["kb", "manage", "context"], { permissions: ["kb:author"], departments: [] }); });
  await settle();
  ui.expectAudience(unavailable);
  expect(ui.get(review).textContent).not.toMatch(/ยังไม่ได้เลือกกลุ่ม|No group selected/);
  expect(ui.get(review).textContent).toContain(th ? "การบันทึกร่างยังไม่เผยแพร่บทความ" : "Saving a draft does not publish the article.");
  expect(ui.get("kb-editor").textContent).not.toMatch(/Laboratory|North|ผู้ดูแลระบบ|Administrator|Private|private-|Operations/);
  for (const el of elements(ui.get("kb-editor"))) expect([...el.attrs.values()].join(" ")).not.toContain("private-");
  await ui.click("kb-save");
  ui.saved("/first", "PUT", scoped);
});

it.each([true, false])("explains absent choices and keeps the existing default-department and everyone submission (Thai %s)", async th => {
  const ui = await mount({ th, ctx: { permissions: ["kb:author"] } });
  await ui.click("kb-new");
  expect(ui.get(review).textContent).toMatch(th ? /แผนกเริ่มต้น.*ไม่ทราบชื่อแผนก/ : /default department.*unavailable/i);
  await ui.change("confidentiality", "internal");
  expect(ui.get("kb-audience-missing").textContent).toMatch(th ? /ภายใน.*ไม่มีกลุ่มผู้อ่านให้เลือก/ : /Internal.*no groups.*available/i);
  expect(ui.get("kb-save").hasAttribute("disabled")).toBe(true);
  await ui.change("confidentiality", "general");
  await ui.check("everyone", false);
  ui.expectAudience(th ? "ยังไม่ได้เลือกกลุ่ม" : "No group selected");
  expect(ui.get("kb-audience-missing").textContent).toMatch(th ? /ไม่มีกลุ่มผู้อ่านให้เลือก/ : /no groups.*available/i);
  expect(ui.get("kb-save").hasAttribute("disabled")).toBe(true);
  await ui.check("everyone", true);
  await ui.change("title", general.title);
  await ui.change("body", general.body);
  await ui.click("kb-save");
  const { department_id, ...withoutDepartment } = general;
  ui.saved("", "POST", withoutDepartment);
});

it("reviews everyone without listing or submitting previously scoped groups", async () => {
  const ui = await mount();
  await ui.edit(0);
  await ui.change("department", "ops");
  await ui.change("confidentiality", "general");
  await ui.check("everyone", true);
  expect(ui.get(review).textContent).toMatch(/Operations.*General.*Everyone/);
  expect(ui.get(review).textContent).not.toMatch(/Laboratory|North|Administrator|unavailable/);
  await ui.click("kb-save");
  ui.saved("/first", "PUT", general);
});

it("ignores a stale draft response and resets the preview on a fresh editor", async () => {
  let finish!: (r: Response) => void;
  const pending = new Promise<Response>(resolve => { finish = resolve; });
  const ui = await mount({ readFirst: () => pending.then(response => response.clone()) });
  await ui.select(0);
  const edit = ui.get("kb-edit");
  const key = Object.keys(edit).find(k => k.startsWith("__reactProps$"))!;
  await act(async () => { void (edit as unknown as Record<string, { onClick(): void }>)[key].onClick(); });
  await ui.edit(1);
  await ui.click(toggle);
  await act(async () => finish(json(articles[0])));
  expect(ui.get(preview).textContent).toBe("Second body");
  expect(ui.get(review).textContent).toContain("Operations");
  await ui.cancel();
  await ui.edit(0);
  expect(ui.find(preview)).toBeNull();
  expect(ui.get(review).textContent).not.toContain("Operations");
  expect(ui.write).not.toHaveBeenCalled();
});

it("keeps preview and draft review out of a publisher-only view", async () => {
  const ui = await mount({ ctx: { ...context, permissions: ["kb:publish"] } });
  for (const id of ["kb-new", "kb-editor", toggle, preview, review]) expect(ui.find(id)).toBeNull();
  expect(ui.write).not.toHaveBeenCalled();
});

it.each([true, false])("keeps the draft when there is no writable department (Thai %s)", async th => {
  const ui = await mount({ th, ctx: { permissions: ["kb:author"], departments: [] } });
  await ui.click("kb-new");
  await ui.change("title", general.title);
  await ui.change("body", general.body);
  expect(ui.get("kb-save").hasAttribute("disabled")).toBe(true);
  expect(ui.get(review).textContent).toMatch(th ? /ผู้ดูแล.*แผนก/ : /administrator.*department/);
  await fire(ui.get("kb-editor"), "onSubmit", { preventDefault() {} });
  expect(ui.write).not.toHaveBeenCalled();
  expect(ui.get("kb-body")).toHaveProperty("value", general.body);
});
