import { useState } from "react";
import { expect, it, vi } from "vitest";
import KnowledgePage from "../components/ai/KnowledgePage";
import { LEARNABLE_EXTENSIONS, MAX_FILE_BYTES, learnable } from "../lib/aiKnowledge";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
}));

const status = { state: "ready", documents: 0, files: [], done: 0, total: 0 };
const added = () => json({ status, added: 1, duplicate: 0, skipped: 0 });
const jpeg = () => new Response(new Uint8Array([255, 216, 255, 217]), { headers: { "Content-Type": "image/jpeg" } });

function file(name: string, size = 1, folder = "") {
  return Object.defineProperties(new File(["x"], name), {
    size: { value: size },
    webkitRelativePath: { value: folder ? `${folder}/${name}` : "" },
  });
}

async function picker(locale = "en", post: () => Response | Promise<Response> = added) {
  const forms: FormData[] = [];
  const ui = await mountAiPage(<KnowledgePage />, (url, init) => {
    if (url.endsWith("/categories")) return json({ categories: [] });
    if (init?.method === "POST") {
      forms.push(init.body as FormData);
      return post();
    }
    return json({ status });
  }, () => window.localStorage.setItem("obserp:locale", locale));
  const drop = ui.get("knowledge-drop");
  const input = ui.get("knowledge-file-input");
  const folder = elements(drop).find(el => el.hasAttribute("webkitdirectory"))!;
  const note = () => ui.get("knowledge-drop-note").textContent;
  ui.fetcher.mockClear();
  return { ...ui, forms, drop, input, folder, note };
}

async function choose(input: FakeElement, ...files: File[]) {
  const currentTarget = { files, value: "synthetic selection" };
  await fire(input, "onChange", { currentTarget });
  expect(currentTarget.value).toBe("");
}

it("prepares an iPhone camera image before adding it with the chosen role", async () => {
  const { get, click, fetcher, forms } = await picker();
  const camera = get("knowledge-camera");
  expect(camera.getAttribute("capture")).toBe("environment");
  expect(camera.hasAttribute("multiple")).toBe(false);
  const open = vi.fn();
  Object.assign(camera, { click: open });
  await click("knowledge-camera-pick");
  expect(open).toHaveBeenCalledOnce();
  await choose(camera);
  expect(fetcher).not.toHaveBeenCalled();
  await fire(get("knowledge-role-select"), "onChange", { target: { value: "hr" } });
  fetcher.mockResolvedValueOnce(jpeg());
  await choose(camera, file("IMG_0051.HEIC"));
  expect(fetcher.mock.calls.filter(([, init]) => init?.method === "POST").map(([url]) => url))
    .toEqual(["/api/v2/storage/files", "/api/v2/ai/knowledge"]);
  const prepare = fetcher.mock.calls[0][1]?.body as FormData;
  expect(prepare.get("purpose")).toBe("prepare_image");
  expect(prepare.get("scope")).toBe("prepare_image");
  expect(forms[0].get("role")).toBe("hr");
  expect(forms[0].get("file")).toMatchObject({ name: expect.stringMatching(/^IMG_0051-[a-z0-9-]+\.jpg$/), type: "image/jpeg", size: 4 });
});

it.each(["jpg", "png", "webp"])("gives a %s camera photo a distinct name even across picks", async ext => {
  const { input, get, forms, fetcher } = await picker();
  fetcher.mockResolvedValueOnce(jpeg()).mockResolvedValueOnce(jpeg());
  await choose(input, file("image.HEIC"), file("image.jpg"));
  fetcher.mockResolvedValueOnce(jpeg());
  await choose(get("knowledge-camera"), file("image." + ext));
  const photos = forms.flatMap(form => form.getAll("file") as File[]);
  expect(photos).toHaveLength(3);
  expect(new Set(photos.map(photo => photo.name)).size).toBe(3);
  for (const photo of photos) {
    expect(photo.name).toMatch(/^image-[a-z0-9-]+\.jpg$/);
    expect(photo.size).toBe(4);
  }
});

it.each(["", "ก".repeat(60) + ".jpg"])("uses a short photo name only after checking the original name (%#)", async name => {
  const { input, forms, fetcher } = await picker();
  fetcher.mockResolvedValueOnce(jpeg());
  await choose(input, new File(["photo"], name, { type: "image/jpeg" }));
  const prepare = fetcher.mock.calls[0][1]?.body as FormData;
  expect(prepare.get("file")).toMatchObject({ name: name || "upload" });
  expect((forms[0].get("file") as File).name).toMatch(/^photo-[a-z0-9-]+\.jpg$/);
  expect(learnable(new File(["data"], "", { type: "application/pdf" }))).toBe(false);
});

it.each([["knowledge-camera", "", ""], ["knowledge-file-input", "IMG_0024", "application/octet-stream"]])(
  "checks a still without an extension or an image MIME through %s before learning", async (pickerId, name, type) => {
    const { get, forms, fetcher } = await picker();
    const png = Uint8Array.from(atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="), c => c.charCodeAt(0));
    fetcher.mockResolvedValueOnce(jpeg());
    await choose(get(pickerId), new File([png], name, { type }));
    expect(fetcher.mock.calls.filter(([, init]) => init?.method === "POST").map(([url]) => url))
      .toEqual(["/api/v2/storage/files", "/api/v2/ai/knowledge"]);
    const body = fetcher.mock.calls[0][1]!.body as FormData;
    expect(body.get("purpose")).toBe("prepare_image");
    expect((body.get("file") as File).name).toBe(name || "upload");
    expect(forms[0].get("file")).toMatchObject({ name: expect.stringMatching(/\.jpg$/), type: "image/jpeg", size: 4 });
  });

it("skips a missing type with no photo header, a mismatched extension and oversized files", async () => {
  const { input, fetcher, forms } = await picker();
  await choose(input, new File(["text"], "unnamed"), new File(["%PDF-"], ""), new File(["GIF89a"], "photo.exe"),
    Object.defineProperty(new File(["GIF89a"], "oversized"), "size", { value: MAX_FILE_BYTES + 1 }));
  expect(fetcher).not.toHaveBeenCalled();
  expect(forms).toHaveLength(0);
});

it("keeps a nameless photo out of the library when the server cannot verify it", async () => {
  const { get, fetcher, forms, note } = await picker();
  fetcher.mockResolvedValueOnce(json({ reason: "unsafe_or_unsupported_file" }, 422));
  await choose(get("knowledge-camera"), new File([new Uint8Array([255, 216, 255, 217])], ""));
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual(["/api/v2/storage/files"]);
  expect(forms).toHaveLength(0);
  expect(note()).toContain("not approved for storage or sharing");
});

it.each(["choose_operating_site", "identity_changed", "operating_site_changed"])("stops the batch on %s", async error => {
  const { input, fetcher, forms, note } = await picker();
  fetcher.mockResolvedValueOnce(json({ error }, 409));
  await choose(input, file("first.jpg"), file("second.heic"), file("third.pdf"));
  expect(fetcher).toHaveBeenCalledOnce();
  expect(forms).toHaveLength(0);
  expect(note()).toMatch(/branch|account/i);
});

it.each(["th", "en"])("explains an unavailable review without retrying a held photo or direct PDF (%s)", async locale => {
  const refusal = () => json({ error: "attachment_review_unavailable", message: "ข้อมูลลับ private-detail" }, 503);
  const { get, input, fetcher, note, forms } = await picker(locale, refusal);
  const hint = locale === "th" ? "ยังตรวจไฟล์ไม่ได้" : "File review is unavailable";
  fetcher.mockResolvedValueOnce(refusal());
  await choose(get("knowledge-camera"), file("synthetic.heic"));
  expect(note()).toContain(hint);
  expect(forms).toHaveLength(0);
  await choose(input, file("synthetic.pdf"));
  expect(note()).toContain(hint);
  expect(note()).not.toMatch(/ข้อมูลลับ|private-detail|503|synthetic/);
  expect(forms).toHaveLength(1);
  expect(fetcher.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(2);
});

it("reports rejected fields separately from files already added", async () => {
  const { input, note } = await picker("en", () => json({ status, added: 1, skipped: 0, review_issues: { knowledge_fields_unverified: 1, attachment_review_unavailable: 1 } }));
  await choose(input, file("receipt.pdf"), file("memo.txt"), file("box.pdf"));
  expect(note()).toContain("Added 1 file");
  expect(note()).toContain("Check the numbers");
  expect(note()).toContain("File review is unavailable");
});

it("explains a field verification failure without showing the underlying numbers", async () => {
  const { input, note } = await picker("th", () => json({ error: "knowledge_fields_unverified", message: "private-detail" }, 422));
  await choose(input, file("receipt.pdf"));
  expect(note()).toContain("ตรวจสอบตัวเลข");
  expect(note()).not.toMatch(/ผู้ป่วย|private-detail/);
});

it("keeps the hold notice with a successful upload in the same selection", async () => {
  const { input, fetcher, note, forms } = await picker();
  fetcher.mockResolvedValueOnce(json({ error: "unsafe_attachment", reason: "unsafe_or_unsupported_file" }, 422));
  await choose(input, file("held.heic"), file("ok.txt"));
  expect(note()).toContain("not approved for storage or sharing");
  expect(note()).toContain("Added 1 file");
  expect(forms[0].getAll("file").map(f => (f as File).name)).toEqual(["ok.txt"]);
});

it.each([403, 422, 200])("never adds the original if photo preparation fails (%i)", async status => {
  const { input, fetcher, forms, note } = await picker();
  fetcher.mockResolvedValueOnce(new Response("unchecked", { status, headers: { "Content-Type": "image/png" } }));
  await choose(input, file("private.avif"));
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual(["/api/v2/storage/files"]);
  expect(forms).toHaveLength(0);
  expect(note()).not.toContain("private");
});

it("prepares JPEG and HEIF scans, keeping the folder and other files on refusal", async () => {
  const { folder, forms, fetcher, note } = await picker();
  fetcher.mockResolvedValueOnce(json({}, 422));
  fetcher.mockResolvedValueOnce(new Response(new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]), { headers: { "Content-Type": "image/png" } }));
  fetcher.mockResolvedValueOnce(jpeg());
  await choose(folder, file("skip.heic", 1, "desk"), file("image.HEIF", 1, "desk"), file("scan.JPEG", 1, "desk"));
  expect(forms[0].get("folder")).toBe("desk");
  expect(forms[0].getAll("file").map(f => (f as File).name)).toEqual([
    expect.stringMatching(/^image-[a-z0-9-]+\.png$/), expect.stringMatching(/^scan-[a-z0-9-]+\.jpg$/),
  ]);
  expect(note()).toMatch(/server skipped 1 file/i);
});

it("preserves the client extension rules and the inclusive 16 MiB limit", () => {
  expect(MAX_FILE_BYTES).toBe(16 * 1024 * 1024);
  for (const ext of LEARNABLE_EXTENSIONS) expect(learnable(file("sample" + ext.toUpperCase(), MAX_FILE_BYTES))).toBe(true);
  for (const name of ["clip.MoV", "a.pdf.mp4", ".pdf", "missing", "file.", "bad.exe"]) expect(learnable(file(name))).toBe(false);
  expect(learnable(file("a.PdF", MAX_FILE_BYTES + 1))).toBe(false);
});

it.each(["th", "en"])("describes the limits before both pickers and preserves the file filter (%s)", async locale => {
  const { get, drop, input } = await picker(locale);
  expect(input.getAttribute("accept")).toBe(LEARNABLE_EXTENSIONS.join(","));
  const id = get("knowledge-pick").getAttribute("aria-describedby");
  const hint = elements(drop).find(el => id && el.getAttribute("id") === id);
  expect(hint).toBeDefined();
  expect(hint?.textContent).toMatch(locale === "th" ? /ไม่รองรับวิดีโอ/ : /videos? (are|is) not supported/i);
  expect(hint?.textContent).toMatch(/\.mov/i);
  expect(hint?.textContent).toMatch(/pdf/i);
  expect(hint?.textContent).toContain("16 MiB");
  expect(elements(drop).filter(el => el.nodeName === "BUTTON" && el.getAttribute("aria-describedby") === id)).toHaveLength(3);
});

it.each(["th", "en"])("rejects a video locally without refreshing and lets the next selection through (%s)", async locale => {
  const { get, input, fetcher, forms, note } = await picker(locale);
  await choose(input, file("private.MOV"));
  expect(fetcher).not.toHaveBeenCalled();
  expect(get("knowledge-drop-note").getAttribute("role")).toBe("status");
  expect(note()).toMatch(locale === "th" ? /ไม่รองรับวิดีโอ/ : /videos? (are|is) not supported/i);
  expect(note()).toContain(locale === "th" ? "เลือกเอกสาร" : "Choose another");
  expect(note()).not.toMatch(/private|ใหญ่เกิน|too large|added/i);
  expect(get("knowledge-pick").hasAttribute("disabled")).toBe(false);
  await choose(input, file("second.PdF", MAX_FILE_BYTES));
  expect(forms).toHaveLength(1);
  expect((forms[0].get("file") as File).name).toBe("second.PdF");
  expect(note()).toContain(locale === "th" ? "เพิ่ม 1 ไฟล์" : "Added 1 file");
  expect(note()).not.toMatch(/วิดีโอ|video/i);
});

it.each(["th", "en"])("explains oversize without calling a supported file unsupported (%s)", async locale => {
  const { input, note, fetcher } = await picker(locale);
  await choose(input, file("private.pdf", MAX_FILE_BYTES + 1));
  expect(fetcher).not.toHaveBeenCalled();
  expect(note()).toMatch(locale === "th" ? /เกิน 16 MiB/ : /over 16 MiB/i);
  expect(note()).toContain(locale === "th" ? "เลือกเอกสาร" : "Choose another");
  expect(note()).not.toMatch(/private|unsupported|ไม่รองรับ|video|วิดีโอ/i);
});

it("keeps the first mixed folder result visible and reports actual additions, duplicates and separate skip reasons", async () => {
  const ready = { ...status, documents: 1, files: [{ id: "1", name: "fixture", state: "ready" }] };
  const { get, folder, forms, note } = await picker("en", () => json({ status: ready, added: 1, duplicate: 1, skipped: 1 }));
  await fire(get("knowledge-role-select"), "onChange", { target: { value: "hr" } });
  const path = "private/team";
  await choose(folder, file("one.DOCX", 1, path), file("two.csv", 1, path), file("three.txt", 1, path),
    file("secret.mov", MAX_FILE_BYTES + 1, path), file("secret.PDF", MAX_FILE_BYTES + 1, path), file("secret.exe", 1, "other"));
  expect(forms).toHaveLength(1);
  expect(forms[0].get("folder")).toBe(path);
  expect(forms[0].get("role")).toBe("hr");
  expect(forms[0].getAll("file").map(f => (f as File).name)).toEqual(["one.DOCX", "two.csv", "three.txt"]);
  expect(get("library-upload-toggle").getAttribute("aria-expanded")).toBe("true");
  expect(note()).toContain("Added 1 file");
  expect(note()).toMatch(/1 duplicate/i);
  expect(note()).toMatch(/2 files? .*unsupported/i);
  expect(note()).toMatch(/1 file over 16 MiB/i);
  expect(note()).toMatch(/server skipped 1 file/i);
  expect(note()).not.toMatch(/private|secret|one\.DOCX|other/i);
});

it("does not reopen a manually closed drawer or guess why the server skipped a permitted extension", async () => {
  let finish!: (response: Response) => void;
  const response = new Promise<Response>(resolve => { finish = resolve; });
  const { get, input, click, note, fetcher } = await picker("en", () => response);
  fetcher.mockResolvedValueOnce(jpeg());
  await choose(input, file("scan.jpg"));
  expect(get("knowledge-pick").hasAttribute("disabled")).toBe(true);
  await click("library-upload-toggle");
  finish(json({ status, added: 0, duplicate: 0, skipped: 1 }));
  await settle();
  expect(get("library-upload-toggle").getAttribute("aria-expanded")).toBe("false");
  await click("library-upload-toggle");
  expect(note()).toBe("Server skipped 1 file");
});

async function pendingDrop(drop: FakeElement) {
  let finish!: (f: File) => void;
  const entry = { isFile: true, name: "old.pdf", fullPath: "/old/old.pdf", file: (done: typeof finish) => { finish = done; } };
  const items = [{ webkitGetAsEntry: () => entry }];
  // @ts-expect-error The fake DOM dispatches drop events but its handler union omits them.
  await fire(drop, "onDrop", { preventDefault() {}, dataTransfer: { items } });
  return async () => { finish(file(entry.name)); await settle(); };
}

it("does not post a late folder read after changing workspaces", async () => {
  function Workspace() {
    const [branch, setBranch] = useState("A");
    return <><button data-testid="switch" onClick={() => setBranch("B")} /><KnowledgePage key={branch} /></>;
  }
  const { get, click, fetcher } = await mountAiPage(<Workspace />, url =>
    url.endsWith("/categories") ? json({ categories: [] }) : added());
  const finish = await pendingDrop(get("knowledge-drop"));
  await click("switch");
  await finish();
  expect(fetcher.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(0);
});

it("locks out a concurrent pick while a dropped directory is being read", async () => {
  const { drop, input, forms, get } = await picker();
  const finish = await pendingDrop(drop);
  await choose(input, file("other.pdf"));
  expect(forms).toHaveLength(0);
  await finish();
  expect(forms).toHaveLength(1);
  expect(forms[0].get("file")).toMatchObject({ name: "old.pdf" });
  expect(get("knowledge-pick").hasAttribute("disabled")).toBe(false);
});

it("rejects an unsupported drop without requests and keeps a dropped folder's role and duplicate result", async () => {
  const { get, drop, fetcher, forms, note } = await picker("th", () => json({ status, added: 0, duplicate: 1, skipped: 0 }));
  const preventDefault = vi.fn();
  // @ts-expect-error The fake DOM dispatches drop events but its handler union omits them.
  await fire(drop, "onDrop", { preventDefault, dataTransfer: { items: [], files: [file("private.mp4"), file("secret.exe")] } });
  expect(preventDefault).toHaveBeenCalled();
  expect(fetcher).not.toHaveBeenCalled();
  expect(note()).toContain("ไม่รองรับวิดีโอ");
  await fire(get("knowledge-role-select"), "onChange", { target: { value: "accountant" } });
  const entries = ["keep.TXT", "secret.MOV"].map(name => ({
    name, isFile: true, fullPath: "/private/" + name, file: (done: (f: File) => void) => done(file(name)),
  }));
  const readEntries = vi.fn().mockImplementationOnce(done => done(entries)).mockImplementation(done => done([]));
  const items = [{ webkitGetAsEntry: () => ({ name: "private", createReader: () => ({ readEntries }) }) }];
  // @ts-expect-error The same drop handler also walks browser directory entries.
  await fire(drop, "onDrop", { preventDefault, dataTransfer: { items } });
  expect(forms).toHaveLength(1);
  expect(forms[0].get("folder")).toBe("private");
  expect(forms[0].get("role")).toBe("accountant");
  expect(forms[0].getAll("file").map(f => (f as File).name)).toEqual(["keep.TXT"]);
  expect(note()).toContain("ไฟล์ซ้ำ 1 ไฟล์");
  expect(note()).toContain("ไม่รองรับวิดีโอ");
  expect(note()).not.toMatch(/private|keep|secret|ซ้ำทั้งหมด|เพิ่ม 1 ไฟล์/);
});

it("keeps a refused upload private and supports reselecting the same file for a duplicate-only response", async () => {
  let attempt = 0;
  const { input, get, note, forms } = await picker("en", () => attempt++
    ? json({ status, added: 0, duplicate: 1, skipped: 0 })
    : json({ message: "private/team/denied.pdf" }, 403));
  const selection = file("denied.pdf");
  await choose(input, selection);
  expect(note()).toMatch(/access denied|permission/i);
  expect(note()).not.toMatch(/private|denied\.pdf|added|unsupported/i);
  expect(get("knowledge-pick").hasAttribute("disabled")).toBe(false);
  await choose(input, selection);
  expect(forms).toHaveLength(2);
  expect(note()).toMatch(/1 duplicate/i);
  expect(note()).not.toMatch(/permission|added 1|unsupported/i);
});
