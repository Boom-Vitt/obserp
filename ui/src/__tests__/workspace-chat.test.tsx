import { expect, it } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { ChatPage } from "../routes/workspace";
import { fire, settle, type FakeElement } from "./fakeDom";
import { json, mountAiPage } from "./mountAiPage";

const path = "/api/v2/workspace/chat";
const teams = [
  { id: "one", kind: "public", name: "general", joined: true },
  { id: "two", kind: "private", name: "Ops", joined: true },
  { id: "three", kind: "group", name: "Ops", joined: true },
  { id: "four", kind: "public", name: "Desk", joined: false },
];
const people = [{ id: "desk-001", name: "Pim" }, { id: "desk-002", name: "Pim" }];
const dm = { id: "pair", kind: "dm", peer_id: people[0].id, name: "Pim", joined: true };
const directory = (channels = teams) => json({ user_id: "me", channels, people });
const history = (channel_id: string, body = "history-" + channel_id) => json({
  org_id: "org", items: [{ id: "msg", channel_id, body, author_name: "Dae" }],
});
const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });
const value = (el: FakeElement) => (el as unknown as HTMLInputElement).value;
const room = (url: string) => new URL(url, "https://test.invalid").searchParams.get("channel_id")!;
function pending() {
  let resolve!: (response: Response) => void;
  const promise = new Promise<Response>(done => { resolve = done; });
  return { resolve, promise };
}

it("keeps drafts, history, a late send and its private AI reply in their original rooms", async () => {
  const read = pending(), send = pending(), answer = pending();
  const sent: unknown[] = [];
  const ui = await mountAiPage(<ChatPage />, (url, init) => {
    if (url === path + "/channels") return directory();
    if (url === "/api/v2/ai/kb/ask") return answer.promise;
    if (init?.method === "POST") {
      sent.push(JSON.parse(String(init.body)));
      return send.promise;
    }
    if (room(url) === "two") return read.promise;
    return history(room(url));
  });
  expect(ui.get("chat-channel").textContent).toContain("Ops · two");
  expect(ui.get("chat-channel").textContent).toContain("Ops · hree");
  await change(ui.get("chat-body"), "draft one");
  await change(ui.get("chat-channel"), "two");
  expect(ui.container.textContent).not.toContain("history-one");
  expect(ui.find("chat-send")).toBeNull();
  await change(ui.get("chat-channel"), "three");
  read.resolve(history("two"));
  await settle();
  expect(ui.get("chat-history").textContent).toContain("history-three");
  expect(ui.container.textContent).not.toContain("history-two");
  expect(value(ui.get("chat-body"))).toBe("");
  await change(ui.get("chat-body"), "@AI deadline");
  await ui.click("chat-send");
  expect(sent).toEqual([{ channel_id: "three", body: "@AI deadline" }]);
  await change(ui.get("chat-channel"), "one");
  send.resolve(json({ item: { channel_id: "three", author_id: "me" } }, 201));
  await settle();
  answer.resolve(json({ answer: "Personal answer", citations: [] }));
  await settle();
  expect(value(ui.get("chat-body"))).toBe("draft one");
  expect(ui.find("chat-ai-replies")).toBeNull();
  await change(ui.get("chat-channel"), "three");
  expect(ui.get("chat-ai-replies").textContent).toContain("Personal answer");
  expect(value(ui.get("chat-body"))).toBe("");
});

it("opens by staff ID, matches an existing DM and never follows a late open across selections", async () => {
  let visible = false;
  const opening = pending();
  const posts: unknown[] = [];
  const ui = await mountAiPage(<ChatPage />, (url, init) => {
    if (url === path + "/channels") return directory(visible ? [...teams, dm] : teams);
    if (url === path + "/open") {
      posts.push(JSON.parse(String(init?.body)));
      return opening.promise;
    }
    return history(room(url));
  });
  expect(ui.get("chat-person").textContent).toContain("Pim · -001");
  await change(ui.get("chat-person"), people[0].id);
  expect(posts).toEqual([]);
  expect(ui.find("chat-history")).toBeNull();
  await ui.click("chat-open");
  expect(posts).toEqual([{ user_id: "desk-001" }]);
  await change(ui.get("chat-person"), people[1].id);
  visible = true;
  opening.resolve(json({ channel_id: dm.id }));
  await settle();
  expect(ui.get("chat-recipient").textContent).toContain("Pim · -002");
  expect(ui.find("chat-history")).toBeNull();
  await change(ui.get("chat-person"), people[0].id);
  expect(ui.get("chat-history").textContent).toContain("history-pair");
  expect(posts).toHaveLength(1);
});

it("requires explicit public join and hides history and the composer after the directory revokes access", async () => {
  let joined = false, denied = false;
  const posts: unknown[] = [];
  const ui = await mountAiPage(<ChatPage />, (url, init) => {
    if (url === path + "/channels") return denied ? json({}, 403) : directory(teams.map(c => ({ ...c, joined: joined || c.joined })));
    if (url === path + "/open") {
      posts.push(JSON.parse(String(init?.body)));
      joined = true;
      return json({ channel_id: "four" });
    }
    return history(room(url));
  });
  await change(ui.get("chat-channel"), "four");
  expect(ui.find("chat-send")).toBeNull();
  expect(posts).toHaveLength(0);
  await ui.click("chat-open");
  expect(posts).toEqual([{ channel_id: "four" }]);
  expect(ui.get("chat-history").textContent).toContain("history-four");
  denied = true;
  await ui.click("chat-refresh");
  expect(ui.container.textContent).not.toContain("history-four");
  expect(ui.find("chat-body")).toBeNull();
  expect(ui.find("chat-person")).toBeNull();
});

it("fails closed on mixed room responses and removal instead of choosing another team", async () => {
  let removed = false;
  const ui = await mountAiPage(<ChatPage />, url => url.endsWith("/channels")
    ? directory(removed ? teams.slice(1) : teams) : history("two", "different room"));
  expect(ui.container.textContent).not.toContain("different room");
  expect(ui.find("chat-body")).toBeNull();
  removed = true;
  await ui.click("chat-refresh");
  expect(ui.find("chat-history")).toBeNull();
  expect(ui.find("chat-send")).toBeNull();
  expect(ui.fetcher.mock.calls.filter(([url]) => url.includes("channel_id=two"))).toHaveLength(0);
});

function session(permissions: string[]) {
  return <AuthContext.Provider value={{ status: "authenticated", ready: true,
    session: { authenticated: true, user_id: "me", org_id: "org", role: "member", permissions },
    signOut: async () => {}, landing: false, clearLanding: () => {} }}><ChatPage /></AuthContext.Provider>;
}

it("never fetches people without chat access and never offers a write with read-only access", async () => {
  const denied = await mountAiPage(session([]), () => json({}, 403));
  expect(denied.fetcher).not.toHaveBeenCalled();
  const reader = await mountAiPage(session(["chat:access"]), url => url.endsWith("/channels") ? directory([...teams, dm]) : history(room(url)));
  expect(reader.get("chat-history").textContent).toContain("history-one");
  expect(reader.find("chat-body")).toBeNull();
  await change(reader.get("chat-channel"), "four");
  expect(reader.find("chat-open")).toBeNull();
  expect(reader.fetcher.mock.calls.every(([, init]) => !init?.method)).toBe(true);
});

it("hides other identities' data when an account or workspace no longer matches", async () => {
  const stale = await mountAiPage(session(["chat:access", "chat:create"]), () => json({ user_id: "other", channels: teams, people }));
  expect(stale.find("chat-person")).toBeNull();
  const foreign = await mountAiPage(session(["chat:access", "chat:create"]), url => url.endsWith("/channels")
    ? directory() : json({ org_id: "another", items: [{ channel_id: "one", body: "elsewhere" }] }));
  expect(foreign.container.textContent).not.toContain("elsewhere");
  expect(foreign.find("chat-send")).toBeNull();
});

it("blocks the composer after a rejected send and checks current access before offering the draft again", async () => {
  const writes: unknown[] = [];
  const ui = await mountAiPage(<ChatPage />, (url, init) => {
    if (url.endsWith("/channels")) return directory();
    if (init?.method === "POST") {
      writes.push(JSON.parse(String(init.body)));
      return json({}, 403);
    }
    return history(room(url));
  });
  await change(ui.get("chat-body"), "hold");
  await ui.click("chat-send");
  expect(ui.find("chat-body")).toBeNull();
  expect(ui.find("chat-history")).toBeNull();
  expect(ui.find("chat-send-retry")).toBeNull();
  await ui.click("chat-refresh");
  expect(value(ui.get("chat-body"))).toBe("hold");
  expect(writes).toEqual([{ channel_id: "one", body: "hold" }]);
});

it("does not offer a default channel in a new workspace without rooms or colleagues", async () => {
  const ui = await mountAiPage(<ChatPage />, () => json({ user_id: "me", channels: [], people: [] }));
  expect(ui.get("chat-channel").hasAttribute("disabled")).toBe(true);
  expect(ui.get("chat-person").hasAttribute("disabled")).toBe(true);
  expect(ui.find("chat-send")).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
});
