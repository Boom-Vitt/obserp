import { act, useState } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { mountBotUi } from "./botChatFixture";
import { AuthContext } from "../components/AuthGate";
import AiChat from "../components/ai/AiChat";
import { botsQueryKey, getActiveBotId, OpenBotShellContext, setActiveBotId } from "../lib/aiBotsApi";
import { settle } from "./fakeDom";
import { elements, json } from "./mountAiPage";

const sales = { id: "sales", name: "ผู้ช่วยฝ่ายขาย", model_id: "local-sales:8b", avatar_key: "kora-fox" };
const general = { id: "general", name: "General assistant", is_system_default: true, avatar_key: "orbi-eye" };

afterEach(async () => {
  await act(async () => setActiveBotId(null));
  await settle();
});

async function panel(en = false, selected: string | null = sales.id, restore = false) {
  const close = vi.fn();
  let fail = false;
  function Overlay() {
    const [shell, setShell] = useState(false);
    const [allowed, setAllowed] = useState(true);
    return (
      <AuthContext.Provider value={{
        status: "authenticated", ready: true, signOut: async () => {}, clearLanding() {}, landing: false,
        session: { authenticated: true, org_id: "current", permissions: allowed ? ["assistant:access"] : ["kb:ask"] },
      }}>
        <button data-testid="switch-shell" onClick={() => setShell(!shell)} />
        <button data-testid="restrict" onClick={() => setAllowed(false)} />
        <OpenBotShellContext.Provider value={shell}>
          <AiChat variant="panel" contextHint={shell ? "/erp" : "/"} onClose={close} />
        </OpenBotShellContext.Provider>
      </AuthContext.Provider>
    );
  }
  const ui = await mountBotUi(<Overlay />, url => {
    if (url.endsWith("/ai/bots")) return fail ? json({}, 403) : json({ org_id: "current", items: [general, sales] });
    if (url.includes("?id=thread")) return json({ item: { id: "thread", bot_id: sales.id, messages: [{ role: "user", content: "Previous question" }] } });
  }, () => {
    setActiveBotId(selected);
    if (en) localStorage.setItem("obserp:locale", "en");
    if (restore) localStorage.setItem("obserp.ai.erp_conversation_id:sales", "thread");
  });
  return {
    ...ui, close, head: () => ui.get("ai-chat-head"),
    failRefresh: async () => {
      fail = true;
      await act(async () => { await ui.client.invalidateQueries({ queryKey: botsQueryKey }); });
      await settle();
    },
  };
}

it.each([false, true])("names the selected bot and its configuration, retaining the drawer controls and disclosure (en=%s)", async en => {
  const ui = await panel(en);
  expect(ui.tags("H2").map(h => h.textContent)).toEqual([sales.name]);
  expect(ui.head().textContent).toContain(en ? "Configured model" : "โมเดลที่ตั้งค่าไว้");
  expect(ui.head().textContent).toContain(sales.model_id);
  expect(ui.get("kb-processing-place").textContent).toBe(en ? "Processed on this device" : "ประมวลผลบนเครื่องนี้");
  expect(ui.get("ai-panel-close").getAttribute("aria-label")).toBe(en ? "Close AI chat" : "ปิดแชท AI");
  await ui.click("ai-history-toggle");
  expect(ui.get("ai-history-toggle").getAttribute("aria-expanded")).toBe("true");
  await ui.click("kb-new-chat");
  await ui.click("ai-panel-close");
  expect(ui.close).toHaveBeenCalledOnce();

  await act(async () => setActiveBotId(general.id));
  await settle();
  expect(ui.head().textContent).toContain(general.name);
  expect(ui.head().textContent).toContain(en ? "System default" : "ค่าเริ่มต้นของระบบ");
  expect(ui.head().textContent).not.toContain(sales.model_id);
  expect(ui.fetcher.mock.calls.filter(([url]) => url.endsWith("/ai/bots"))).toHaveLength(1);
  expect(ui.fetcher.mock.calls.some(([url]) => /\/(models|ask|chat)(\?|$)/.test(url))).toBe(false);
});

it.each([null, "removed"])("never presents a resolver fallback as the chat selection (%s)", async id => {
  const ui = await panel(true, id);
  expect(getActiveBotId()).toBe(id);
  expect(ui.head().textContent).not.toContain(general.name);
  expect(elements(ui.head()).some(e => e.tagName === "IMG")).toBe(false);
  expect(ui.head().textContent).toContain("Not reported");
});

it.each(["removed", "archived", "other org", "foreign bot", "restricted", "failed refresh"])("drops the name, model and badge when access changes (%s)", async reason => {
  const ui = await panel();
  expect(ui.head().textContent).toContain(sales.name);
  if (reason === "restricted") await ui.click("restrict");
  else if (reason === "failed refresh") await ui.failRefresh();
  else {
    const items = reason === "removed" ? [general] : [{
      ...sales, archived_at: reason === "archived" ? "2026-01-01" : undefined,
      org_id: reason === "foreign bot" ? "old" : "current",
    }];
    await act(async () => {
      ui.client.setQueryData(botsQueryKey, { items, org_id: reason === "other org" ? "old" : "current" });
    });
    await settle();
  }
  expect(ui.head().textContent).not.toContain(sales.name);
  expect(ui.head().textContent).not.toContain(sales.model_id);
  expect(elements(ui.head()).some(e => e.tagName === "IMG")).toBe(false);
  expect(getActiveBotId()).toBe(sales.id);
});

it("keeps an unassigned bot-only session out of the drawer", async () => {
  const ui = await mountBotUi(
    <AuthContext.Provider value={{
      status: "authenticated", ready: true, signOut: async () => {}, clearLanding() {}, landing: false,
      session: { authenticated: true, bot_only_mode: true, permissions: [] },
    }}>
      <AiChat variant="panel" />
    </AuthContext.Provider>,
    () => json({ items: [] }), () => setActiveBotId(sales.id),
  );
  expect(ui.find("bot-assignment-empty")).toBeTruthy();
  expect(ui.find("ai-chat-head")).toBeNull();
  expect(ui.find("kb-input")).toBeNull();
});

it.each([false, true])("leaves page heading and shell suppression unchanged (shell=%s)", async shell => {
  const ui = await mountBotUi(
    <OpenBotShellContext.Provider value={shell}><AiChat variant="page" /></OpenBotShellContext.Provider>,
    url => url.endsWith("/ai/bots") ? json({ items: [sales] }) : undefined,
    () => setActiveBotId(sales.id),
  );
  expect(ui.get("page-title").textContent).toBe("ถาม AI");
  expect(!!ui.find("ai-chat-head")).toBe(!shell);
  expect(ui.find("ai-chat-head")?.textContent ?? "").not.toContain(sales.model_id);
});

it("keeps the same input and draft across shell changes and wraps long refreshed labels", async () => {
  const ui = await panel(false, sales.id, true);
  const input = ui.get("kb-input");
  await ui.change("kb-input", "คำถามที่ยังไม่ส่ง");
  const requests = ui.fetcher.mock.calls.length;
  const name = "ฝ่ายขาย".repeat(12) + "Assistant".repeat(8);
  const model = "configured-model-".repeat(7);
  await act(async () => {
    ui.client.setQueryData(botsQueryKey, { org_id: "current", items: [{ ...sales, name, model_id: model }] });
  });
  await settle();
  for (let i = 0; i < 2; i++) {
    await ui.click("switch-shell");
    expect(ui.get("kb-input") === input).toBe(true);
    expect((input as unknown as HTMLTextAreaElement).value).toBe("คำถามที่ยังไม่ส่ง");
    expect(ui.container.textContent).toContain("Previous question");
    expect(ui.head().textContent).toContain(name);
    expect(ui.head().textContent).toContain(model);
    expect(ui.head().style.flexWrap).toBe("wrap");
    const identity = ui.get("kb-processing-place").parentNode;
    expect(elements(ui.head()).find(e => e === identity)?.getAttribute("class")).toContain("wrap-anywhere");
    expect(ui.head().contains(ui.get("ai-panel-close"))).toBe(true);
  }
  expect(ui.fetcher.mock.calls).toHaveLength(requests);
});
