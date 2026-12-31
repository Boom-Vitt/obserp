import { afterEach, expect, it, vi } from "vitest";
import { chatKeys } from "../components/ai/chatHistory";
import { attachmentErrorText, AttachmentRejected, prepareLocalFile, uploadStoredAttachment } from "../lib/storageFilesApi";
import { setWorkspace } from "../lib/workspaceFetch";

afterEach(() => { setWorkspace(); vi.unstubAllGlobals(); });
it("keeps restored chat and turn pointers separate per user, branch and bot", () => {
  const scopes = [["org", "user", null], ["org", "user", "00001"], ["org", "user", "00002"], ["org", "other", "00001"]];
  const keys = scopes.flatMap(scope => [null, "bot"].flatMap(bot => Object.values(chatKeys(bot, JSON.stringify(scope)))));
  expect(new Set(keys).size).toBe(keys.length);
  expect(keys).not.toContain(chatKeys("bot").erpKey);
});

it("reports a stale room without blaming the Mac or resending outside that room", async () => {
  const send = phone();
  send.mockResolvedValue(new Response('{"error":"not_found"}', { status: 404 }));
  const error = await uploadStoredAttachment(new File(["test"], "IMG.jpg"), { conversationId: "old" }).catch(e => e);
  expect(error).toBeInstanceOf(AttachmentRejected);
  expect(attachmentErrorText(error, true)).toContain("แชทใหม่");
  expect(attachmentErrorText(error, false)).toContain("new chat");
  expect(send).toHaveBeenCalledOnce();
});

function phone() {
  vi.stubGlobal("window", { webkit: { messageHandlers: { obserpNative: {} } } });
  const transport = vi.fn(async (_url: string, _init: RequestInit) => new Response("ok"));
  vi.stubGlobal("fetch", transport);
  return transport;
}
it("reads an iOS temporary file before handing the form to WebKit and preserves the name", async () => {
  const send = phone();
  const ref = new File(["test bytes"], "ใบเสร็จ.HEIC", { type: "image/heic" });
  const read = vi.spyOn(ref, "arrayBuffer");
  const request = prepareLocalFile(ref, "prepare_image");
  expect(read).toHaveBeenCalledOnce();
  await request;
  const form = send.mock.calls[0][1].body as FormData;
  const copy = form.get("file") as File;
  expect([copy.name, copy.type, await copy.text()]).toEqual([ref.name, ref.type, "test bytes"]);
  expect(form.get("purpose")).toBe("prepare_image");
});
it("does not send a missing file or retry it as empty", async () => {
  const send = phone();
  const ref = new File(["test"], "IMG.jpg");
  vi.spyOn(ref, "arrayBuffer").mockRejectedValue(new DOMException("unavailable", "NotReadableError"));
  await expect(uploadStoredAttachment(ref)).rejects.toMatchObject({ reason: "file_unreadable" });
  expect(send).not.toHaveBeenCalled();
});
it("stops a picker read that straddles a branch change", async () => {
  const send = phone();
  setWorkspace({ orgId: "test", site: "00001" });
  const request = prepareLocalFile(new File(["test"], "IMG.jpg"), "prepare_image");
  setWorkspace({ orgId: "test", site: "00002" });
  await expect(request).rejects.toMatchObject({ reason: "operating_site_changed" });
  expect(send).not.toHaveBeenCalled();
});
