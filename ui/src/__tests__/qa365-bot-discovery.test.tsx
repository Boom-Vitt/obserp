import { act, useState, type ReactNode } from "react";
import { expect, it, vi } from "vitest";
import { AppShell, commandRoutes } from "../components/AppShell";
import { AuthContext } from "../components/AuthGate";
import BotCreateModal from "../components/ai/BotCreateModal";
import { buildAccess } from "../lib/access";
import { menuEntries, searchMenu } from "../lib/menu";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => false }));
vi.mock("../components/DisplayModeProvider", () => ({
  useDisplayMode: () => ({ preferred: "2d", status: "ready" }),
}));
const navigate = vi.fn();
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useRouterState: () => "/dashboard",
  useNavigate: () => navigate,
}));

const aliases = [" บอท ", "  BoT ", "เอเจนต์", "AgEnT"];
const member = (allowed: boolean) => ({
  authenticated: true, role: "member", permissions: allowed ? ["dashboard:access", "kb:ask"] : ["dashboard:access"],
});
const change = (input: FakeElement, value: string) => fire(input, "onChange", { target: { value } });

it.each(aliases)("finds only an available AI destination for %s", query => {
  for (const allowed of [true, false]) {
    const access = buildAccess(member(allowed));
    const expected = allowed ? ["ai"] : [];
    expect.soft(commandRoutes(query, access)).toEqual(expected);
    expect.soft(searchMenu(menuEntries("member", access), query).map(e => e.key)).toEqual(expected);
  }
});

it.each(["เวิร์กโฟลว์", "เวิร์คโฟลว์", "workflow"])("finds the workflow pages for %s", query => {
  const access = buildAccess({ role: "owner", permissions: [] });
  for (const found of [commandRoutes(query, access), searchMenu(menuEntries("owner", access), query).map(e => e.key)]) {
    expect(found).toEqual(expect.arrayContaining(["workflows", "my-work"]));
  }
});

it("keeps normal matches in supplied order and never appends or duplicates AI", () => {
  const entries = menuEntries("owner");
  const ai = entries.find(e => e.key === "ai")!;
  const other = { ...entries.find(e => e.key === "notes")!, en: "Bot notes" };
  expect(searchMenu([other], "bot")).toEqual([other]);
  expect(searchMenu([other, ai], "bot")).toEqual([other, ai]);
  expect(searchMenu([{ ...ai, en: "Bot chat" }], "bot")).toHaveLength(1);
  const access = buildAccess(member(true));
  for (const q of ["bo", "bots", "agent builder", "เอเจน", "บอ"]) {
    expect(commandRoutes(q, access)).not.toContain("ai");
    expect(searchMenu([ai], q)).toEqual([]);
  }
  expect(commandRoutes("   ", access)).toEqual(commandRoutes("", access));
  expect(searchMenu(entries, "   ")).toEqual([]);
});

async function search(locale: string, allowed: boolean) {
  navigate.mockClear();
  const ui = await mountAiPage(
    <AuthContext.Provider value={{
      status: "authenticated", ready: true, session: member(allowed),
      signOut: async () => {}, landing: false, clearLanding: vi.fn(),
    }}>
      <AppShell>home</AppShell>
    </AuthContext.Provider>,
    () => json({ items: [], permissions: [] }),
    () => {
      Object.assign(window, { innerWidth: 1440 });
      localStorage.setItem("obserp:locale", locale);
    },
  );
  const key = (key: string) => act(async () => {
    ui.win.dispatchEvent(Object.assign(new Event("keydown"), { key, ctrlKey: key === "k" }));
  });
  await key("k");
  const input = elements(ui.container).find(el => (el as unknown as HTMLInputElement).type === "search")!;
  const results = ui.get("search-results");
  return { ...ui, key, results, input, query: (q: string) => change(input, q) };
}

it.each(["th", "en"])("opens the existing chat destination from a %s alias result", async locale => {
  const ui = await search(locale, true);
  const th = locale === "th";
  ui.fetcher.mockClear();
  for (const alias of aliases) {
    await ui.query(alias);
    const buttons = elements(ui.results).filter(el => el.tagName === "BUTTON");
    expect(buttons, alias).toHaveLength(1);
    expect(buttons[0].getAttribute("type")).toBe("button");
    expect(buttons[0].textContent).toContain(th ? "ถาม AI" : "Ask AI");
    expect(buttons[0].textContent).toContain(th ? "แชตและบอท" : "Chat and bots");
    expect(buttons[0].textContent).not.toMatch(/สร้าง|create|builder/i);
  }
  expect(ui.fetcher.mock.calls.some(([url]) => url.includes("/ai/bots"))).toBe(false);
  await ui.click(ui.results.firstChild as FakeElement);
  expect(navigate).toHaveBeenCalledExactlyOnceWith({ to: "/ai" });
  expect(ui.find("search-results")).toBeNull();
});

it.each(["th", "en"])("announces misses without revealing denied routes in %s", async locale => {
  const ui = await search(locale, false);
  const th = locale === "th";
  const status = () => elements(ui.results).find(el => el.getAttribute("role") === "status");
  for (const query of [...aliases, "unmatched-xyz"]) {
    await ui.query(query);
    expect.soft(status()?.textContent ?? "").toContain(th ? "ไม่พบ" : "No results");
    expect(ui.results.textContent).not.toMatch(/AI|บอท|bot|agent/i);
    expect(elements(ui.results).some(el => el.tagName === "BUTTON")).toBe(false);
  }
  expect(ui.input.getAttribute("aria-label")).toBe(th ? "ค้นหา" : "Search");
  for (const query of ["   ", "DASHBOARD"]) {
    await ui.query(query);
    expect(status()).toBeUndefined();
    expect(ui.results.textContent).toContain("Dashboard");
    expect(ui.results.textContent).toContain("ภาพรวมกิจการ");
  }
  await ui.key("Escape");
  expect(ui.find("search-results")).toBeNull();
  expect(navigate).not.toHaveBeenCalled();
});

function Builder({ created }: { created: () => void }) {
  const [open, setOpen] = useState(true);
  return open ? <BotCreateModal onClose={() => setOpen(false)} onCreated={created} /> :
    <button data-testid="reopen" onClick={() => setOpen(true)}>Open</button>;
}

async function builder(locale: string) {
  const created = vi.fn();
  const writes: unknown[] = [];
  let finish!: (response: Response) => void;
  const ui = await mountAiPage(<Builder created={created} />, (url, init) => {
    if (init?.method === "POST") {
      writes.push(JSON.parse(String(init.body)));
      return new Promise<Response>(resolve => { finish = resolve; });
    }
    return json(url.endsWith("/catalog") ? { tools: [], models: [{ name: "chat" }] } : { installed: [] });
  }, () => localStorage.setItem("obserp:locale", locale));
  const all = () => elements(ui.container);
  const hint = (el: FakeElement) => all().find(n => n.hasAttribute("id") && n.getAttribute("id") === el.getAttribute("aria-describedby"));
  const name = () => all().find(el => el.tagName === "INPUT" && el.hasAttribute("required"))!;
  return { ...ui, name, all, hint, created, writes, finish: () => finish(json({ item: { id: "sample" } })) };
}

it.each(["th", "en"])("explains disabled creation, invalid names and correction in %s", async locale => {
  const ui = await builder(locale);
  const input = ui.name();
  const submit = ui.get("bot-create-submit");
  const help = ui.hint(input);
  expect(help?.textContent ?? "").toContain(locale === "th" ? "ชื่อบอท" : "name");
  expect(help?.textContent).toContain("1–80");
  expect(ui.hint(submit)).toBe(help);
  expect(input.getAttribute("aria-invalid")).not.toBe("true");
  expect(help?.getAttribute("class")).not.toContain("bb-error");
  expect(submit.hasAttribute("disabled")).toBe(true);
  for (const value of ["   ", "", "x".repeat(81)]) {
    await change(input, value);
    expect(input.getAttribute("aria-invalid")).toBe("true");
    expect(ui.hint(input)?.getAttribute("aria-live")).toBe("polite");
    expect(ui.hint(input)?.textContent).toContain("1–80");
    if (!value.trim()) expect(ui.hint(input)?.textContent).toContain(locale === "th" ? "ช่องว่าง" : "spaces");
    expect(submit.hasAttribute("disabled")).toBe(true);
    await fire(ui.get("bot-create-modal"), "onSubmit", { preventDefault() {} });
  }
  expect(ui.writes).toEqual([]);
  await change(input, "x".repeat(80));
  expect(input.getAttribute("aria-invalid")).not.toBe("true");
  expect(submit.hasAttribute("disabled")).toBe(false);
  await ui.click(ui.all().find(el => el.textContent === (locale === "th" ? "ยกเลิก" : "Cancel"))!);
  await ui.click("reopen");
  expect(ui.name().getAttribute("aria-invalid")).not.toBe("true");
  expect(ui.get("bot-create-submit").hasAttribute("disabled")).toBe(true);
  await fire(ui.name(), "onBlur" as Parameters<typeof fire>[1]);
  expect(ui.name().getAttribute("aria-invalid")).toBe("true");
  expect(ui.writes).toEqual([]);
});

it.each(["th", "en"])("describes mascot appearance separately and preserves one pending draft in %s", async locale => {
  const ui = await builder(locale);
  const group = ui.all().find(el => el.getAttribute("role") === "radiogroup")!;
  const text = ui.hint(group)?.textContent ?? "";
  for (const word of locale === "th" ? ["รูป", "โมเดล", "คำสั่ง"] : ["appearance", "model", "instructions"]) {
    expect(text).toContain(word);
  }
  expect(elements(group).filter(el => (el as unknown as HTMLInputElement).type === "radio")).toHaveLength(8);
  await change(ui.name(), " A ");
  await change(ui.get("bot-model"), "chat");
  await change(ui.all().find(el => el.tagName === "TEXTAREA")!, "Test instructions");
  await fire(ui.get("mascot-kora-fox"), "onChange");
  await ui.click("bot-create-submit");
  expect(ui.get("bot-create-submit").hasAttribute("disabled")).toBe(true);
  await fire(ui.get("bot-create-modal"), "onSubmit", { preventDefault() {} });
  expect(ui.writes).toEqual([{
    name: "A", description: "", icon_key: "bot", avatar_key: "kora-fox", model_id: "chat",
    soul_md: "Test instructions", visibility: "private", tools: [], rag_scope: { include_kb: true, include_erp: false },
  }]);
  await act(async () => ui.finish());
  await settle();
  expect(ui.created).toHaveBeenCalledOnce();
});
