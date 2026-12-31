import { expect, it } from "vitest";
import { AiTeamPanel } from "../components/access/AiTeamPanel";
import { fire } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

it("assigns an approved assistant profile without exposing team administration", async () => {
  const changes: unknown[] = [];
  const ui = await mountAiPage(<AiTeamPanel th />, (url, init) => {
    expect(url).toBe("/api/v2/workspace/custom-roles/ai-team");
    if (init?.method === "POST") {
      changes.push(JSON.parse(String(init.body)));
      return json({ ok: true });
    }
    return json({
      owner: false,
      members: [{ id: "recipient", name: "Pat", eligible: true, baseline: true, assigned: [], fixed: [] }],
      profiles: [{ id: "specialist", name_th: "คลัง", approved: true, bots: ["Stock"], tools: ["list_stock"] }],
    });
  });
  const field = (tag: string) => elements(ui.container).find(el => el.nodeName === tag)!;
  await fire(field("SELECT"), "onChange", { target: { value: "recipient" } });
  expect(ui.container.textContent).toContain("Stock, list_stock");
  expect(ui.container.textContent).not.toContain("สมาชิกทีม AI มีสิทธิ์");
  await fire(field("INPUT"), "onChange");
  expect(changes).toEqual([{ action: "assign", target: "recipient", profile: "specialist", enabled: true }]);
});

it("renders no membership data without authority", async () => {
  const ui = await mountAiPage(<AiTeamPanel th />, () => json({}));
  expect(ui.container.textContent).toBe("");
});
