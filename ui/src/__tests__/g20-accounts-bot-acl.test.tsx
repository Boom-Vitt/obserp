import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { AuthContext, AuthGate, type SessionInfo } from "../components/AuthGate";
import { assignableRoles, roleTag, roleTone, withItLabel } from "../lib/access-roles";
import { I18nProvider } from "../lib/i18n";
import { AccessPage } from "../routes/access";
import { FakeDocument, FakeElement, settle, type FakeNode } from "./fakeDom";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light", toggleTheme: () => {} }) }));
vi.mock("qrcode", () => {
  const toDataURL = async () => "data:image/png;base64,QR";
  return { default: { toDataURL }, toDataURL };
});

const ACCOUNTS = "/api/v2/workspace/accounts";
const roles = [
  { key: "owner", en: "Owner", th: "เจ้าของ", base_role: "owner" },
  { key: "admin", en: "Admin", th: "ผู้ดูแลระบบ", base_role: "admin" },
  { key: "technology_ops", en: "Technology Operations", th: "ฝ่ายเทคโนโลยี", base_role: "member" },
  { key: "member", en: "Staff", th: "พนักงาน", base_role: "member" },
  { key: "accountant", en: "Accountant", th: "นักบัญชี", base_role: "member" },
];
const bots = [
  { id: "bot-org", name: "ผู้ช่วยทั้งบริษัท", visibility: "org", access_count: 0 },
  { id: "bot-sales", name: "บอทขาย", visibility: "roles", access_count: 2 },
  { id: "bot-fin", name: "บอทการเงิน", visibility: "roles", access_count: 1 },
];
const member = (id: string, name: string, extra: Record<string, unknown>) => ({
  id, name, email: `${id}@example.invalid`, base_role: "member", roles: ["member"], branches: [], active: true,
  must_change_password: false, mfa_mode: "enroll_first_login", bot_ids: ["bot-org"], ...extra,
});
const members = [
  member("u-owner", "คุณเจ้าของ", { base_role: "owner", roles: ["owner"], branches: ["HQ"], bot_ids: ["bot-org", "bot-fin"] }),
  member("u-it", "คุณไอที", { roles: ["technology_ops"], must_change_password: true }),
  member("u-acc", "คุณบัญชี", { roles: ["accountant"], branches: ["HQ"], site_codes: ["BKK-1"] }),
  member("u-off", "คุณพักงาน", { active: false, bot_ids: [] }),
];
const directory = (extra: Record<string, unknown> = {}) => ({
  org_id: "org-1", is_owner: true, is_it_admin: false, can_create_accounts: true, roles,
  branches: [{ code: "HQ", name: "สำนักงานใหญ่" }], bots, members, ...extra,
});
const policy = {
  org_id: "org-1",
  it_can_create_bots: true, it_can_train_bots: false, it_can_publish_bots_without_owner: false,
  it_can_manage_external_apis: false, it_can_create_staff_accounts: false, it_can_view_staff_chats_redacted: false,
};
const audit = [{ id: "a1", actor_user_id: "u-it", actor_name: "คุณไอที", actor_role: "technology_ops", action: "account.create", target_type: "user", target_id: "u-acc", summary: "สร้างบัญชีคุณบัญชี", created_at: "2026-12-15T03:00:00Z" }];

const OWNER: SessionInfo = { authenticated: true, role: "owner", permissions: [], org_id: "org-1", org_name: "บริษัททดสอบ", user_id: "u-owner", session_id: "s1" };
const IT: SessionInfo = { ...OWNER, role: "member", user_id: "u-it" };

let doc: FakeDocument;
let win: EventTarget & Record<string, unknown>;
let createRoot: typeof import("react-dom/client").createRoot;
let root: ReturnType<typeof createRoot> | undefined;
let calls: { url: string; method: string; body?: unknown }[] = [];
type Route = (url: string, method: string, body: unknown) => unknown;

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

function stub(route: Route) {
  calls = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const method = (init?.method ?? "GET").toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ url, method, body });
    const out = route(url, method, body);
    return out instanceof Response ? out : out === undefined ? json(404, { error: "not_found" }) : json(200, out);
  }));
}

beforeAll(async () => {
  doc = new FakeDocument();
  win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, {
    document: doc, HTMLIFrameElement: class {}, localStorage: { getItem: () => null, setItem() {} },
  });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  ({ createRoot } = await import("react-dom/client"));
  // Lazy chunks load up front so a cold transform does not race the settle loop.
  await Promise.all([
    import("../components/access/BotAccessMatrix"), import("../components/access/ItGovernancePanel"),
    import("../components/access/CreateAccountModal"), import("../components/access/PasswordGates"),
  ]);
});
afterEach(async () => {
  await act(async () => root?.unmount());
  root = undefined;
  doc.body.textContent = "";
  delete win.location;
});
afterAll(() => vi.unstubAllGlobals());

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
const testId = (id: string) => find(doc.body, (el) => el.getAttribute("data-testid") === id);
const named = (name: string) => (el: FakeElement) => (el.getAttribute("aria-label") ?? el.textContent.trim()) === name;
const button = (name: string) => find(doc.body, (el) => el.tagName === "BUTTON" && named(name)(el));
// React writes name and value as DOM properties, so read those as well as attributes.
const prop = (el: FakeElement, key: string) => el.getAttribute(key) ?? ((el as unknown as Record<string, unknown>)[key] as string | undefined);
const field = (name: string) => find(doc.body, (el) => ["INPUT", "SELECT"].includes(el.tagName)
  && [prop(el, "name"), prop(el, "aria-label"), `${prop(el, "name")}_${prop(el, "value")}`].includes(name));
const text = (value: string) => find(doc.body, (el) => el.textContent.trim() === value && el.childNodes.every((c) => !(c instanceof FakeElement)));
const props = (el: FakeElement) =>
  (el as unknown as Record<string, Record<string, (e: unknown) => unknown>>)[Object.keys(el).find((k) => k.startsWith("__reactProps$"))!];

async function call(el: FakeElement | undefined, handler: string, event: Record<string, unknown> = {}) {
  expect(el, handler).toBeDefined();
  await act(async () => { await props(el!)[handler]({ preventDefault() {}, detail: 1, ...event }); });
  await settle();
}
const press = (name: string) => call(button(name), "onClick");
const type = (name: string, value: string) => call(field(name), "onChange", { target: { value, checked: true } });
const submit = (testid: string) => call(testId(testid), "onSubmit");

async function mount(node: ReactNode) {
  const container = doc.body.appendChild(doc.createElement("div"));
  root = createRoot(container as unknown as HTMLElement);
  await act(async () => root!.render(node));
  await settle();
  await settle();
  return container;
}

function page(session: SessionInfo) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return mount(
    <QueryClientProvider client={qc}>
      <I18nProvider>
        <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
          <AccessPage />
        </AuthContext.Provider>
      </I18nProvider>
    </QueryClientProvider>,
  );
}

const ownerApi: Route = (url, method, body) => {
  if (url === ACCOUNTS && method === "GET") return directory();
  if (url === ACCOUNTS && method === "POST") return json(201, { member: { id: "u-new" }, invite_token: "tok-9", invite_path: "/invite?token=tok-9", invite_expires_at: "2026-12-16T03:00:00Z" });
  if (url.endsWith("/status")) return { member: { id: "u-acc", active: false }, sessions_revoked: 2 };
  if (url === "/api/v2/ai/bots/bot-fin") return { item: { id: "bot-fin", acl: [{ subject_type: "role", subject_id: "accountant", access_level: "use" }] } };
  if (url === "/api/v2/ai/bots/bot-fin/acl") return { bot_id: "bot-fin", entries: (body as { entries: unknown[] }).entries };
  if (url === "/api/v2/workspace/it-policy") return method === "GET" ? policy : { ...policy, ...(body as object) };
  if (url.startsWith("/api/v2/workspace/it-audit")) return { items: audit };
};

describe("access-roles helpers", () => {
  it("labels IT as IT Operations and gives big role tags and tones", () => {
    expect(withItLabel(roles[2])).toMatchObject({ en: "IT Operations", th: "ฝ่ายปฏิบัติการ IT" });
    expect(roleTag("owner", true)).toBe("OWNER · เจ้าของระบบ");
    expect(roleTag("technology_ops", true)).toBe("IT ADMIN · ฝ่าย IT");
    expect(roleTag("owner", false)).toBe("OWNER · Workspace owner");
    expect(roleTone("owner")).not.toBe(roleTone("member"));
    expect(assignableRoles(roles, false).map((r) => r.key)).toEqual(["member", "accountant"]);
    expect(assignableRoles(roles, true)).toHaveLength(5);
  });
});

describe("Accounts & Access page", () => {
  it("shows the owner banner, KPIs, create button and three tabs", async () => {
    stub(ownerApi);
    await page(OWNER);
    expect(testId("role-tag")?.textContent).toBe("OWNER · เจ้าของระบบ");
    expect(testId("kpi-active")?.textContent).toBe("3");
    expect(testId("kpi-restricted")?.textContent).toBe("2");
    expect(testId("kpi-pending")?.textContent).toBe("1");
    expect(button("สร้างบัญชีใหม่")).toBeDefined();
    const tabs = all(find(doc.body, (el) => el.getAttribute("role") === "tablist")!, (el) => el.getAttribute("role") === "tab");
    expect(tabs.map((t) => t.textContent.trim())).toEqual(["บัญชีผู้ใช้", "สิทธิ์เข้าถึงบอท", "ควบคุมสิทธิ์ IT"]);
    expect(doc.body.textContent).toContain("u-acc@example.invalid");
    expect(doc.body.textContent).toContain("เข้าถึง 2 บอท");
    expect(doc.body.textContent).toContain("ระงับแล้ว");
  });

  it("hides IT governance and create for an IT admin without the policy", async () => {
    stub((url) => (url === ACCOUNTS ? directory({ is_owner: false, is_it_admin: true, can_create_accounts: false }) : undefined));
    await page(IT);
    expect(testId("role-tag")?.textContent).toBe("IT ADMIN · ฝ่าย IT");
    expect(button("สร้างบัญชีใหม่")).toBeUndefined();
    expect(button("ระงับบัญชี คุณบัญชี")).toBeUndefined();
    expect(all(doc.body, (el) => el.getAttribute("role") === "tab")).toHaveLength(2);
  });

  it("allows admins to manage staff while protecting governance seats", async () => {
    stub(url => url === ACCOUNTS ? directory({ is_owner: false, can_create_accounts: true }) : undefined);
    await page({ ...OWNER, role: "admin", user_id: "u-admin" });
    expect(button("ระงับบัญชี คุณบัญชี")).toBeDefined();
    expect(button("ระงับบัญชี คุณไอที")).toBeUndefined();
    expect(button("รีเซ็ตรหัส คุณเจ้าของ")).toBeUndefined();
  });

  it("hides private bots and omitted ACLs without showing an error", async () => {
    stub(url => url === ACCOUNTS
      ? directory({ bots: [...bots, { id: "p", name: "Private", visibility: "private", access_count: 1 }] })
      : url.endsWith("/bot-fin") ? { item: { id: "bot-fin", can_manage: false } } : undefined);
    await page(OWNER);
    await press("สิทธิ์เข้าถึงบอท");
    expect(button("Private")).toBeUndefined();
    await press("บอทการเงิน");
    expect(doc.body.textContent).not.toContain("ตามตำแหน่งงาน");
    expect(find(doc.body, el => el.getAttribute("role") === "alert")).toBeUndefined();
  });

  it("discards an unsent account form on cancel", async () => {
    stub(ownerApi);
    await page(OWNER);
    await press("สร้างบัญชีใหม่");
    await type("name", "ตัวอย่าง");
    await press("ยกเลิก");
    expect(testId("create-account-form")).toBeUndefined();
    await press("สร้างบัญชีใหม่");
    expect(prop(field("name")!, "value") ?? "").toBe("");
    expect(calls.some(c => c.method === "POST")).toBe(false);
  });

  it("keeps the last active owner unsuspendable and suspends others after confirmation", async () => {
    stub(ownerApi);
    await page(OWNER);
    expect(button("ระงับบัญชี คุณเจ้าของ")?.hasAttribute("disabled")).toBe(true);
    await press("ระงับบัญชี คุณบัญชี");
    expect(calls.some((c) => c.method === "PATCH")).toBe(false);
    await press("ยืนยันระงับบัญชี");
    expect(calls.find((c) => c.method === "PATCH")).toEqual({ url: `${ACCOUNTS}/u-acc/status`, method: "PATCH", body: { active: false } });
  });

  it("inspects a member's effective roles, branches and bots", async () => {
    stub(ownerApi);
    await page(OWNER);
    expect(doc.body.textContent).toContain("BKK-1");
    await press("ดูสิทธิ์ของ คุณเจ้าของ");
    const panel = testId("access-inspector")!.textContent;
    expect(panel).toContain("เจ้าของ");
    expect(panel).toContain("สำนักงานใหญ่");
    expect(panel).toContain("ผู้ช่วยทั้งบริษัท");
    expect(panel).toContain("บอทการเงิน");
  });

  it("shows bot reach with emphasis and saves a user's bot access immediately", async () => {
    stub(ownerApi);
    await page(OWNER);
    await press("สิทธิ์เข้าถึงบอท");
    expect(text("สมาชิกที่ใช้งานอยู่ 3 คน")?.getAttribute("data-tone")).toBe("danger");
    expect(text("สิทธิ์ที่ตั้งไว้ 2 รายการ")?.getAttribute("data-tone")).toBe("warn");
    expect(text("สิทธิ์ที่ตั้งไว้ 1 รายการ")?.getAttribute("data-tone")).toBe("ok");
    expect(button("แผนภาพสิทธิ์ (Diagram)")).toBeDefined();
    await press("บอทการเงิน");
    await type("สิทธิ์ของ คุณไอที", "manage");
    expect(calls.find((c) => c.method === "PUT")).toEqual({
      url: "/api/v2/ai/bots/bot-fin/acl", method: "PUT",
      body: { entries: [
        { subject_type: "role", subject_id: "accountant", access_level: "use" },
        { subject_type: "user", subject_id: "u-it", access_level: "manage" },
      ] },
    });
  });

  it("toggles an IT policy for the owner and lists the IT audit log", async () => {
    stub(ownerApi);
    await page(OWNER);
    await press("ควบคุมสิทธิ์ IT");
    expect(doc.body.textContent).toContain("สร้างบัญชีคุณบัญชี");
    const sw = button("IT สร้างบัญชีพนักงานได้")!;
    expect(sw.getAttribute("role")).toBe("switch");
    expect(sw.getAttribute("aria-checked")).toBe("false");
    await press("IT สร้างบัญชีพนักงานได้");
    expect(calls.find((c) => c.method === "PATCH")).toEqual({
      url: "/api/v2/workspace/it-policy", method: "PATCH", body: { it_can_create_staff_accounts: true },
    });
  });

  it("creates an account with an invite link and shows a one-time QR credential card", async () => {
    stub(ownerApi);
    await page(OWNER);
    await press("สร้างบัญชีใหม่");
    expect(find(doc.body, (el) => el.getAttribute("role") === "dialog")).toBeDefined();
    expect(field("job_role_admin")).toBeDefined();
    expect(field("mfa_mode_exempt_demo_guest")).toBeUndefined();
    await type("name", "คุณใหม่");
    await type("email", "new@example.invalid");
    await call(field("job_role_accountant"), "onChange");
    await call(field("bot_bot-fin"), "onChange");
    await call(field("credential_invite_link"), "onChange");
    await submit("create-account-form");
    expect(calls.find((c) => c.method === "POST")).toEqual({
      url: ACCOUNTS, method: "POST",
      body: { name: "คุณใหม่", email: "new@example.invalid", base_role: "member", roles: ["accountant"], branches: [], bot_ids: ["bot-fin"], credential_mode: "invite_link", mfa_mode: "enroll_first_login" },
    });
    const card = testId("credential-card")!;
    expect(card.textContent).toContain("แสดงครั้งเดียว");
    expect(card.textContent).toContain("/invite?token=tok-9");
    expect(find(card, (el) => el.tagName === "IMG")?.getAttribute("src")).toBe("data:image/png;base64,QR");
    expect(button("คัดลอก")).toBeDefined();
  });

  it("falls back to the legacy member list when the accounts API is missing", async () => {
    stub((url) => (url === "/api/v2/workspace/acl" ? { data: { roles, members } } : undefined));
    await page(OWNER);
    expect(calls.map((c) => c.url)).toEqual([ACCOUNTS, "/api/v2/workspace/acl"]);
    expect(doc.body.textContent).toContain("คุณบัญชี");
    expect(button("สร้างบัญชีใหม่")).toBeUndefined();
    expect(button("ระงับบัญชี คุณบัญชี")).toBeUndefined();
    expect(button("ระงับบัญชี คุณบัญชี")).toBeUndefined();
    expect(all(doc.body, (el) => el.getAttribute("role") === "tab")).toHaveLength(2);
  });

  it("limits a non-owner creator to staff roles and the default MFA", async () => {
    stub((url) => (url === ACCOUNTS ? directory({ is_owner: false, is_it_admin: true }) : undefined));
    await page(IT);
    await press("สร้างบัญชีใหม่");
    for (const key of ["owner", "admin", "technology_ops"]) expect(field(`job_role_${key}`), key).toBeUndefined();
    expect(field("job_role_accountant")).toBeDefined();
    expect(field("mfa_mode_exempt_demo_guest")).toBeUndefined();
  });
});

describe("AuthGate first-login and invite gates", () => {
  const gate = () => {
    const qc = new QueryClient();
    return mount(
      <QueryClientProvider client={qc}>
        <I18nProvider>
          <AuthGate><div data-testid="protected-panel" /></AuthGate>
        </I18nProvider>
      </QueryClientProvider>,
    );
  };

  it("forces a password change before the app opens", async () => {
    let changed = false;
    stub((url, method) => {
      if (url === "/api/auth/session") return { authenticated: true, email: "it@example.invalid", must_change_password: !changed };
      if (url === "/api/auth/change-password" && method === "POST") { changed = true; return { ok: true }; }
    });
    await gate();
    expect(testId("force-password-gate")).toBeDefined();
    expect(testId("protected-panel")).toBeUndefined();
    await type("current_password", "Temp-pass-1!");
    await type("new_password", "short");
    await type("confirm_password", "short");
    expect(button("เปลี่ยนรหัสผ่าน")?.hasAttribute("disabled")).toBe(true);
    await type("new_password", "Strong-Pass-42!");
    await type("confirm_password", "Strong-Pass-42!");
    await submit("force-password-form");
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({ current_password: "Temp-pass-1!", new_password: "Strong-Pass-42!" });
    expect(testId("force-password-gate")).toBeUndefined();
    expect(testId("protected-panel")).toBeDefined();
  });

  it("reads the invite token from the URL fragment and clears it after redeeming", async () => {
    const location = { pathname: "/invite", search: "", hash: "#token=abc123" };
    const replaceState = vi.fn((_state: unknown, _title: string, url: string) => Object.assign(location, { pathname: url, search: "", hash: "" }));
    win.location = location;
    win.history = { replaceState };
    stub((url, method) => {
      if (url === "/api/auth/session") return json(401, { authenticated: false });
      if (url === "/api/auth/signup-status") return { open: false };
      if (url === "/api/auth/invite/redeem" && method === "POST") return { ok: true, email: "new@example.invalid" };
    });
    await gate();
    expect(field("token")).toBeUndefined();
    await type("new_password", "Strong-Pass-42!");
    await type("confirm_password", "Strong-Pass-42!");
    await submit("invite-redeem-form");
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({ token: "abc123", new_password: "Strong-Pass-42!" });
    await press("ไปหน้าเข้าสู่ระบบ");
    expect(replaceState).toHaveBeenCalledWith(null, "", "/");
    expect(location).toEqual({ pathname: "/", search: "", hash: "" });
    expect(testId("login-screen")).toBeDefined();
    delete win.history;
  });

  it("redeems an invite link, then returns to sign-in with the email filled", async () => {
    win.location = { pathname: "/invite", search: "?token=tok-1" };
    stub((url, method) => {
      if (url === "/api/auth/session") return json(401, { authenticated: false });
      if (url === "/api/auth/signup-status") return { open: false };
      if (url === "/api/auth/invite/redeem" && method === "POST") return { ok: true, email: "new@example.invalid" };
    });
    await gate();
    expect(testId("invite-redeem-card")).toBeDefined();
    expect(testId("login-screen")).toBeUndefined();
    await type("new_password", "Strong-Pass-42!");
    await type("confirm_password", "Strong-Pass-42!");
    await submit("invite-redeem-form");
    expect(calls.find((c) => c.method === "POST")).toEqual({ url: "/api/auth/invite/redeem", method: "POST", body: { token: "tok-1", new_password: "Strong-Pass-42!" } });
    await press("ไปหน้าเข้าสู่ระบบ");
    expect(testId("login-screen")).toBeDefined();
    const email = field("email") as unknown as { value?: string; defaultValue?: string };
    expect(email.value || email.defaultValue).toBe("new@example.invalid");
  });
});
