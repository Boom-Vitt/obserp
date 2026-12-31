import { describe, expect, it } from "vitest";
import { bangkokInput, counted, displayTitle, finished, inboxRows, pending, scheduleTime, unread, type InboxItem } from "../lib/personalInbox";

describe("personal inbox", () => {
  const now = Date.parse("2026-12-17T17:00:00Z");
  const item: InboxItem = {id:"1",kind:"routine",created_at:new Date(now).toISOString(), title:"A · รออนุมัติ 2 · เตือนใน 24 ชม. 3 · ยังไม่อ่าน 4"};
  it("separates actions, upcoming reminders and receipts sharing ids", () => {
    const rows = inboxRows([item, {...item,read_at:"later"}, {...item,kind:"work"}, {...item,kind:"approval"}, {...item,kind:"reminder"}, {...item,id:"2",kind:"notification"}]);
    expect(rows).toHaveLength(5);
    expect(rows.filter(unread).map(i => i.id)).toEqual(["2"]);
    expect(rows.filter(pending).map(i => i.kind)).toEqual(["work","approval"]);
    expect(rows.at(-1)?.read_at).toBe("later");
  });
  it("does not count sign-in notices or alerts about work, which is counted itself", () => {
    const note = (event?: string): InboxItem => ({ ...item, kind: "notification", event });
    expect([note(), note("ticket_assigned"), note("new_sign_in"), note("work_queued"), note("work_moved"), { ...note(), read_at: "later" }].map(counted))
      .toEqual([true, true, false, false, false, false]);
    expect(displayTitle(note("work_moved"), false)).toBe("Work you had is no longer with you.");
  });
  it("describes a past HR notice without claiming that a decision is still pending", () => {
    const notice: InboxItem = { ...item, kind: "notification", event: "hr_approval_requested",
      title: "An HR request needs your review. / มีคำขอฝ่ายบุคคลรอคุณพิจารณา", link: "/self-service" };
    expect(displayTitle(notice,true)).toBe("มีการส่งคำขอฝ่ายบุคคลให้คุณพิจารณา");
    expect(displayTitle({...notice,read_at:"later"},false)).toBe("An HR request was sent to you for review.");
    expect(displayTitle({...notice,kind:"work"},true)).toBe(notice.title);
  });
  it("translates known routine suffixes without rewriting work and user text", () => {
    expect(displayTitle(item,false)).toBe("A · Pending approvals 2 · Reminders in 24h 3 · Unread 4");
    expect(displayTitle({...item,kind:"work"},false)).toBe(item.title);
    expect(displayTitle(item,true)).toBe(item.title);
  });
  it("uses Bangkok midnight and weekdays independent of device zone", () => {
    expect(bangkokInput(now)).toBe("2026-12-18T00:00");
    expect(scheduleTime("2026-12-18T00:01","weekdays",now)).toBe("2026-12-17T17:01:00.000Z");
    for (const input of ["2026-12-18T00:00","2026-12-19T00:01","2027-02-30T12:00","2028-01-01T12:00",""]) {
      expect(scheduleTime(input,"weekdays",now)).toBeUndefined();
    }
    expect(scheduleTime("2026-12-19T00:01","weekly",now)).toBeTruthy();
  });
  it("never offers resume after a one-shot delivery", () => {
    expect(finished({revision:"v",id:"x",bot_id:"b",title:"A",kind:"due",cadence:"once",enabled:false,next_run_at:item.created_at,last_run_at:item.created_at})).toBe(true);
  });
});
