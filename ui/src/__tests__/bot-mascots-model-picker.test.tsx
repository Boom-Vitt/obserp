import { readFileSync } from "node:fs";
import { act } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { json } from "./mountAiPage";
import { mountBotUi } from "./botChatFixture";
import { BotIcon } from "../components/ai/BotIcon";
import BotCreateModal from "../components/ai/BotCreateModal";
import BotInspectorDrawer from "../components/ai/BotInspectorDrawer";
import { MobileBotHub } from "../components/ai/MobileBotHub";
import { fire, settle } from "./fakeDom";

const mascots = ["orbi-eye", "luma-owl", "kora-fox", "veda-cat", "nori-bear", "pico-bird", "taro-turtle", "spark-bot"];
it("renders only allowlisted, self-contained original SVG badges", () => {
  for (const avatarKey of mascots) {
    const svg = readFileSync(new URL(`../../public/mascots/${avatarKey}.svg`, import.meta.url), "utf8");
    expect(svg.length).toBeLessThan(3072);
    expect(svg).toContain('viewBox="0 0 64 64"');
    expect(svg).toContain("<title>");
    expect(svg).not.toMatch(/script|href|font-family/i);
    expect(renderToStaticMarkup(<BotIcon avatarKey={avatarKey} />)).toContain(`/mascots/${avatarKey}.svg`);
  }
  expect(renderToStaticMarkup(<BotIcon avatarKey="../bad" iconKey="monogram" name="Ada" />)).toContain(">A<");
});

const bot = {
  id: "b",
  name: "Ada",
  description: "",
  icon_key: "bot",
  slug: "knowledge-sop",
  pinned: true,
  can_manage: true,
  revision: 2,
  soul_md: "",
  tools: [],
};
const noop = () => {};
it("shows the system mascot on pinned and sidebar rows", async () => {
  const { tags } = await mountBotUi(<MobileBotHub enabled activeBotId="b" onOpenBot={noop} onNewChat={noop} />, () =>
    json({ items: [bot] }),
  );
  expect(tags("IMG").map((img) => img.getAttribute("src"))).toEqual(Array(2).fill("/mascots/luma-owl.svg"));
});

it.each(["POST", "PATCH"])("merges installed and catalog models and saves the selected pair on %s", async (method) => {
  const writes: unknown[] = [];
  const { tags, get, change, doc, click } = await mountBotUi(
    method === "POST" ? <BotCreateModal onClose={noop} onCreated={noop} /> : <BotInspectorDrawer botId="b" onClose={noop} />,
    (url, init) => {
      if (url === "/api/v2/ai/models") return json({ installed: [{ id: "live-1", name: "Live" }] });
      if (url.endsWith("/catalog")) return json({ models: [{ name: "catalog-1" }], tools: [] });
      if (init.method === method) writes.push(JSON.parse(String(init.body)));
      return json({ item: bot });
    },
  );
  expect(doc.body.textContent).toContain("catalog-1");
  expect(doc.body.textContent).toContain("Live");
  expect(tags("IMG").filter((img) => img.parentNode?.nodeName === "LABEL")).toHaveLength(8);
  await change("bot-model", "live-1");
  await fire(get("mascot-kora-fox"), "onChange");
  if (method === "POST") {
    await fire(tags("INPUT")[0], "onChange", { target: { value: "Ada" } });
    await fire(tags("FORM")[0], "onSubmit", { preventDefault() {} });
  } else await click("bot-soul-save");
  expect(writes).toEqual([expect.objectContaining({ name: "Ada", avatar_key: "kora-fox", model_id: "live-1" })]);
});

it("merges capability evidence before offering chat models, without guessing from names", async () => {
  const { get, doc } = await mountBotUi(<BotCreateModal onClose={noop} onCreated={noop} />, (url) =>
    url.endsWith("/catalog")
      ? json({ tools: [], models: [
          { name: "vectors", capabilities: ["embedding"] },
          { name: "also-vectors", capabilities: ["embeddings"] },
          { name: "installed-vectors" },
          { name: "embed-in-name", capabilities: ["embedding", "completion"] },
          { name: "chat-role", capabilities: ["embedding"] },
          { name: "undocumented", capabilities: null },
        ] })
      : json({ installed: [
          { id: "vectors" },
          { id: "installed-vectors", role: "embedding" },
          { id: "chat-role", name: "Chat model", role: "chat" },
          { id: "live-only", role: "embedding" },
          { id: "other", role: "ocr" },
        ] }),
  );
  expect(get("bot-model").childNodes.map((n) => n.textContent)).toEqual([
    "ค่าเริ่มต้นของระบบ (อัตโนมัติ)", "embed-in-name", "Chat model", "undocumented",
  ]);
  expect(doc.body.textContent).toContain("Embedding");
});

it.each(["vectors", "missing"])("shows a stale model %s as unavailable without auto-changing it", async (model_id) => {
  const { tags, change, get } = await mountBotUi(<BotInspectorDrawer botId="b" onClose={noop} />, (url) => {
    if (url.endsWith("/catalog")) return json({ tools: [], models: [{ name: "vectors", capabilities: ["embedding"] }] });
    if (url.endsWith("/models")) return json({ models: [{ name: "replacement", capabilities: ["completion"] }] });
    return json({ item: { ...bot, model_id } });
  });
  const current = tags("OPTION").find((o) => o.getAttribute("value") === model_id);
  expect(current?.hasAttribute("disabled")).toBe(true);
  expect(current?.textContent).toContain("ไม่พร้อมใช้งาน");
  await change("bot-model", "replacement");
  expect(get("bot-model").childNodes.map((n) => n.textContent)).toEqual(["ค่าเริ่มต้นของระบบ (อัตโนมัติ)", "replacement"]);
});

it("keeps automatic selection when no live or catalog chat choices remain", async () => {
  const { get, doc } = await mountBotUi(<BotCreateModal onClose={noop} onCreated={noop} />, (url) =>
    url.endsWith("/catalog") ? json({ tools: [], models: [] }) : json({ models: [{ name: "only", capabilities: ["embedding"] }] }),
  );
  expect(get("bot-model").childNodes.map((n) => n.textContent)).toEqual(["ค่าเริ่มต้นของระบบ (อัตโนมัติ)"]);
  expect(doc.body.textContent).toContain("ไม่มีโมเดลสนทนาให้เลือก");
});

it("invalidates a draft if later metadata rules out its choice, until the user selects again", async () => {
  const { client, change, get } = await mountBotUi(<BotCreateModal onClose={noop} onCreated={noop} />, (url) =>
    url.endsWith("/catalog") ? json({ tools: [], models: [{ name: "temporary" }] }) : json({ installed: [] }),
  );
  let validation = "";
  Object.assign(get("bot-model"), { setCustomValidity: (message: string) => { validation = message; } });
  await change("bot-model", "temporary");
  expect(validation).toBe("");
  await act(async () => {
    client.setQueryData(["ai-bots", "models"], [{ id: "temporary", role: "embedding" }]);
  });
  await settle();
  expect(validation).toContain("เลือกโมเดล");
  await change("bot-model", "");
  expect(validation).toBe("");
});

it("describes the intended audience without assigning roles or branches in the draft", async () => {
  const writes: unknown[] = [];
  const { tags, doc } = await mountBotUi(<BotCreateModal onClose={noop} onCreated={noop} />, (url, init) => {
    if (url.endsWith("/catalog")) return json({ tools: [], models: [], can_publish: true, kb_departments: [{ id: "kb", name: "KB only" }] });
    if (init.method === "POST") writes.push(JSON.parse(String(init.body)));
    return json({ item: bot });
  });
  const visibility = tags("SELECT")[1];
  const hint = () => tags("P").find((el) => el.getAttribute("id") === visibility.getAttribute("aria-describedby"))?.textContent;
  expect(hint()).toContain("ส่วนตัว");
  for (const [value, audience] of [["org", "ทั้งองค์กร"], ["roles", "ยังไม่ได้ระบุบทบาท"], ["branches", "ยังไม่ได้ระบุสาขา"]]) {
    await fire(visibility, "onChange", { target: { value } });
    expect(hint()).toContain(audience);
    expect(hint()).toContain("หน้านี้ยังยืนยันไม่ได้ว่าใครเข้าถึงบอทได้");
    expect(hint()).toContain("สิทธิ์เข้าถึง");
    expect(doc.body.textContent).not.toContain("KB only");
  }
  expect(writes).toEqual([]);
  await fire(tags("INPUT")[0], "onChange", { target: { value: "Ada" } });
  await fire(tags("FORM")[0], "onSubmit", { preventDefault() {} });
  expect(writes).toEqual([{
    name: "Ada", description: "", icon_key: "bot", avatar_key: "orbi-eye", soul_md: expect.any(String),
    visibility: "branches", tools: [], rag_scope: { include_kb: true, include_erp: false },
  }]);
});

it("keeps the private-only menu and omits permission review when publishing is unavailable", async () => {
  const { tags, doc } = await mountBotUi(<BotCreateModal onClose={noop} onCreated={noop} />, () =>
    json({ tools: [], models: [], can_publish: false }),
  );
  expect(tags("SELECT")[1].childNodes.map((o) => o.textContent)).toEqual(["ส่วนตัว (เฉพาะฉัน)"]);
  expect(doc.body.textContent).toContain("หน้านี้ยังยืนยันไม่ได้ว่าใครเข้าถึงบอทได้");
  expect(doc.body.textContent).not.toContain("สิทธิ์เข้าถึง");
});
