import { act } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildAccess } from "../lib/access";
import { expenseErrorText, type ExpenseClaim } from "../lib/expenseClaim";
import ExpenseClaimPage from "../routes/finance/ExpenseClaim";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...await original<typeof import("@tanstack/react-router")>(),
  Link: ({ children, to, ...props }: { children: string; to: string }) => <a href={to} {...props}>{children}</a>,
}));
vi.mock("../components/ai/attachments", async original => ({
  ...await original<typeof import("../components/ai/attachments")>(),
  prepareAttachment: vi.fn(async (file: File) => ({ kind: "image", name: file.name, dataUrl: "data:image/png;base64," + btoa(file.name) })),
}));

const ID = "457aa1e7-71a3-4077-93c9-47709040d627";
it("keeps file review details private when the saved receipt is checked again", () => {
  const held = { code: "patient_data_blocked", message: "private-detail" };
  expect(expenseErrorText(held, true)).toContain("ยังไม่อนุญาตให้เก็บหรือส่งต่อ");
  expect(expenseErrorText(held, false)).toContain("not approved for storage or sharing");
  expect(expenseErrorText(held, true) + expenseErrorText(held, false)).not.toMatch(/private-detail|ผู้ป่วย|patient|HN/);
});
const claim = (patch: Partial<ExpenseClaim> = {}): ExpenseClaim => ({
  id: ID, claim_no: "EXP-2026-0012", claimant: "Mali", status: "submitted", total_satang: 125_050, submitted_at: "2026-12-20T02:00:00Z",
  lines: [{ spent_on: "2026-12-18", category: "travel", description: "Taxi to the Riverside branch", amount_satang: 125_050 }],
  category: "ค่ารถ", vendor: "Riverside Taxi", document_no: "T-77", has_picture: false, approver: "Somchai",
  can_decide: true, can_submit: false, can_edit: false, note: null, seen_before: { seen: false, same_picture: false, numbers: [] }, history: [], ...patch,
});

let current: ExpenseClaim;
let approver: unknown;
let posts: [string, unknown][];
let reply: () => Response | Promise<Response>;
beforeEach(() => { approver = { assigned: true, name: "Somchai" }; current = claim(); posts = []; reply = () => json({ error: "unexpected" }, 500); });

const open = async (locale: "th" | "en" = "en") => {
  const ui = await mountAiPage(<ExpenseClaimPage claimId={ID} />, (url, init) => {
    if (init?.method !== "POST") {
      if (url === "/api/v2/finance/expenses/picture?id=" + ID) return new Response(new Uint8Array([1]), { headers: { "content-type": "image/png" } });
      if (url === "/api/v2/finance/expenses/approver") return json(approver);
      expect(url).toBe("/api/v2/finance/expenses/claim?id=" + ID);
      return json(current);
    }
    posts.push([url.replace("/api/v2/finance/expenses/", ""), JSON.parse(String(init.body))]);
    return reply();
  }, () => localStorage.setItem("obserp:locale", locale));
  const buttons = () => elements(ui.container).filter(e => e.tagName === "BUTTON");
  const press = (name: string) => {
    const hit = buttons().find(e => e.textContent === name);
    if (!hit) throw new Error("No button " + name + " in: " + ui.container.textContent);
    return ui.click(hit);
  };
  return { ...ui, press, names: () => buttons().map(e => e.textContent), text: () => ui.container.textContent };
};

describe("one expense claim", () => {
  it("shows the claim and approves it", async () => {
    const ui = await open();
    for (const words of ["EXP-2026-0012", "Mali", "฿1,250.50", "Taxi to the Riverside branch", "Riverside Taxi", "T-77", "18 Dec 2026", "ค่ารถ", "No receipt photo"]) expect(ui.text()).toContain(words);
    reply = () => json(claim({ status: "approved", can_decide: false }));
    await ui.press("Approve");
    expect(posts).toEqual([["decide", { id: ID, decision: "approve", note: "", submitted_at: "2026-12-20T02:00:00Z" }]]);
    expect(ui.text()).toContain("Approved.");
    expect(ui.names()).toEqual([]);
    expect(elements(ui.container).find(e => e.tagName === "A" && e.textContent === "Back to My work")?.getAttribute("href")).toBe("/my-work");
  });

  it.each([
    ["th", "Taxi", "inventory", "สินค้าคงคลัง"],
    ["th", "inventory", "other", "อื่น ๆ"],
    ["en", "Taxi", "inventory", "inventory"],
    ["en", "inventory", "other", "other"],
  ] as const)("shows the approver the title %s %s separately from the %s ledger category", async (locale, title, category, expected) => {
    current = claim({ category: title, lines: [{ ...claim().lines[0], category }] });
    const ui = await open(locale);
    const value = (name: string) => elements(ui.container).find(e => e.tagName === "DT" && e.textContent === name)?.nextSibling?.textContent;
    expect(value(locale === "th" ? "คำบรรยาย" : "Description")).toBe(title);
    expect(value(locale === "th" ? "หมวดบัญชี" : "Accounting category")).toBe(expected);
    expect(ui.names()).toContain(locale === "th" ? "อนุมัติ" : "Approve");
    expect(posts).toEqual([]);
  });

  it("shows who will decide before the claimant sends, and only then", async () => {
    current = claim({ status: "draft", can_decide: false, can_submit: true, submitted_at: null });
    const ui = await open();
    const at = (words: string) => ui.text().indexOf(words);
    expect(at("Somchai will decide this claim.")).toBeGreaterThan(-1);
    expect(at("Somchai will decide this claim.")).toBeLessThan(at("Send for approval"));
    reply = () => json(claim({ can_decide: false }));
    await ui.press("Send for approval");
    expect(ui.text()).not.toContain("Somchai will decide");
    expect(ui.text()).toContain("Sent to your manager.");
    current = claim({ can_decide: false, status: "approved" });
    await ui.press("Refresh status");
    await settle();
    expect(ui.text()).toContain("Approved");
    expect(ui.text()).not.toContain("Sent to your manager.");
  });

  it.each([
    [{ assigned: false, name: null }, "No approver is set for you yet. Tell HR before you send."],
    [{ assigned: false, name: null, ask: ["Mali HR", "Noi"] }, "No approver is set for you yet. Ask Mali HR or Noi to set one before you send."],
    [{ assigned: true, name: null }, "Your manager will decide this claim."],
  ])("says what it knows about the approver: %j", async (answer, words) => {
    approver = answer;
    current = claim({ status: "draft", can_decide: false, can_submit: true });
    expect((await open()).text()).toContain(words);
  });

  it("says nothing about the approver when the answer does not read cleanly, and does not stop the sending", async () => {
    approver = { assigned: "yes" };
    current = claim({ status: "draft", can_decide: false, can_submit: true });
    const ui = await open();
    expect(ui.find("expense-approver")).toBeNull();
    expect(ui.names()).toContain("Send for approval");
  });

  it("needs a note before it returns a claim", async () => {
    const ui = await open();
    await ui.press("Return");
    await ui.press("Return to claimant");
    expect(posts).toEqual([]);
    expect(ui.text()).toContain("Write what needs fixing");
    await fire(elements(ui.container).find(e => e.tagName === "TEXTAREA") as FakeElement, "onChange", { target: { value: "  Attach the receipt  " } });
    reply = () => json(claim({ status: "rejected", can_decide: false, note: "Attach the receipt" }));
    await ui.press("Return to claimant");
    expect(posts).toEqual([["decide", { id: ID, decision: "return", note: "Attach the receipt", submitted_at: "2026-12-20T02:00:00Z" }]]);
    expect(ui.text()).toContain("Returned to the claimant.");
    expect(ui.text()).toContain("Attach the receipt");
  });

  it("shows the latest state when someone has already decided", async () => {
    const ui = await open();
    reply = () => { current = claim({ status: "approved", can_decide: false }); return json({ error: "expense_already_decided" }, 409); };
    await ui.press("Approve");
    expect(ui.text()).toContain("This claim was already decided.");
    expect(ui.names()).not.toContain("Approve");
  });

  it("refuses a different claim from the one requested", async () => {
    current = claim({ id: "other", claimant: "Other employee" });
    const ui = await open();
    expect(ui.text()).toContain("Could not load this claim.");
    expect(ui.text()).not.toContain("Other employee");
    expect(ui.names()).not.toContain("Approve");
  });

  it.each(["different claim", "still in draft", "wrong decision"])("does not confirm a successful HTTP response with %s", async kind => {
    const approving = kind === "wrong decision";
    if (!approving) current = claim({ status: "draft", submitted_at: null, can_decide: false, can_submit: true });
    const ui = await open();
    reply = () => json(approving ? claim({ status: "rejected", can_decide: false })
      : kind === "different claim" ? claim({ id: "other", can_decide: false }) : current);
    await ui.press(approving ? "Approve" : "Send for approval");
    expect(ui.text()).toContain("The server has not confirmed this.");
    expect(ui.text()).not.toContain(approving ? "Approved." : "Sent to your manager.");
    expect(posts).toHaveLength(1);
  });

  it("shows a claim that was sent again with another amount instead of approving it", async () => {
    const ui = await open();
    reply = () => { current = claim({ total_satang: 5_100_000, submitted_at: "2026-12-20T06:00:00Z" }); return json({ error: "expense_changed" }, 409); };
    await ui.press("Approve");
    expect(ui.text()).toContain("This claim was sent again after you opened it.");
    expect(ui.text()).toContain("฿51,000.00");
    reply = () => json(claim({ status: "approved", can_decide: false }));
    await ui.press("Approve");
    expect(posts.map(([, body]) => (body as { submitted_at: string }).submitted_at)).toEqual(["2026-12-20T02:00:00Z", "2026-12-20T06:00:00Z"]);
  });

  it("allows a waiting employee to refresh a decision without any approval controls", async () => {
    current = claim({ can_decide: false });
    const f = await open();
    expect(f.names()).toEqual(["Refresh status"]);
    current = claim({ can_decide: false, status: "approved", approver: "" });
    await f.press("Refresh status");
    await settle();
    expect(f.text()).toContain("Approved");
    expect(f.names()).toEqual([]);
  });

  it("lets a manager who returned a bill see the corrected total and later decision from another tab", async () => {
    current = claim({ status: "rejected", can_decide: false, note: "Please correct the total", total_satang: 15000 });
    const f = await open();
    expect(f.names()).toEqual(["Refresh status"]);
    current = claim({ status: "approved", total_satang: 13500, can_decide: false });
    await f.press("Refresh status");
    await settle();
    expect(f.text()).toContain("Approved");
    expect(f.text()).toContain("฿135.00");
    expect(f.names()).toEqual([]);
    expect(posts).toHaveLength(0);
  });

  it.each([["expense_not_yours", 403], ["expense_not_found", 404]])("hides everything on %s", async (error, status) => {
    const ui = await mountAiPage(<ExpenseClaimPage claimId={ID} />, () => json({ error }, status));
    expect(ui.container.textContent).toContain("ไม่พบใบเบิกที่คุณเปิดได้");
    expect(ui.container.textContent).not.toContain(error);
  });

  it("sends one decision for a double press and never claims an unconfirmed one", async () => {
    const ui = await open();
    let answer = (_: Response) => {};
    reply = () => new Promise<Response>(resolve => { answer = resolve; });
    const approve = elements(ui.container).find(e => e.tagName === "BUTTON" && e.textContent === "Approve")!;
    await ui.click(approve);
    await ui.click(approve);
    expect(posts).toHaveLength(1);
    await act(async () => answer(json({ error: "internal_error" }, 500)));
    await settle();
    expect(ui.text()).toContain("The server has not confirmed this.");
    expect(ui.text()).not.toContain("Approved.");
  });

  it("lets the claimant send a draft, and says when no manager is set", async () => {
    current = claim({ status: "draft", submitted_at: null, can_decide: false, can_submit: true });
    const ui = await open("th");
    reply = () => json({ error: "no_manager" }, 422);
    await ui.press("ส่งให้อนุมัติ");
    expect(posts).toEqual([["submit", { id: ID }]]);
    expect(ui.text()).toContain("ยังไม่มีการกำหนดหัวหน้าของคุณ");
    reply = () => json(claim({ can_decide: false }));
    await ui.press("ส่งให้อนุมัติ");
    expect(ui.text()).toContain("ส่งให้หัวหน้าแล้ว");
    expect(ui.names()).toEqual(["อัปเดตสถานะ"]);
  });

  const sent = { kind: "sent", by: "Mali", at: "2026-12-20T02:00:00Z", note: null, changes: null };
  const back = { kind: "returned", by: "Somchai", at: "2026-12-20T03:00:00Z", note: "The total is wrong", changes: null };
  const returned = () => claim({ status: "rejected", can_decide: false, can_submit: true, can_edit: true, note: "The total is wrong", history: [back, sent] });

  const blocked = () => claim({ status: "rejected", can_decide: false,
    seen_before: { seen: false, same_picture: false, numbers: [], reversal_required: true } });

  it("explains a pending reversal and only allows correction after finance clears it", async () => {
    current = blocked();
    const ui = await open("th");
    expect(ui.text()).toContain("ฝ่ายบัญชีกลับรายการ");
    expect(ui.names()).toEqual(["อัปเดตสถานะ"]);
    current = returned();
    await ui.press("อัปเดตสถานะ");
    expect(ui.text()).not.toContain("ฝ่ายบัญชีกลับรายการ");
    expect(ui.names()).toContain("แก้ไขใบเสร็จ");
    expect(posts).toHaveLength(0);
  });

  it("refetches a stale send after a 409 and tells the claimant who can reverse the posting", async () => {
    current = returned();
    const ui = await open();
    reply = () => { current = blocked(); return json({ error: "expense_reversal_required" }, 409); };
    await ui.press("Send again");
    expect(posts).toHaveLength(1);
    expect(ui.text().match(/Finance to reverse/g)).toHaveLength(1);
    expect(ui.names()).toEqual(["Refresh status"]);
    current = returned();
    await ui.press("Refresh status");
    expect(ui.text()).not.toContain("Finance to reverse");
    expect(ui.names()).toContain("Send again");
  });

  it("keeps a refused edit locked through failed status reads and never retries it", async () => {
    current = returned();
    const ui = await open();
    await ui.press("Correct the receipt");
    let finishRead = (_: Response) => {};
    reply = () => {
      ui.fetcher.mockImplementationOnce(() => new Promise<Response>(resolve => { finishRead = resolve; }));
      return json({ error: "expense_reversal_required" }, 409);
    };
    await fire(elements(ui.container).find(e => e.tagName === "FORM")!, "onSubmit", { preventDefault() {} });
    expect(ui.text()).toContain("Finance to reverse");
    expect(ui.names()).toEqual(["Refresh status"]);
    await act(async () => finishRead(json({}, 500)));
    await settle();
    expect(ui.text()).toContain("Could not check the latest status.");
    expect(ui.names()).toEqual(["Refresh status"]);
    ui.fetcher.mockResolvedValueOnce(json({}, 500));
    await ui.press("Refresh status");
    expect(ui.names()).toEqual(["Refresh status"]);
    await ui.press("Refresh status");
    expect(ui.text()).not.toContain("Finance to reverse");
    expect(ui.names()).toContain("Correct the receipt");
    expect(posts.map(([path]) => path)).toEqual(["edit"]);
  });

  it.each([{ can_submit: true }, { can_edit: true }, { can_decide: true }, { status: "submitted" }])("rejects contradictory reversal rights %j", async patch => {
    current = { ...blocked(), ...patch };
    expect((await open()).text()).toContain("Could not load this claim.");
  });

  it("refuses a malformed reversal flag", async () => {
    current = returned();
    Object.assign(current.seen_before, { reversal_required: "false" });
    expect((await open()).text()).toContain("Could not load this claim.");
  });

  it("offers a separate camera and photo picker without submitting on cancel", async () => {
    current = returned();
    const ui = await open();
    await ui.press("Correct the receipt");
    const camera = ui.get("edit-camera");
    expect(camera.getAttribute("capture")).toBe("environment");
    expect(camera.getAttribute("accept")).toBe("image/*");
    expect(ui.get("edit-picture").getAttribute("capture")).toBeNull();
    expect(ui.get("edit-picture").getAttribute("accept")).toContain(".heic");
    await fire(camera, "onChange", { target: { files: [], value: "" } });
    expect(posts).toEqual([]);
    expect(ui.text()).toContain("Save changes");
  });

  it.each([
    [200, { id: "", raw_text: "", fields: {} }, "No readable text"],
    [422, { error: "patient_data_blocked", message: "private-detail" }, "not approved for storage or sharing"],
    [503, { error: "attachment_review_unavailable", message: "private-detail" }, "File review is unavailable"],
  ] as const)("explains a receipt scan response %i without submitting or retrying", async (status, body, hint) => {
    current = returned();
    const ui = await open();
    await ui.press("Correct the receipt");
    ui.fetcher.mockResolvedValueOnce(json(body, status));
    await fire(ui.get("edit-camera"), "onChange", { target: { files: [new File(["x"], "blank.png")] } });
    expect(ui.text()).toContain(hint);
    expect(ui.text()).not.toContain("private-detail");
    expect(posts).toEqual([]);
    expect(ui.fetcher.mock.calls.filter(([url]) => url.endsWith("/ocr/scan"))).toHaveLength(1);
  });

  async function scannedEdit(flags?: unknown) {
    current = returned();
    const ui = await open();
    await ui.press("Correct the receipt");
    const scan = async (picker: string, id: string, field_flags?: unknown) => {
      ui.fetcher.mockResolvedValueOnce(json({ id, field_flags, receipt_image: id === "second" ? "data:image/jpeg;base64,c2FmZQ==" : undefined, fields: { date: "2026-12-18", totalSatang: 125050, vatSatang: 800, taxId: "synthetic" } }));
      await fire(ui.get(picker), "onChange", { target: { files: [new File(["x"], id + ".png")] } });
      expect(elements(ui.container).some(e => e.tagName === "IMG" && e.getAttribute("alt") === "New photo")).toBe(true);
    };
    await scan("edit-picture", "first", flags);
    const field = (key: string) => elements(ui.container).find(e => e.getAttribute("id") === "edit-" + key)!;
    const edit = (key: string, value: string) => fire(field(key), "onChange", { target: { value } });
    const check = (key: string) => fire(ui.get("edit-check-" + key), "onChange", { target: { checked: true } });
    const checked = (key: string) => (ui.get("edit-check-" + key) as unknown as HTMLInputElement).checked;
    return { ...ui, edit, check, checked, scan };
  }

  it("requires a new comparison after every edit and after replacing the photo by camera", async () => {
    const ui = await scannedEdit();
    for (const [key, value] of Object.entries({ total: "1,300.50", spentOn: "2026-12-17", vendor: "Lake Taxi", category: "Taxi", documentNo: "LT-1" })) {
      const box = elements(ui.container).find(e => e.tagName === "INPUT" && (e as unknown as HTMLInputElement).type === "checkbox")!;
      await fire(box, "onChange", { target: { checked: true } });
      await ui.edit(key, value);
      await ui.press("Save changes");
      expect(posts, key).toEqual([]);
      expect((box as unknown as HTMLInputElement).checked).toBe(false);
    }
    await ui.check("photo");
    await ui.scan("edit-camera", "second");
    await ui.press("Save changes");
    expect(posts).toEqual([]);
    await ui.check("photo");
    reply = () => json(returned());
    await ui.press("Save changes");
    expect(posts).toEqual([["edit", { id: ID, claim_no: "LT-1", category: "Taxi", vendor: "Lake Taxi",
      reviewed_receipt: { scan_id: "second", picture: "data:image/jpeg;base64,c2FmZQ==", spent_on: "2026-12-17", total_satang: 130050 } }]]);
  });

  it("requires each scan warning separately and sends only the reviewed values after a fresh check", async () => {
    const flags = { date: "Check date", totalSatang: "Check total", vatSatang: "Review rate", taxId: "Check digits" };
    const ui = await scannedEdit(flags);
    for (const note of [...Object.values(flags), "VAT", "Tax ID", "not a separate field"]) expect(ui.text()).toContain(note);
    const keys = ["photo", ...Object.keys(flags)];
    for (const key of keys) {
      await ui.press("Save changes");
      expect(posts).toEqual([]);
      await ui.check(key);
    }
    await ui.edit("total", "1,500.01");
    await ui.edit("spentOn", "2026-12-15");
    expect(ui.text()).toContain("Date · 2026-12-15 · Check date");
    expect(ui.text()).toContain("Total · ฿1,500.01 · Check total");
    await ui.press("Save changes");
    expect(posts).toEqual([]);
    for (const key of keys) {
      expect(ui.checked(key)).toBe(false);
      await ui.check(key);
    }
    await fire(ui.get("edit-check-vatSatang"), "onChange", { target: { checked: false } });
    await ui.press("Save changes");
    expect(posts).toEqual([]);
    await ui.check("vatSatang");
    reply = () => json(returned());
    await ui.press("Save changes");
    expect(posts).toEqual([["edit", { id: ID, claim_no: "T-77", category: "ค่ารถ", vendor: "Riverside Taxi", reviewed_receipt: {
      scan_id: "first", spent_on: "2026-12-15", total_satang: 150001, picture: "data:image/png;base64," + btoa("first.png"),
      confirmed_flags: { date: "2026-12-15", totalSatang: "150001", vatSatang: "", taxId: "" },
    } }]]);
  });

  it("keeps the draft and requires a new answer to each returned review warning", async () => {
    const ui = await scannedEdit({ date: "Original date" });
    await ui.edit("total", "1,500.01");
    await ui.check("photo");
    await ui.check("date");
    reply = () => json({ error: "review_required", fields: { totalSatang: "New total check", date: "Recheck date" } }, 422);
    await ui.press("Save changes");
    expect(ui.text()).toContain("New total check");
    expect(ui.text()).toContain("Recheck date");
    expect(ui.checked("date")).toBe(false);
    expect(ui.checked("totalSatang")).toBe(false);
    await ui.press("Save changes");
    expect(posts).toHaveLength(1);
    for (const key of ["date", "totalSatang", "photo"]) if (!ui.checked(key)) await ui.check(key);
    reply = () => json(returned());
    await ui.press("Save changes");
    expect(posts).toHaveLength(2);
    expect(posts[1][1]).toMatchObject({ reviewed_receipt: { total_satang: 150001, confirmed_flags: { date: "2026-12-18", totalSatang: "150001" } } });
  });

  it("ties a delayed refusal to the date, total and photo submitted and keeps the original warnings", async () => {
    const ui = await scannedEdit({ vatSatang: "Original VAT" });
    await ui.check("photo");
    await ui.check("vatSatang");
    let finish!: (response: Response) => void;
    reply = () => new Promise<Response>(resolve => { finish = resolve; });
    await ui.press("Save changes");
    for (const key of ["edit-camera", "edit-picture", "edit-check-photo", "edit-check-vatSatang"]) expect(ui.get(key).hasAttribute("disabled")).toBe(true);
    await fire(ui.get("edit-camera"), "onChange", { target: { files: [new File(["x"], "other.png")] } });
    await ui.press("Saving…");
    expect(posts).toHaveLength(1);
    await act(async () => finish(json({ error: "review_required", fields: { totalSatang: "New total", date: "New date" } }, 422)));
    await settle();
    expect(ui.text()).toContain("Changes were not saved");
    await ui.edit("total", "128.01");
    expect(ui.text()).not.toContain("New total");
    expect(ui.text()).toContain("New date");
    expect(ui.text()).toContain("Original VAT");
    await ui.edit("spentOn", "2026-12-13");
    expect(ui.text()).not.toContain("New date");
    await ui.scan("edit-camera", "changed");
    expect(ui.text()).not.toContain("Original VAT");
    await ui.check("photo");
    reply = () => json(returned());
    await ui.press("Save changes");
    expect(posts).toHaveLength(2);
    expect(posts[1][1]).toMatchObject({ reviewed_receipt: { scan_id: "changed", total_satang: 12801 } });
    expect(posts[1][1]).not.toHaveProperty("reviewed_receipt.confirmed_flags");
  });

  it("does not post a photo after the correction form closes during preparation", async () => {
    const ui = await scannedEdit();
    await ui.check("photo");
    const { prepareAttachment } = await import("../components/ai/attachments");
    let finish!: () => void;
    const pending = new Promise<void>(resolve => { finish = resolve; });
    vi.mocked(prepareAttachment).mockImplementationOnce(async file => {
      await pending;
      return { kind: "image", name: file.name, dataUrl: "data:image/png;base64,Yg==" };
    });
    const picking = fire(ui.get("edit-camera"), "onChange", { target: { files: [new File(["x"], "next.png")] } });
    await settle();
    await ui.press("Save changes");
    await ui.press("Back");
    finish();
    await picking;
    await settle();
    expect(posts).toEqual([]);
    expect(ui.text()).toContain("Correct the receipt");
  });

  it("cannot confirm unrecognized server checks against the same photo", async () => {
    const ui = await scannedEdit();
    await ui.check("photo");
    reply = () => json({ error: "review_required", fields: { unknown: "unsupported" } }, 422);
    await ui.press("Save changes");
    expect(ui.text()).toContain("Choose another photo");
    await ui.press("Save changes");
    expect(posts).toHaveLength(1);
  });

  it.each([{ unknown: "Other" }, { vatSatang: 7 }, { totalSatang: "" }])("cannot confirm unsupported warning data %j", async flags => {
    const ui = await scannedEdit(flags);
    expect(ui.text()).toContain("Choose another photo");
    await ui.press("Save changes");
    expect(posts).toHaveLength(0);
  });

  it("lets its owner correct a returned receipt and send it again", async () => {
    current = returned();
    const ui = await open();
    expect(ui.text()).toContain("Returned to fix");
    expect(ui.text()).toContain("To fix: The total is wrong");
    expect(ui.text()).not.toContain("Rejected");
    await ui.press("Correct the receipt");
    const input = (id: string) => elements(ui.container).find(e => e.getAttribute("id") === "edit-" + id) as FakeElement;
    const form = elements(ui.container).find(e => e.tagName === "FORM")!;
    await fire(input("total"), "onChange", { target: { value: "0" } });
    await fire(form, "onSubmit", { preventDefault() {} });
    expect(posts).toEqual([]);
    expect(ui.text()).toContain("Enter a total above zero");
    await fire(input("total"), "onChange", { target: { value: "1,300.50" } });
    const changed = { kind: "changed", by: "Mali", at: "2026-12-20T04:00:00Z", note: null, changes: { total: [125_050, 130_050] } };
    reply = () => json({ ...returned(), total_satang: 130_050, history: [changed, back, sent] });
    await fire(form, "onSubmit", { preventDefault() {} });
    expect(posts).toEqual([["edit", { id: ID, claim_no: "T-77", category: "ค่ารถ", vendor: "Riverside Taxi",
      reviewed_receipt: { scan_id: "", spent_on: "2026-12-18", total_satang: 130_050 } }]]);
    expect(ui.text()).toContain("Changes saved. Not sent yet.");
    expect(ui.text()).toContain("Total: ฿1,250.50 → ฿1,300.50");
    expect(ui.names()).toContain("Send again");
  });

  const picturedDraft = () => claim({ status: "draft", has_picture: true, can_decide: false, can_submit: true, can_edit: true, submitted_at: null });

  it.each(["manual return", "OCR draft"])("refuses a malformed grouped total on a %s", async kind => {
    current = kind === "OCR draft" ? picturedDraft() : { ...returned(), vendor: null, document_no: null };
    const ui = await open();
    await ui.press("Correct the receipt");
    const total = elements(ui.container).find(e => e.getAttribute("id") === "edit-total")!;
    const form = elements(ui.container).find(e => e.tagName === "FORM")!;
    for (const value of ["1,2", "12,34.56", "12 34", "12.345"]) {
      await fire(total, "onChange", { target: { value } });
      await fire(form, "onSubmit", { preventDefault() {} });
      expect(posts).toEqual([]);
      expect(total.getAttribute("aria-invalid")).toBe("true");
    }
  });

  it.each(["draft", "rejected"])("requires a fresh confirmation before sending a matching %s", async status => {
    const match = (reviewed: string, numbers: string[]) => {
      current = status === "draft" ? picturedDraft() : returned();
      current.seen_before = { ...current.seen_before,
        review: { date: "2026-12-18", amount_satang: 125050, reviewed, numbers } };
    };
    const first = "a".repeat(64), next = "b".repeat(64);
    match(first, ["EXP-01"]);
    const ui = await open();
    const button = () => elements(ui.container).find(e => e.tagName === "BUTTON" && e.textContent === (status === "draft" ? "Send for approval" : "Send again"))!;
    const confirm = () => fire(elements(ui.container).find(e => e.getAttribute("id") === "separate-expense")!, "onChange", { target: { checked: true } });
    expect(ui.text()).toContain("EXP-01");
    expect(ui.text()).toContain("different receipt");
    expect(button().hasAttribute("disabled")).toBe(true);
    await confirm();
    match(next, ["EXP-01", "EXP-02"]);
    reply = () => json({ error: "expense_review_required" }, 422);
    await ui.click(button());
    expect(posts).toEqual([["submit", { id: ID, reviewed: first }]]);
    expect(ui.text()).toContain("EXP-02");
    expect(button().hasAttribute("disabled")).toBe(true);
    await confirm();
    reply = () => json(claim({ can_decide: false }));
    await ui.click(button());
    expect(posts[1]).toEqual(["submit", { id: ID, reviewed: next }]);
    expect(ui.text()).toContain("Sent to your manager.");
    expect(ui.text()).not.toContain("different receipt");
  });

  const review = {
    date: "2026-12-18", amount_satang: 125050, reviewed: "a".repeat(64), numbers: ["EXP-01", "EXP-02"],
    matches: [{ id: "m1", claim_no: "EXP-01", vendor: "Lake Taxi", document_no: "LT-09" },
      { id: "m2", claim_no: "EXP-02", vendor: null, document_no: null }],
  };
  it("lets the claimant compare sellers and document numbers even if one receipt lacks both", async () => {
    current = returned();
    current.seen_before.review = review;
    const ui = await open();
    const matches = elements(ui.container).find(e => e.getAttribute("id") === "claim-matches")!;
    for (const text of ["EXP-01", "Lake Taxi", "LT-09", "EXP-02"]) expect(matches.textContent).toContain(text);
    expect(ui.text()).not.toContain("null");
    expect(elements(ui.container).find(e => e.textContent === "Send again")?.hasAttribute("disabled")).toBe(true);
  });

  it.each(["approver", "conflicting rights", "mismatched", "malformed", "missing", "invalid seller", "wrong claim", "same number"])("withholds unsafe match details for %s", async kind => {
    current = kind === "approver" ? claim() : returned();
    if (kind === "conflicting rights") current.can_decide = true;
    current.seen_before.review = { ...review, ...(kind === "mismatched" && { numbers: ["EXP-01", "EXP-03"] }) };
    if (kind === "malformed") Object.assign(current.seen_before.review, { matches: [null, null] });
    if (kind === "missing") current.seen_before.review.matches = review.matches.slice(0, 1);
    if (kind === "invalid seller") Object.assign(current.seen_before.review, { matches: [review.matches[0], { ...review.matches[1], vendor: 1 }] });
    if (kind === "wrong claim") current.seen_before.review.matches = [review.matches[0], { ...review.matches[1], id: ID }];
    if (kind === "same number") current.claim_no = review.numbers[0];
    const ui = await open();
    expect(ui.text()).toContain("Could not load this claim.");
    expect(ui.text()).not.toContain("Lake Taxi");
  });

  it.each([0, 100])("keeps a previously decided draft editable when its decision is outside the %i visible events", async (length) => {
    current = picturedDraft();
    current.history = Array.from({ length }, () => ({ ...sent, kind: "changed", changes: { picture: true } }));
    current.seen_before.can_remove_picture = false;
    const ui = await open();
    expect(ui.names()).toContain("Correct the receipt");
    expect(ui.names()).not.toContain("Delete the photo");
  });

  it("refuses a malformed picture removal right", async () => {
    current = picturedDraft();
    Object.assign(current.seen_before, { can_remove_picture: "false" });
    expect((await open()).text()).toContain("Could not load this claim.");
  });

  it.each([{ date: "2026-12-19" }, { amount_satang: 125051 }, { reviewed: "invalid" }, { numbers: [] }, { numbers: ["EXP-01", "EXP-01"] }])("does not display an inconsistent receipt review %j", async patch => {
    current = picturedDraft();
    current.seen_before.review = { date: "2026-12-18", amount_satang: 125050, reviewed: "a".repeat(64), numbers: ["EXP-01"], ...patch };
    expect((await open()).text()).toContain("Could not load this claim.");
  });

  it("lets its owner delete the photo of an unsent claim, after asking once", async () => {
    current = picturedDraft();
    current.seen_before.can_remove_picture = true;
    const ui = await open();
    await ui.press("Delete the photo");
    expect(posts).toEqual([]);
    expect(ui.text()).toContain("This deletes the photo for good.");
    reply = () => json({ ...current, has_picture: false });
    await ui.press("Delete for good");
    expect(posts).toEqual([["picture/remove", { id: ID }]]);
    expect(ui.text()).toContain("Photo deleted.");
    expect(ui.text()).toContain("No receipt photo");
    expect(ui.names()).not.toContain("Delete the photo");
  });

  it.each([
    ["waiting", claim({ has_picture: true, can_decide: false })],
    ["missing a removal decision", picturedDraft()],
    ["returned", { ...returned(), has_picture: true }],
    ["returned and opened again", { ...returned(), has_picture: true, status: "draft" }],
    ["somebody else's", claim({ status: "draft", has_picture: true, can_decide: false })],
  ])("keeps the photo of a claim that is %s", async (_, c) => {
    current = c;
    expect((await open()).names()).not.toContain("Delete the photo");
  });

  it("shows the approver the picture, what matches it and the earlier note after a resend", async () => {
    current = claim({ has_picture: true, history: [{ ...sent, at: "2026-12-20T05:00:00Z" }, back, sent],
      seen_before: { seen: true, same_picture: true, numbers: ["EXP-2026-0003"] } });
    const ui = await open();
    expect(ui.text()).toContain("Returned before because: The total is wrong");
    expect(ui.find("repeat-receipt")?.textContent).toContain("It matches EXP-2026-0003");
    await settle();
    expect(elements(ui.container).some(e => e.tagName === "IMG" && e.getAttribute("alt") === "Receipt photo")).toBe(true);
  });

  it("tells the sender who has it and since when, and that nothing can be changed", async () => {
    current = claim({ can_decide: false });
    const ui = await open();
    expect(ui.get("claim-holder").textContent).toMatch(/^With Somchai since 20 Dec 2026/);
    expect(ui.names()).toEqual(["Refresh status"]);
  });

  it("opens under the Expenses grant only", () => {
    expect(buildAccess({ role: "member", permissions: ["expenses:access"] }).canPath("/expenses/" + ID)).toBe(true);
    expect(buildAccess({ role: "member", permissions: ["work:access"] }).canPath("/expenses/" + ID)).toBe(false);
    expect(buildAccess({ role: "member", permissions: ["expenses:access"] }).canPath("/expenses/" + ID + "/edit")).toBe(false);
  });
});
