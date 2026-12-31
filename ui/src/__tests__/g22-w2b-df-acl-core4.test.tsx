import { expect, it } from "vitest";
import { impactAccess } from "../lib/feedbackSpeedApi";
import DataFactoryPanel from "../components/ai/DataFactoryPanel";
import ObjectIdentifyPanel from "../components/ai/ObjectIdentifyPanel";
import { ChatPage } from "../routes/workspace";
import { fire } from "./fakeDom";
import KnowledgePage from "../components/ai/KnowledgePage";
import KbManagePage from "../routes/kb-manage";
import { elements, json, mountAiPage } from "./mountAiPage";

it("lets admins manage impact and keeps executive directory roles read-only", () => {
  expect(impactAccess({ role: "admin" })).toEqual({ view: true, manage: true });
  for (const role of ["grp_exec", "grp_cfo", "site_exec"]) {
    expect(impactAccess({ roles: [role] })).toEqual({ view: true, manage: false });
  }
});

it("distinguishes a forbidden factory from a missing endpoint", async () => {
  const { find, container } = await mountAiPage(<DataFactoryPanel />, () => json({}, 403));
  expect(container.textContent).toContain("ไม่มีสิทธิ์");
  expect(find("df-status-retry")).toBeNull();
});

it("allows retry after a missing factory endpoint", async () => {
  const { find } = await mountAiPage(<DataFactoryPanel />, () => json({}, 404));
  expect(find("df-status-retry")).not.toBeNull();
});

it("lists vision models returned by the server", async () => {
  const { get, container } = await mountAiPage(<ObjectIdentifyPanel />, url =>
    json(url.endsWith("/status") ? { vision_models: ["vision-a", "vision-b"] } : { permissions: [] }));
  expect(elements(get("vision-model")).map(el => el.textContent)).toEqual(["vision-a", "vision-b"]);
  expect(container.textContent).not.toContain("ยังไม่ได้ติดตั้งโมเดล");
});

it("explains when no vision model is installed", async () => {
  const { container, find } = await mountAiPage(<ObjectIdentifyPanel />, () => json({ vision_models: [], permissions: [] }));
  expect(container.textContent).toContain("ยังไม่ได้ติดตั้งโมเดล");
  expect(find("vision-file-input")).toBeNull();
});

it("keeps a failed chat message for retry and refreshes history after success", async () => {
  let posts = 0;
  let reads = 0;
  const { get, find, click, container } = await mountAiPage(<ChatPage />, (url, init) => {
    if (url.endsWith("/chat/channels")) return json({ user_id: "owner", people: [], channels: [
      { id: "main", name: "general", kind: "public", joined: true },
    ] });
    if (init?.method === "POST") {
      expect(JSON.parse(String(init.body))).toEqual({ channel_id: "main", body: "hello" });
      return ++posts === 1 ? json({}, 503) : json({ item: { channel_id: "main", author_id: "owner" } }, 201);
    }
    expect(url).toBe("/api/v2/workspace/chat?channel_id=main");
    reads++;
    return json({ items: posts ? [{ id: "posted", channel_id: "main", author_name: "Pim", body: "hello" }] : [] });
  });
  const form = elements(container).find(el => el.nodeName === "FORM")!;
  const input = elements(form).find(el => el.nodeName === "INPUT")!;
  await fire(input, "onChange", { target: { value: "hello" } });
  await fire(form, "onSubmit", { preventDefault() {} });
  expect(get("chat-send-error").textContent).toContain("ส่งข้อความไม่สำเร็จ");
  await click("chat-send-retry");
  expect(posts).toBe(2);
  expect(reads).toBe(2);
  expect(find("chat-send-error")).toBeNull();
  expect(get("chat-history").textContent).toContain("hello");
});

it("keeps an empty shelf readable when the server omits its items", async () => {
  const { click, get } = await mountAiPage(<KnowledgePage />, url => url.includes("/categories")
    ? json({ categories: [{ id: "docs", title_th: "คู่มือ", items: null }] })
    : json({ status: { state: "ready", files: null } }));
  await click("library-shelf-filter-docs");
  expect(get("library-docs-list").textContent).toContain("คู่มือ");
});

it("lets an auditor retry a failed feed even if the next lists are null", async () => {
  let calls = 0;
  const { get, click } = await mountAiPage(<KbManagePage />, url => url.endsWith("/context")
    ? json({ permissions: ["kb:audit"] }) : calls++ ? json({ publishing: null, asks: null }) : json({}, 503));
  await click("kb-audit-retry");
  expect(get("kb-audit").textContent).toContain("ประวัติการเผยแพร่");
});
