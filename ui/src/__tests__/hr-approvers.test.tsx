import { expect, it, vi } from "vitest";
import { SetApproverLink } from "../components/SetApproverLink";
import { AuthContext, useAuthSession } from "../components/AuthGate";
import Approvers from "../routes/ops/Approvers";
import { fire, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...await original<typeof import("@tanstack/react-router")>(),
  Link: ({ children, to, hash }: { children: string; to: string; hash: string }) => <a href={`${to}#${hash}`}>{children}</a>,
}));

const person = (id: string, name: string, approver: string | null = null) =>
  ({ id, name, branch: "00001", approver_id: approver && "id-" + approver, approver_name: approver });
const approvers = ["Head", "Mali", "Noi"].map((name) => ({ id: "id-" + name, name }));
const before: Record<string, unknown> = { people: [person("id-Mali", "Mali"), person("id-Noi", "Noi"), person("id-Ton", "Ton", "Head")], approvers };

async function open(save: () => Response, locale: "th" | "en" = "en", list = before) {
  const posts: unknown[] = [];
  const ui = await mountAiPage(<Approvers settingsKey={["hr"]} />, async (url, init) => {
    expect(url).toBe("/api/v2/ops/hr/approvers");
    if (init?.method !== "POST") return json(list);
    posts.push(JSON.parse(String(init.body)));
    const result = save();
    if (result.ok) list = await result.clone().json();
    return result;
  }, () => localStorage.setItem("obserp:locale", locale));
  const tag = (name: string) => elements(ui.container).filter((e) => e.tagName === name);
  const button = (text: string) => tag("BUTTON").find((e) => e.textContent.startsWith(text)) as FakeElement;
  return { ...ui, posts, tag, button, text: () => ui.container.textContent,
    // The first input is the search box.
    tick: (i: number, checked = true) => fire(tag("INPUT")[i + 1], "onChange", { target: { checked } }),
    pick: (value: string) => fire(tag("SELECT")[0], "onChange", { target: { value } }) };
}

it("counts people without an approver and sets one for several at once", async () => {
  const ui = await open(() => json({ people: [person("id-Mali", "Mali", "Head"), person("id-Noi", "Noi", "Head"), person("id-Ton", "Ton", "Head")], approvers }));
  expect(ui.tag("SUMMARY")[0].textContent).toContain("2 without an approver");
  expect(ui.button("Select staff first").hasAttribute("disabled")).toBe(true);
  await ui.click(ui.button("Select those without an approver (2)"));
  // Nobody approves for themselves: the people being set are not offered.
  expect(ui.tag("OPTION").map((e) => e.textContent)).toEqual(["Choose an approver", "Head"]);
  await ui.pick("id-Head");
  await ui.click(ui.button("Save for 2 people"));
  expect(ui.posts).toEqual([{ employee_ids: ["id-Mali", "id-Noi"], approver_id: "id-Head" }]);
  expect(ui.text()).toContain("Head now approves for 2 people.");
  expect(ui.tag("SUMMARY")[0].textContent).toContain("Everyone has an approver");
});

it("leaves the viewer's own approver to somebody else, and says who can set it", async () => {
  const own = { ...person("id-Self", "Self"), own: true, ask: ["Mali", "Noi"] };
  const ui = await open(() => json({ error: "own_approver" }, 422), "en", { ...before, people: [own, person("id-Ton", "Ton")] });
  expect(ui.text()).toContain("You cannot set your own approver. Ask Mali or Noi.");
  expect(ui.tag("INPUT")[1].hasAttribute("disabled")).toBe(true);
  await ui.click(ui.button("Select those without an approver (1)"));
  await ui.pick("id-Head");
  await ui.click(ui.button("Save for 1 person"));
  expect(ui.posts).toEqual([{ employee_ids: ["id-Ton"], approver_id: "id-Head" }]);
  expect(ui.text()).toContain("You cannot set your own approver. Nothing was saved.");
});

it("says which branches are counted, and where a person outside them works", async () => {
  const list = { ...before, people: [person("id-Ton", "Ton", "Head")], every_branch: false, branches: ["Riverside"], elsewhere: [{ name: "Pim", branch: "Hilltop" }] };
  const ui = await open(() => json({}), "en", list);
  expect(ui.tag("SUMMARY")[0].textContent).toContain("Everyone in your branches has an approver");
  expect(ui.text()).toContain("Only the branches you look after are counted: Riverside");
  expect(ui.text()).not.toContain("Pim");
  const search = (value: string) => fire(ui.tag("INPUT")[0], "onChange", { target: { value } });
  await search("pim");
  expect(ui.text()).toContain("Works at Hilltop");
  expect(ui.text()).not.toContain("No matching name");
  await search("nobody");
  expect(ui.text()).toContain("No matching name");
});

it("drops a chosen approver who is then selected, and keeps the selection when a save is refused", async () => {
  const ui = await open(() => json({ error: "approver_unavailable" }, 422), "th");
  expect(ui.tag("SUMMARY")[0].textContent).toContain("ยังไม่มีผู้อนุมัติ 2 คน");
  await ui.pick("id-Mali");
  await ui.tick(0);
  expect(ui.button("บันทึกให้ 1 คน").hasAttribute("disabled")).toBe(true);
  await ui.tick(0, false);
  await ui.tick(2);
  await ui.click(ui.button("บันทึกให้ 1 คน"));
  expect(ui.posts).toEqual([{ employee_ids: ["id-Ton"], approver_id: "id-Mali" }]);
  expect(ui.text()).toContain("เลือกคนอื่น");
  expect(ui.button("บันทึกให้ 1 คน")).toBeDefined();
});

it.each([
  ["hr:access hr:edit", "no_manager", ["/hr#approvers"]],
  ["hr:access hr:edit", "approver_not_assigned", ["/hr#approvers"]],
  ["hr:access hr:edit", "no_lines", []],
  ["expenses:access", "no_manager", []],
])("with %s and %s links to %j", async (permissions, code, links) => {
  const As = () => <AuthContext.Provider value={{ ...useAuthSession(), session: { authenticated: true, role: "member", roles: ["member"], permissions: permissions.split(" ") } as never }}>
    <SetApproverLink error={{ code }} /></AuthContext.Provider>;
  const ui = await mountAiPage(<As />, () => json({}));
  expect(elements(ui.container).filter((e) => e.tagName === "A").map((e) => e.getAttribute("href"))).toEqual(links);
});
