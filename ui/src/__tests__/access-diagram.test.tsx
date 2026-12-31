import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { AccessPage } from "../routes/access";
import { FakeDocument, FakeElement, settle, type FakeNode } from "./fakeDom";

const ACL = "/api/v2/workspace/accounts";
// Recognizable technical values: none may reach the rendered page as text, aria text or an id.
const ids = { self: "uid-self-7f3a", ward: "uid-ward-91c2", idle: "uid-idle-55d0", off: "uid-off-0b7e", mail: "uid-mail-3c1d" };
const email = "self.secret@example.invalid";
const roles = [
  { key: "rk-admin-q8", en: "Administrator", th: "ผู้ดูแลทดสอบ" },
  { key: "rk-ward-z3", en: "Ward nurse", th: "พยาบาลหอผู้ป่วย" },
  { key: "rk-supply-k5", en: "Supplies", th: "พัสดุทดสอบ" },
  { key: "rk-empty-w1", en: "Pharmacy", th: "เภสัชกรรมทดสอบ" },
];
const members = [
  { id: ids.self, name: null, base_role: "rk-admin-q8", active: true, roles: ["rk-admin-q8", "rk-ward-z3"] },
  { id: ids.ward, name: "พยาบาลทดสอบ ก", base_role: "rk-ward-z3", active: true, roles: ["rk-ward-z3", "rk-supply-k5", "rk-hidden-x9"] },
  { id: ids.idle, name: "ผู้ใช้ทดสอบ ข", base_role: "rk-ward-z3", active: true, roles: [] },
  { id: ids.off, name: "ผู้ใช้ทดสอบ ค", base_role: "rk-unlisted-base", active: false, roles: ["rk-supply-k5"] },
  // The server fills an unset name with the sign-in email; this member also holds only an unlisted role.
  { id: ids.mail, name: "ward.mail@example.invalid", base_role: "rk-ward-z3", active: true, roles: ["rk-hidden-x9"] },
];
// Every piece of an address: none may reach the page in any form.
const emailParts = ["@", "ward.mail", "example.invalid", "self.secret"];
const unnamed = "ผู้ใช้ไม่มีชื่อแสดง";
const me = unnamed + " (คุณ)";
const meName = me + " · บทบาท ผู้ดูแลทดสอบ, พยาบาลหอผู้ป่วย";
const mailName = unnamed + " · บทบาท พยาบาลหอผู้ป่วย";
const technical = [...Object.values(ids), ...roles.map((role) => role.key), "rk-hidden-x9", "rk-unlisted-base", "org-q7", "sess-"];
const base: SessionInfo = {
  authenticated: true, role: "admin", permissions: [], org_id: "org-q7", user_id: ids.self, session_id: "sess-1", email: "",
};

let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let root: ReturnType<typeof createRoot> | undefined;
let calls: { url: string; method: string }[] = [];

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, localStorage: { getItem: () => null, setItem() {} } });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  // The shim has no layout: stub the observer and give each element a box from its place among its siblings,
  // so the links are measured and drawn as in a browser.
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  // Metric values subscribe to text and font changes even before they have a width.
  vi.stubGlobal("MutationObserver", class { observe() {} disconnect() {} });
  vi.stubGlobal("cancelAnimationFrame", vi.fn());
  Object.assign(doc, { fonts: new EventTarget() });
  Object.assign(FakeElement.prototype, {
    getBoundingClientRect(this: FakeElement) {
      return { top: (this.parentNode?.childNodes.indexOf(this) ?? 0) * 50, height: 40 };
    },
    querySelectorAll(this: FakeElement, selector: string) {
      return all(this, (el) => el !== this && el.hasAttribute(selector.slice(1, -1)));
    },
  });
  ({ createRoot } = await import("react-dom/client"));
});
afterEach(async () => {
  await act(async () => root?.unmount());
  root = undefined;
  doc.body.textContent = "";
});
afterAll(() => {
  vi.unstubAllGlobals();
  const shim = FakeElement.prototype as Partial<Record<"getBoundingClientRect" | "querySelectorAll", unknown>>;
  delete shim.getBoundingClientRect;
  delete shim.querySelectorAll;
});

function find(node: FakeNode, match: (el: FakeElement) => boolean): FakeElement | undefined {
  if (node instanceof FakeElement && match(node)) return node;
  for (const child of node.childNodes) {
    const hit = find(child, match);
    if (hit) return hit;
  }
}
function all(node: FakeNode, match: (el: FakeElement) => boolean, out: FakeElement[] = []) {
  if (node instanceof FakeElement && match(node)) out.push(node);
  for (const child of node.childNodes) all(child, match, out);
  return out;
}
function html(node: FakeNode): string {
  if (!(node instanceof FakeElement)) return node.nodeValue ?? "";
  const attrs = [...node.attrs].map(([k, v]) => ` ${k}="${v}"`).join("");
  return `<${node.tagName}${attrs}>${node.childNodes.map(html).join("")}</${node.tagName}>`;
}
const diagram = () => find(doc.body, (el) => el.getAttribute("data-testid") === "access-diagram");
const button = (name: string) => find(doc.body, (el) => el.tagName === "BUTTON" && (el.getAttribute("aria-label") ?? el.textContent) === name);
const card = (name: string) => find(diagram()!, (el) => el.tagName === "LI" && !!find(el, (b) => b.getAttribute("aria-label") === name));
const order = (kind: "roles" | "members") =>
  all(find(diagram()!, (el) => el.getAttribute("data-access-list") === kind)!, (el) => el.tagName === "LI").map((li) => find(li, (el) => el.tagName === "STRONG")!.textContent);
const props = (el: FakeElement) =>
  (el as unknown as Record<string, Record<string, (e: unknown) => void>>)[Object.keys(el).find((k) => k.startsWith("__reactProps$"))!];

async function press(name: string) {
  const el = button(name);
  expect(el, `button ${name}`).toBeDefined();
  await act(async () => props(el!).onClick({ detail: 1 }));
}
async function drag(handle: string, onto: string) {
  const el = button(handle)!;
  const target = card(onto)!;
  const at = { closest: () => target };
  (doc as unknown as { elementFromPoint: () => unknown }).elementFromPoint = () => at;
  const event = (x: number) => ({ button: 0, pointerId: 7, clientX: x, clientY: x, currentTarget: { setPointerCapture() {} } });
  await act(async () => props(el).onPointerDown(event(0)));
  await act(async () => props(el).onPointerMove(event(40)));
  await act(async () => props(el).onPointerUp(event(40)));
  await act(async () => props(el).onClick({ detail: 1 }));
}

function tree(qc: QueryClient, session: SessionInfo) {
  return (
    <QueryClientProvider client={qc}>
      <I18nProvider>
        <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
          <AccessPage />
        </AuthContext.Provider>
      </I18nProvider>
    </QueryClientProvider>
  );
}

async function waitForView(name: string, ready: () => boolean) {
  const deadline = performance.now() + 1000;
  while (!ready()) {
    if (performance.now() >= deadline) throw new Error(`Timed out waiting for ${name}`);
    await settle();
  }
}

async function open({ session = base, status = 200 } = {}) {
  calls = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    calls.push({ url, method: (init?.method ?? "GET").toUpperCase() });
    return new Response(JSON.stringify(status === 200 ? { data: { roles, members } } : { error: "forbidden" }), {
      status, headers: { "Content-Type": "application/json" },
    });
  }));
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const container = doc.body.appendChild(doc.createElement("div"));
  root = createRoot(container as unknown as HTMLElement);
  await act(async () => root!.render(tree(qc, session)));
  if (status === 200) {
    // The lazy bot matrix can suspend the whole tab, including its disclosure.
    for (const name of ["สิทธิ์เข้าถึงบอท", "แผนภาพสิทธิ์ (Diagram)"]) {
      await waitForView(`button ${name}`, () => !!button(name));
      await press(name);
    }
    await waitForView("access diagram", () => !!diagram());
  } else {
    await waitForView("denial card", () => container.textContent.includes("คุณไม่มีสิทธิ์ดูรายชื่อสมาชิกของพื้นที่ทำงานนี้"));
  }
  return { qc, container };
}

describe("access relationships diagram", () => {
  it("draws member-to-role links only for roles the reply lists, with badges and empty states", async () => {
    await open();
    const view = diagram();
    expect(view, "diagram").toBeDefined();
    expect(order("roles")).toEqual(roles.map((role) => role.th));
    expect(order("members")).toEqual([me, "พยาบาลทดสอบ ก", "ผู้ใช้ทดสอบ ข", "ผู้ใช้ทดสอบ ค", unnamed]);
    expect(card("พยาบาลทดสอบ ก")!.textContent).toContain("พยาบาลหอผู้ป่วย");
    expect(card("พยาบาลทดสอบ ก")!.textContent).toContain("2 บทบาท");
    expect(card("ผู้ใช้ทดสอบ ข")!.textContent).toContain("ไม่มีเส้นเชื่อมที่แสดง");
    expect(card("เภสัชกรรมทดสอบ")!.textContent).toContain("ยังไม่มีผู้รับบทบาท");
    expect(card("พัสดุทดสอบ")!.textContent).toContain("2 คน");
    expect(card("ผู้ใช้ทดสอบ ค")!.hasAttribute("data-inactive")).toBe(true);
    expect(card("ผู้ใช้ทดสอบ ค")!.textContent).toContain("ระงับสิทธิ์");
    expect(card("พยาบาลทดสอบ ก")!.hasAttribute("data-inactive")).toBe(false);
    // base_role is a badge, never an edge: the admin role counts only its one listed holder.
    expect(card(meName)!.textContent).toContain("ผู้ดูแลทดสอบ");
    expect(card("ผู้ดูแลทดสอบ")!.textContent).toContain("1 คน");
    expect(card("ผู้ใช้ทดสอบ ค")!.textContent).not.toContain("ผู้ดูแลทดสอบ");
    // An unlisted key draws no edge: 2 + 2 + 0 + 1 + 0 links, one of them from the deactivated member.
    const paths = all(view!, (el) => el.tagName === "PATH");
    expect(paths).toHaveLength(5);
    expect(paths.filter((el) => el.hasAttribute("data-inactive"))).toHaveLength(1);
  });

  it("never renders ids, role keys or emails as text, aria text or ids", async () => {
    for (const session of [base, { ...base, email }, { ...base, email, user_id: ids.off }]) {
      const { container } = await open({ session });
      const page = html(container);
      for (const value of [...technical, ...emailParts]) expect(page, value).not.toContain(value);
      await act(async () => root!.unmount());
      root = undefined;
      doc.body.textContent = "";
    }
    await open({ session: { ...base, email } });
    expect(find(doc.body, (el) => el.textContent === unnamed && el.tagName === "SPAN"), "self card neutral phrase").toBeDefined();
    expect(button(mailName), "email-named member by its phrase and role").toBeDefined();
    expect(button("ย้าย " + mailName)).toBeDefined();
    await press(mailName);
    expect(diagram()!.textContent).toContain(mailName + " · เชื่อม 0 รายการ");
  });

  it("selects, compares, arranges and resets locally, and a new session starts clean", async () => {
    const { qc } = await open();
    await press("ผู้ใช้ทดสอบ ค");
    expect(card("ผู้ใช้ทดสอบ ค")!.getAttribute("data-selected")).toBe("true");
    expect(card("พัสดุทดสอบ")!.getAttribute("data-linked")).toBe("a");
    expect(card("พยาบาลหอผู้ป่วย")!.hasAttribute("data-linked")).toBe(false);
    await press("พยาบาลทดสอบ ก");
    expect(card("พัสดุทดสอบ")!.getAttribute("data-linked")).toBe("both");
    expect(card("พัสดุทดสอบ")!.textContent).toContain("ร่วมกัน");
    expect(card("พยาบาลหอผู้ป่วย")!.getAttribute("data-linked")).toBe("b");
    expect(diagram()!.textContent).toContain("ร่วมกัน 1 รายการ");

    await drag("ย้าย พัสดุทดสอบ", "ผู้ดูแลทดสอบ");
    expect(order("roles")[0]).toBe("พัสดุทดสอบ");
    expect(card("พัสดุทดสอบ")!.getAttribute("data-selected")).toBeNull();
    await press("ย้าย ผู้ใช้ทดสอบ ค");
    await press(meName);
    expect(order("members")[0]).toBe("ผู้ใช้ทดสอบ ค");
    expect(card(meName)!.getAttribute("data-selected")).toBeNull();

    await press("คืนค่าเริ่มต้น");
    expect(order("roles")).toEqual(roles.map((role) => role.th));
    expect(order("members")[0]).toBe(me);
    expect(all(diagram()!, (el) => el.hasAttribute("data-selected"))).toEqual([]);

    await press("พยาบาลทดสอบ ก");
    await drag("ย้าย พัสดุทดสอบ", "ผู้ดูแลทดสอบ");
    const next = { ...base, session_id: "sess-2" };
    qc.setQueryData(["workspace", "acl", next.org_id, next.user_id, next.session_id], { roles, members });
    await act(async () => root!.render(tree(qc, next)));
    await settle();
    expect(order("roles")).toEqual(roles.map((role) => role.th));
    expect(all(diagram()!, (el) => el.hasAttribute("data-selected") || el.hasAttribute("data-linked"))).toEqual([]);
    expect(calls.every((call) => call.url === ACL && call.method === "GET")).toBe(true);
  });

  it("starts clean, without crashing, when a refetch returns shorter lists", async () => {
    const { qc } = await open();
    await press("ผู้ใช้ทดสอบ ค");
    await drag("ย้าย เภสัชกรรมทดสอบ", "ผู้ดูแลทดสอบ");
    await act(async () => qc.setQueryData(["workspace", "acl", base.org_id, base.user_id, base.session_id], {
      roles: roles.slice(0, 3), members: members.slice(0, 3),
    }));
    await settle();
    expect(order("roles")).toEqual(roles.slice(0, 3).map((role) => role.th));
    expect(order("members")).toEqual([me, "พยาบาลทดสอบ ก", "ผู้ใช้ทดสอบ ข"]);
    expect(all(diagram()!, (el) => el.hasAttribute("data-selected"))).toEqual([]);
  });

  it("sends only the one GET of the access list, whatever is clicked", async () => {
    await open();
    await press("ผู้ดูแลทดสอบ");
    await press("พยาบาลหอผู้ป่วย");
    await drag("ย้าย ผู้ใช้ทดสอบ ข", "พยาบาลทดสอบ ก");
    await press("คืนค่าเริ่มต้น");
    await settle();
    expect(calls).toEqual([{ url: ACL, method: "GET" }]);
  });

  it("keeps the denial card for a non-admin and draws nothing", async () => {
    const { container } = await open({ session: { ...base, role: "member", email }, status: 403 });
    expect(container.textContent).toContain("คุณไม่มีสิทธิ์ดูรายชื่อสมาชิกของพื้นที่ทำงานนี้");
    for (const value of emailParts) expect(html(container), value).not.toContain(value);
    expect(container.textContent).toContain(unnamed);
    expect(diagram()).toBeUndefined();
    expect(calls).toEqual([{ url: ACL, method: "GET" }]);
  });
});
