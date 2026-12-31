import { afterEach, describe, expect, it, vi } from "vitest";
import { HttpError, UNAUTHORIZED_EVENT } from "../lib/api";
import { dataFactoryErrorText, dataFactorySkipText, importDataFactoryFile } from "../components/ai/dataFactoryClient";

// AU3 (item 271): Data Factory toasts showed raw codes and English server text on the Thai UI.
describe("dataFactoryErrorText", () => {
  const raw = /[A-Za-z_]{3,}|HTTP|\d{3}/;
  it.each([
    ["no right", new HttpError(403, "Data Factory access requires an owner or admin of the workspace bound by the machine administrator. (HTTP 403)", "forbidden"), "ผู้ดูแล"],
    ["empty folder", new HttpError(400, "folder_required (HTTP 400)", "folder_required"), "โฟลเดอร์"],
    ["missing folder", new HttpError(400, "not a folder: /nonexistent/au3-check (HTTP 400)", "ocr_index_failed"), "โฟลเดอร์"],
    ["missing Thai-named folder", new HttpError(400, "not a folder: /รายงาน (HTTP 400)", "ocr_index_failed"), "โฟลเดอร์"],
    ["folder outside home", new HttpError(400, "invalid_root (HTTP 400)", "invalid_root"), "โฟลเดอร์"],
    ["advisor report not saved", new HttpError(500, "could not save the advisor report (HTTP 500)", "advisor_save_failed"), "บันทึกรายงานไม่สำเร็จ"],
    ["server down", new TypeError("Load failed"), "ลองใหม่"],
    ["unknown", new HttpError(500, "boom (HTTP 500)", "boom"), "ลองใหม่"],
  ])("%s → Thai sentence with a next step, no raw code", (_n, err, hint) => {
    const text = dataFactoryErrorText(err, true);
    expect(text).not.toMatch(raw);
    expect(text).toContain(hint);
  });

  // D3: failed transcripts and media dropped for want of a local OCR were not reported.
  it("says what a collect left out, and nothing when nothing was", () => {
    expect(dataFactorySkipText(0, 0, true)).toBe("");
    const text = dataFactorySkipText(2, 3, true);
    expect(text).toContain("ไม่สำเร็จ 2 รายการ");
    expect(text).toContain("ไฟล์แนบ 3 ไฟล์ไม่ได้บันทึก");
    // D3f: an unreadable paste is counted too, so the reason no longer blames a missing OCR.
    expect(text).toContain("อ่านไฟล์หรือตรวจข้อมูลผู้ป่วยในไฟล์ไม่ได้");
    expect(text).not.toMatch(raw);
    // D3c: conversations held back for patient data were counted but never told.
    const held = dataFactorySkipText(0, 0, true, 4);
    expect(held).toContain("ไม่ได้เก็บบทสนทนา 4 รายการ เพราะมีข้อมูลระบุตัวผู้ป่วย");
    expect(held).not.toMatch(raw);
  });

  it("keeps a Thai server message as it is, without the HTTP suffix", () => {
    expect(dataFactoryErrorText(new HttpError(409, "มีงานกำลังทำอยู่ รอให้เสร็จก่อน (HTTP 409)", "busy"), true)).toBe("มีงานกำลังทำอยู่ รอให้เสร็จก่อน");
  });

  it("keeps the server text on the English UI", () => {
    expect(dataFactoryErrorText(new HttpError(400, "not a folder: /x (HTTP 400)", "ocr_index_failed"), false)).toContain("not a folder");
  });
});

// Codex review: the import upload lost the 403 (no right) and never sent a 401 to sign-in.
describe("importDataFactoryFile failures", () => {
  afterEach(() => vi.unstubAllGlobals());
  const fail = (status: number, body: object) =>
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })));
  const file = new File(["{}"], "chat.json", { type: "application/json" });

  it("a 403 reads as no right, in Thai", async () => {
    fail(403, { error: "forbidden", message: "Data Factory access requires an owner or admin" });
    const err = await importDataFactoryFile(file).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(HttpError);
    expect(dataFactoryErrorText(err, true)).toContain("ไม่มีสิทธิ์");
  });

  it("a 401 sends the user to sign in", async () => {
    const win = new EventTarget();
    const heard = vi.fn();
    win.addEventListener(UNAUTHORIZED_EVENT, heard);
    vi.stubGlobal("window", win);
    fail(401, { error: "unauthorized" });
    await importDataFactoryFile(file).catch(() => undefined);
    expect(heard).toHaveBeenCalledOnce();
  });
});
