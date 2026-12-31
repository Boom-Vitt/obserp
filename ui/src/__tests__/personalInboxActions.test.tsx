import { act, useState } from "react";
import { expect, it } from "vitest";
import PersonalInbox from "../components/ai/PersonalInbox";
import RoutineSchedule from "../components/ai/RoutineSchedule";
import SelfServicePage from "../routes/self-service";
import { FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const bots = [{id:"a",name:"One"},{id:"b",name:"Two"}];

it("deduplicates receipts, never opens supplied links, and only marks notifications read", async () => {
  const posts: unknown[] = [];
  const row = {id:"one",kind:"notification",title:"Note",link:"https://example.org",created_at:"2026-01-01T00:00Z"};
  const ui = await mountAiPage(<PersonalInbox th={false} bots={bots} harness={false}/>, (url,init) => {
    if (init?.method === "POST") {
      posts.push([url,JSON.parse(String(init.body))]);
      return json({ok:true});
    }
    return json({items:[row,{...row, read_at:posts.length ? row.created_at : undefined},{...row,kind:"work"}]});
  }, () => Object.assign(FakeElement.prototype,{showModal(){}}));
  const body = ui.container.ownerDocument!.body;
  expect(body.textContent).toBe("2");
  await ui.click(elements(body).find(e => e.getAttribute("aria-haspopup") === "dialog")!);
  expect(elements(body).some(e => e.tagName === "A")).toBe(false);
  await ui.click(elements(body).find(e => e.tagName === "BUTTON" && e.textContent === "Mark as read")!);
  expect(posts).toEqual([["/api/v2/ai/inbox/read",{id:"one"}]]);
  expect(body.textContent).toContain("0 unread · 1 pending task");
});

it.each([true, false])("keeps leave and overtime decisions separate from tasks and AI requests (Thai: %s)", async th => {
  const row = { id: "one", kind: "notification", title: "HR", link: "/self-service", created_at: "2026-01-01T00:00Z" };
  const items = [row];
  const ui = await mountAiPage(<PersonalInbox th={th} bots={[]} harness={false} leave={() => {}}/>, () => json({ items }),
    () => Object.assign(FakeElement.prototype, { showModal() {} }));
  const body = ui.container.ownerDocument!.body;
  const trigger = elements(body).find(e => e.getAttribute("aria-haspopup") === "dialog")!;
  await ui.click(trigger);
  expect(trigger.getAttribute("aria-label")).not.toMatch(/รอดำเนินการ 0|0 pending/);
  expect(body.textContent).toContain(th ? "กด “เปิดคำขอ” เพื่อดูรายการที่ยังรอคุณพิจารณาและสถานะคำขอของคุณ" : "Open requests to see decisions still waiting for you and the status of your own requests.");
  items.push({ ...row, kind: "approval", link: "/ai" }, { ...row, kind: "work", link: "" });
  await ui.click(trigger);
  const summary = th ? "ยังไม่อ่าน 1 · งานค้าง 1 · คำขอ AI รออนุมัติ 1" : "1 unread · 1 pending task · 1 AI request awaiting approval";
  expect(trigger.getAttribute("aria-label")).toContain(summary);
  expect(body.textContent).toContain(summary);
  expect(trigger.textContent).toBe("3");
});

it("refreshes decisions and personal requests in place when opening a notification", async () => {
  const items = [{ id: "one", kind: "notification", title: "HR", link: "/self-service", created_at: "2026-12-20T00:00Z" }];
  const request = { id: "mine", kind: "leave", date: "2026-12-29", days: 1 };
  let status = "PENDING";
  let opened = 0;
  const ui = await mountAiPage(<>
    <PersonalInbox th={false} bots={[]} harness={false} leave={() => opened++}/>
    <SelfServicePage />
  </>, url => {
    if (url.endsWith("/ai/inbox")) return json({ items });
    expect(url).toBe("/api/v2/erp/ess/me");
    if (status === "denied") return json({ error: "forbidden" }, 403);
    return json({ requests: [{ ...request, status }],
      decisions: status === "PENDING" ? [] : [{ ...request, id: "other", name: "Test colleague" }] });
  }, () => {
    localStorage.setItem("obserp:locale", "en");
    Object.assign(FakeElement.prototype, { showModal() {}, close() {} });
  });
  const body = ui.container.ownerDocument!.body;
  const openRequests = async () => {
    await ui.click(elements(body).find(e => e.getAttribute("aria-haspopup") === "dialog")!);
    await ui.click(elements(body).find(e => e.tagName === "BUTTON" && e.textContent === "Open requests")!);
  };
  const date = () => elements(ui.container).find(e => e.tagName === "INPUT") as FakeElement & { value: string };
  await fire(date(), "onChange", { target: { value: "2026-12-30" } });
  expect(ui.container.textContent).toContain("Cancel request");
  status = "APPROVED";
  await openRequests();
  expect(opened).toBe(1);
  expect(ui.container.textContent).toContain("Test colleague");
  expect(ui.container.textContent).toContain("Approved");
  expect(ui.container.textContent).not.toContain("Cancel request");
  expect(date().value).toBe("2026-12-30");
  status = "denied";
  await openRequests();
  expect(ui.container.textContent).not.toMatch(/Test colleague|Approved/);
  expect(ui.container.textContent).toContain("Try again");
  expect(ui.fetcher.mock.calls.every(([, init]) => !init?.method)).toBe(true);
});

it("counts waiting work, not sign-ins, and marks everything on the screen read at once", async () => {
  const posts: unknown[] = [];
  let read = false;
  const row = (id: string, event: string, created_at: string) => ({id, event, kind:"notification", title:"Note", created_at, ...(read && {read_at: created_at})});
  const ui = await mountAiPage(<PersonalInbox th={false} bots={[]} harness={false} workWaiting={12} myWork={() => {}}/>, (url,init) => {
    if (init?.method === "POST") {
      posts.push([url,JSON.parse(String(init.body))]);
      read = true;
      return json({ok:true});
    }
    return json({items:[row("a","new_sign_in","2026-12-20T03:00:00.123456+00:00"), row("b","ticket_assigned","2026-12-20T02:00:00+00:00"), row("c","work_queued","2026-12-20T01:00:00+00:00")]});
  }, () => Object.assign(FakeElement.prototype,{showModal(){}}));
  const body = ui.container.ownerDocument!.body;
  expect(body.textContent).toBe("13");
  await ui.click(elements(body).find(e => e.getAttribute("aria-haspopup") === "dialog")!);
  expect(body.textContent).toContain("3 unread · 12 pending tasks");
  expect(body.textContent).toContain("My work: 12 waiting for you");
  await ui.click(elements(body).find(e => e.textContent === "Mark all read (3)")!);
  expect(posts).toEqual([["/api/v2/ai/inbox/read-all",{until:"2026-12-20T03:00:00.123456+00:00"}]]);
  expect(body.textContent).toContain("0 unread · 12 pending tasks");
  expect(body.textContent).not.toContain("Mark all read");
});

it("retains the selected bot and idempotency key on retry, without sending actor data", async () => {
  const saves: unknown[] = [];
  const ui = await mountAiPage(<RoutineSchedule th={false} bots={bots} initial={{bot:"b"}} items={[]} harness={false}
    date={String} refresh={async () => {}}/>, (url,init) => {
    expect(url).toBe("/api/v2/ai/routines");
    saves.push(JSON.parse(String(init?.body)));
    return json({},saves.length === 1 ? 503 : 200);
  });
  const button = (text:string) => elements(ui.container).find(e => e.tagName === "BUTTON" && e.textContent.includes(text))!;
  await ui.click(button("New routine"));
  await fire(elements(ui.container).find(e => e.tagName === "INPUT")!,"onChange",{target:{value:"Brief"}});
  await ui.click(button("Save"));
  await ui.click(button("Save"));
  expect(saves).toHaveLength(2);
  expect(saves[0]).toEqual({bot_id:"b",id:expect.any(String),title:"Brief",kind:"briefing",cadence:"daily",next_run_at:expect.any(String)});
  expect(saves[1]).toEqual(saves[0]);
});

it("preserves the original routine on Back, failed saves and stale edits", async () => {
  const routine = {id:"original",revision:"v1",bot_id:"b",title:"Before",kind:"due" as const,cadence:"daily" as const,
    next_run_at:new Date(Date.now()+3600000).toISOString(),enabled:true};
  const posts: unknown[] = [];
  const ui = await mountAiPage(<RoutineSchedule th={false} bots={bots} initial={{bot:"b"}} items={[routine]} harness={false}
    date={String} refresh={async () => {}}/>, (url,init) => {
    posts.push([url, JSON.parse(String(init?.body))]);
    return json({}, posts.length === 1 ? 503 : 409);
  });
  const button = (name:string) => elements(ui.container).find(e => e.tagName === "BUTTON" && e.textContent === name)!;
  await ui.click(button("Reschedule"));
  await ui.click(button("Back"));
  await ui.click(button("Reschedule"));
  expect(posts).toEqual([]);
  await ui.click(button("Save"));
  expect(ui.container.textContent).toContain("Result unknown");
  await fire(elements(ui.container).find(e => e.tagName === "INPUT")!,"onChange",{target:{value:"After"}});
  await ui.click(button("Save"));
  expect(ui.container.textContent).toContain("Schedule changed");
  expect(posts).toEqual(["Before","After"].map(title => ["/api/v2/ai/routines",
    {id:"original",revision:"v1",bot_id:"b",title,kind:"due",cadence:"daily",next_run_at:expect.any(String)}]));
  await ui.click(button("Back"));
  expect(ui.container.textContent).toContain("Before");
});

it.each([["b","r",true],["a","r",false],["b","other",false]] as const)("checks the assigned assistant and digest for %s / %s", async (bot,id,valid) => {
  const opened: string[] = [];
  const row = {id:"delivery",kind:"routine",bot_id:"b",routine_id:"r",title:"Private",link:"https://example.org",created_at:"2026-01-01T00:00Z"};
  const ui = await mountAiPage(<PersonalInbox th={false} bots={bots} harness={false} openAssistant={id => opened.push(id)}
    routineSearch={`?bot_id=${bot}&routine_id=${id}`}/>, () => json({items:[row]}),
    () => Object.assign(FakeElement.prototype,{showModal(){},close(){}}));
  expect(opened).toEqual(valid ? ["b"] : []);
  const body = ui.container.ownerDocument!.body;
  await ui.click(elements(body).find(e => e.getAttribute("aria-haspopup") === "dialog")!);
  await ui.click(elements(body).find(e => e.tagName === "BUTTON" && e.textContent === "Open assistant")!);
  expect(opened).toEqual(valid ? ["b","b"] : ["b"]);
  expect(ui.fetcher.mock.calls.every(([url,init]) => url.endsWith("/ai/inbox") && !init?.method)).toBe(true);
});

it("sends only fresh counts and resets native consent across session changes", async () => {
  const notices: {action:string; scope?:string}[] = [];
  const rows = [{id:"old",title:"Private",kind:"routine",created_at:"2026-01-01T00:00Z"}];
  function Sessions() {
    const [session, change] = useState("first");
    return <><button onClick={() => change("next")}>Switch</button>
      <PersonalInbox key={session} th={false} bots={bots} harness={false}/></>;
  }
  const ui = await mountAiPage(<Sessions/>, () => json({items:rows}), () => {
    Object.assign(FakeElement.prototype,{showModal(){}});
    Object.assign(window,{obserpNativeAndroid:{inbox:(raw:string) => notices.push(JSON.parse(raw))}});
  });
  const body = ui.container.ownerDocument!.body;
  const button = (name:string) => elements(body).find(e => e.tagName === "BUTTON" && e.textContent === name)!;
  const open = async () => {
    await act(async () => { ui.win.dispatchEvent(new Event("obserp:open-inbox")); });
    await settle();
  };
  await open();
  await ui.click(button("Enable alerts for this session"));
  const scope = notices[0].scope;
  expect(notices).toEqual([{action:"enable",scope:expect.any(String)}]);
  const grant = () => act(async () => {
    ui.win.dispatchEvent(new CustomEvent("obserp:inbox-consent",{detail:{scope,enabled:true}}));
  });
  await grant();
  rows.push({...rows[0],id:"fresh"});
  await open();
  await open();
  expect(notices).toEqual([{action:"enable",scope},{action:"notify",scope,count:1}]);
  await ui.click(button("Switch"));
  await grant();
  rows.push({...rows[0],id:"next"});
  await open();
  expect(button("Enable alerts for this session")).toBeTruthy();
  expect(notices.slice(2)).toEqual([{action:"reset"}]);
});
