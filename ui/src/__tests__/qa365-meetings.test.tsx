import { act, type ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { formatDateValue } from "../lib/labels";
import { SharedDomainPage } from "../routes/SharedDomainPage";
import { MeetingsPage } from "../routes/workspace";
import { fire, settle, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));

const key = ["module", "/api/v2/workspace/meetings"];
const meetings = [
  { id: "a", title: "A", starts_at: "2026-12-15T10:00:00+07:00", room: "live", attendees_count: 0 },
  { id: "b", title: "B", starts_at: "2026-12-17T09:00:00+07:00", room: "scheduled" },
  { id: "c", title: "C", starts_at: "2026-12-18T01:00:00Z", room: "ended" },
  { id: "d", title: "D", starts_at: "2026-12-16T00:30:00+07:00", room: "cancelled" },
  { id: "e", title: "E", starts_at: "2026-12-15T08:00:00Z", room: "SATHORN_A", attendees_count: 6 },
];
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.nodeName === tag);
const texts = (root: FakeNode, tag: string) => tags(root, tag).map(el => el.textContent);
const rows = (root: FakeNode) => tags(root, "TR").filter(el => el.hasAttribute("data-opens"));

async function enter(row: FakeElement) {
  const prop = Object.keys(row).find(k => k.startsWith("__reactProps$"))!;
  const props = (row as unknown as Record<string, { onKeyDown: (event: unknown) => void }>)[prop];
  const preventDefault = vi.fn();
  await act(async () => props.onKeyDown({ target: row, currentTarget: row, key: "Enter", preventDefault }));
  expect(preventDefault).toHaveBeenCalled();
}

describe("QA365 meetings", () => {
  it("orders only the loaded page by instant, keeping ties and unavailable starts stable and the cache untouched", async () => {
    const items = Object.freeze([
      ...meetings,
      { id: "f", title: "Bad", starts_at: "not-a-date" },
      { id: "g", title: "Tie", starts_at: "2026-12-15T03:00:00Z" },
      { id: "h", title: "Missing" },
      { id: "i", title: "Impossible", starts_at: "2026-02-30T10:00:00Z" },
      { id: "j", title: "Partial", starts_at: "2026-12-10" },
      { id: "k", title: "Late", starts_at: "2026-12-15T20:15:00Z" },
    ].map(item => Object.freeze({ ...item })));
    const payload = { items, total: 50, has_more: true };
    const { container, client, fetcher } = await mountAiPage(<MeetingsPage />, () => json({}), qc => qc.setQueryData(key, payload));
    const displayed = rows(container).map(row => texts(row, "TD"));
    expect(displayed.map(cells => cells[0])).toEqual(["A", "Tie", "E", "D", "Late", "B", "C", "Bad", "Missing", "Impossible", "Partial"]);
    for (const cells of displayed.slice(-4)) expect(cells.slice(1)).toEqual(["—", "—", "—", "—"]);
    expect(client.getQueryData(key)).toBe(payload);
    expect(items.map(row => row.id)).toEqual(["a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"]);
    expect(fetcher).not.toHaveBeenCalled();
  });

  describe.each(["th", "en"] as const)("%s", locale => {
    const th = locale === "th";
    const headers = th ? ["การประชุม", "เริ่ม", "สถานะ", "ห้องประชุม", "ผู้เข้าร่วม"] : ["Meeting", "Starts At", "Status", "Room", "Attendees"];
    const live = ["A", formatDateValue(meetings[0].starts_at, locale), th ? "กำลังประชุม" : "Live", "—", "0"];
    const room = ["E", formatDateValue(meetings[4].starts_at, locale), "—", "SATHORN_A", "6"];
    const mount = () => mountAiPage(<MeetingsPage />, () => json({ items: [
      ...meetings,
      { id: "x", title: "X", room: "approved", status: "scheduled" },
      { id: "y", title: "Y", room: "Live" },
    ] }), () => localStorage.setItem("obserp:locale", locale));

    it("separates only projected status codes from verbatim rooms in the table and stacked labels", async () => {
      const { container } = await mount();
      expect(texts(container, "TH")).toEqual(headers);
      expect(tags(rows(container)[0], "TD").map(el => el.getAttribute("data-label"))).toEqual(headers);
      const displayed = rows(container).map(row => texts(row, "TD"));
      expect(displayed[0]).toEqual(live);
      expect(displayed[1]).toEqual(room);
      expect(displayed.slice(2, 5).map(cells => cells.slice(2))).toEqual(
        (th ? ["ยกเลิก", "นัดแล้ว", "สิ้นสุดแล้ว"] : ["Cancelled", "Scheduled", "Ended"]).map(status => [status, "—", "—"]),
      );
      expect(displayed.slice(5)).toEqual([["X", "—", "—", "approved", "—"], ["Y", "—", "—", "Live", "—"]]);
    });

    it("opens a named, read-only meeting dialog with Enter and keeps the displayed fields", async () => {
      const { container, get, fetcher } = await mount();
      const row = rows(container)[th ? 0 : 1];
      expect(row.getAttribute("tabindex")).toBe("0");
      await enter(row);
      const dialog = get("record-view");
      const heading = th ? "รายละเอียดการประชุม" : "Meeting details";
      expect(texts(dialog, "H2")).toEqual([heading]);
      expect(dialog.getAttribute("aria-label")).toBe(heading);
      expect(texts(dialog, "DT")).toEqual(headers);
      expect(texts(dialog, "DD")).toEqual(th ? live : room);
      expect(tags(dialog, "BUTTON")).toHaveLength(1);
      expect(tags(container, "A")).toHaveLength(0);
      expect(fetcher).toHaveBeenCalledTimes(1);
      expect(fetcher.mock.calls[0][0]).toBe(key[1]);
      expect(fetcher.mock.calls[0][1]?.method ?? "GET").toBe("GET");
    });
  });

  it("keeps a literal title and omits malformed counts and unsupported detail fields on click", async () => {
    const { container, get } = await mountAiPage(<MeetingsPage />, () => json({ items: [{
      id: "x", title: "2026-12", starts_at: "2026-12-15T09:00:00", room: " ", attendees_count: ["Private"],
      status: "live", location: "Private", meeting_url: "https://example.invalid",
    }] }));
    await fire(rows(container)[0], "onClick", { target: { closest: () => null } });
    expect(texts(get("record-view"), "DD")).toEqual(["2026-12", "—", "—", "—", "—"]);
    expect(container.textContent).not.toMatch(/example\.invalid|Private/);
    expect(tags(container, "A")).toHaveLength(0);
  });

  it("reviews selected IDs in displayed order, then resets when a different dataset arrives", async () => {
    const { container, client, click } = await mountAiPage(<MeetingsPage />, () => json({ items: meetings }), () => localStorage.setItem("obserp:locale", "en"));
    const button = (text: string) => tags(container, "BUTTON").find(el => el.textContent === text)!;
    await click(button("Select rows"));
    const boxes = tags(container, "INPUT");
    for (const title of ["B", "E"]) {
      const box = boxes.find(el => el.getAttribute("aria-label")?.endsWith(" " + title))!;
      await fire(box, "onChange", { currentTarget: { checked: true } });
    }
    await click(button("Review selected"));
    expect(texts(container, "DD")[0]).toBe("E");
    expect(button("Previous").getAttribute("aria-disabled")).toBe("true");
    await click(button("Next"));
    expect(texts(container, "DD")[0]).toBe("B");
    expect(button("Next").getAttribute("aria-disabled")).toBe("true");
    await click(button("Previous"));
    expect(texts(container, "DD")[0]).toBe("E");
    client.setQueryData(key, { items: [{ ...meetings[0], id: "new" }] });
    await settle();
    expect(tags(container, "DIALOG")).toHaveLength(0);
    expect(tags(container, "INPUT")).toHaveLength(0);
    expect(button("Select rows").getAttribute("aria-pressed")).toBe("false");
  });

  it("retains loading and empty states", async () => {
    let resolve!: (response: Response) => void;
    const pending = new Promise<Response>(done => { resolve = done; });
    const { find, container } = await mountAiPage(<MeetingsPage />, () => pending);
    expect(find("loading-state")).not.toBeNull();
    resolve(json({ items: [] }));
    await settle();
    expect(find("empty-state")).not.toBeNull();
    expect(rows(container)).toHaveLength(0);
  });

  it("keeps the default shared list order and generic detail unchanged", async () => {
    const { container, get } = await mountAiPage(
      <SharedDomainPage routeKey="vendors" endpoint="/api/v2/finance/vendors" columns={[{ key: "title", label: "Name" }]} />,
      () => json({ items: meetings }),
    );
    expect(texts(container, "TD")).toEqual(["A", "B", "C", "D", "E"]);
    await enter(rows(container)[1]);
    expect(texts(get("record-view"), "DD")).toEqual(["B"]);
    expect(tags(get("record-view"), "H2")).toHaveLength(0);
  });
});
