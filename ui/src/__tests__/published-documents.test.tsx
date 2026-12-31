import { act } from "react";
import { settle } from "./fakeDom";
import { expect, it, vi } from "vitest";
import { PublishedDocuments } from "../routes/workspace/PublishedDocuments";
import { elements, json, mountAiPage } from "./mountAiPage";

const state = vi.hoisted(() => ({ publication: "" }));
vi.mock("@tanstack/react-router", async original => ({
  ...await original<typeof import("@tanstack/react-router")>(),
  useSearch: () => state,
  Link: ({ children }: { children: string }) => <a>{children}</a>,
}));
const items = Array.from({ length: 27 }, (_, i) => ({
  id: "SOP-" + i + ":1", document_code: "SOP-" + i, version: 1, department: "OPS", title: "Procedure " + i,
}));

it("pages native publication metadata and shows only the current page", async () => {
  state.publication = "";
  const ui = await mountAiPage(<PublishedDocuments available />, () => json({ items }));
  expect(ui.container.textContent).toContain("Procedure 0");
  expect(ui.container.textContent).not.toContain("Procedure 25");
  await ui.click(elements(ui.container).find(x => x.nodeName === "BUTTON" && /ถัดไป|Next/.test(x.textContent))!);
  expect(ui.container.textContent).toContain("Procedure 26");
  expect(ui.container.textContent).not.toContain("Procedure 0");
});

it("selects the exact published revision without claiming to have its body", async () => {
  state.publication = items[25].id;
  const ui = await mountAiPage(<PublishedDocuments available />, () => json({ items }));
  expect(ui.get("publication-detail").textContent).toContain("Procedure 25");
  expect(ui.get("publication-detail").textContent).toMatch(/เนื้อหา|content/i);
});

it("keeps the paginated contract", async () => {
  state.publication = "";
  const ui = await mountAiPage(<PublishedDocuments available />, () => json({ documents: items.slice(1, 3) }));
  expect(ui.container.textContent).toContain("Procedure 1");
});

it("reads a matching full response", async () => {
  state.publication = items[0].id;
  const ui = await mountAiPage(<PublishedDocuments available />, () => json({ document: { ...items[0], body: "Current text" } }));
  expect(ui.get("publication-detail").textContent).toContain("Current text");
});

it.each([403, 404, 500, 200])("never shows stale or mismatched documents on %i", async code => {
  state.publication = items[0].id;
  const ui = await mountAiPage(<PublishedDocuments available />, () => json({ document: { ...items[1], body: "Wrong text" }, items: [] }, code));
  expect(ui.find("publication-detail")).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
});

it("does not request a publication without access", async () => {
  state.publication = items[0].id;
  const ui = await mountAiPage(<PublishedDocuments available={false} />, () => json({ items }));
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it.each([{ approved: false }, { status: "draft" }, { approved_by: null }, { version: 2 }])("rejects incompatible native rows %j", async patch => {
  state.publication = items[0].id;
  const ui = await mountAiPage(<PublishedDocuments available />, () => json({ items: [{ ...items[0], ...patch }] }));
  expect(ui.find("publication-detail")).toBeNull();
});

it("never treats native metadata as body content", async () => {
  state.publication = items[0].id;
  const ui = await mountAiPage(<PublishedDocuments available />, () => json({ items: [{ ...items[0], body: "Wrong text" }] }));
  expect(ui.get("publication-detail").textContent).not.toContain("Wrong text");
});

it("does not issue a fallback request on network failure", async () => {
  state.publication = items[0].id;
  const ui = await mountAiPage(<PublishedDocuments available />, () => { throw new Error("offline"); });
  expect(ui.find("publication-detail")).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
});

it("removes a previously displayed body when revalidation denies access", async () => {
  state.publication = items[0].id;
  let allowed = true;
  const ui = await mountAiPage(<PublishedDocuments available />, () => allowed
    ? json({ document: { ...items[0], body: "Old text" } })
    : json({ error: "forbidden" }, 403));
  expect(ui.get("publication-detail").textContent).toContain("Old text");
  allowed = false;
  await act(async () => { await ui.client.invalidateQueries(); });
  await settle();
  expect(ui.container.textContent).not.toContain("Old text");
  expect(ui.find("publication-detail")).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(2);
});
