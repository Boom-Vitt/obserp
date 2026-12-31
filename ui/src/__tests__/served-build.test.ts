import { QueryClient } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { checkServedBuild, holdReload, noteInput, watchServedBuild, watchWrites } from "../lib/servedBuild";

afterEach(() => vi.unstubAllGlobals());

const page = (entry: string) =>
  `<script type="module" crossorigin src="/assets/${entry}"></script><link rel="stylesheet" crossorigin href="/assets/index-a1.css">`;

/** A window running index-old.js while the daemon serves `served()`; returns the reload spy. `focus` is what
 * has focus in it: nothing, or a field (`editable`) while the window itself has focus. */
function openWindow(served: () => string, focus = { editable: false }) {
  const store = new Map<string, string>();
  vi.stubGlobal("sessionStorage", {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => void store.set(key, value),
  });
  vi.stubGlobal("document", {
    head: { innerHTML: page("index-old.js") },
    hasFocus: () => focus.editable,
    activeElement: { matches: () => focus.editable },
  });
  vi.stubGlobal("fetch", async () => new Response(page(served())));
  return vi.fn();
}

it("a new served build reloads the window when no field holds typed input, and waits while one does", async () => {
  let served = "index-old.js";
  const reload = openWindow(() => served);

  // The build this window runs: nothing to do.
  await checkServedBuild(reload);
  expect(reload).not.toHaveBeenCalled();

  // An install serves a new entry script while a half-typed field is on screen: the reload waits.
  served = "index-new.js";
  const field = { isConnected: true, value: "ค่ายา 120" };
  noteInput({ target: field } as unknown as Event);
  await checkServedBuild(reload);
  expect(reload).not.toHaveBeenCalled();

  // The field was saved and emptied: the next check reloads, and only once for this build.
  field.value = "";
  await checkServedBuild(reload);
  expect(reload).toHaveBeenCalledTimes(1);
  await checkServedBuild(reload);
  expect(reload).toHaveBeenCalledTimes(1);
});

it("a voice recording holds the reload until it stops", async () => {
  const reload = openWindow(() => "index-new.js");
  const stopRecording = holdReload(); // what the chat holds while it records
  await checkServedBuild(reload);
  expect(reload).not.toHaveBeenCalled();

  stopRecording();
  await checkServedBuild(reload);
  expect(reload).toHaveBeenCalledTimes(1);
});

it("a file upload in flight holds the reload until it settles", async () => {
  const reload = openWindow(() => "index-new.js");
  const cache = new QueryClient();
  watchWrites(cache);
  let finish = () => {};
  const upload = cache
    .getMutationCache()
    .build(cache, { mutationFn: () => new Promise<void>((done) => (finish = done)) })
    .execute(undefined);
  await checkServedBuild(reload);
  expect(reload).not.toHaveBeenCalled();

  finish();
  await upload;
  await checkServedBuild(reload);
  expect(reload).toHaveBeenCalledTimes(1);
});

it("a member in a text field holds the reload, even before typing anything", async () => {
  const focus = { editable: true };
  const reload = openWindow(() => "index-new.js", focus);
  await checkServedBuild(reload);
  expect(reload).not.toHaveBeenCalled();

  focus.editable = false; // left the field
  await checkServedBuild(reload);
  expect(reload).toHaveBeenCalledTimes(1);
});

it("a window coming back into view checks at once, since a hidden one runs no timers", () => {
  const on = new Map<string, () => void>();
  const listen = (type: string, fn: () => void) => void on.set(type, fn);
  const doc = { visibilityState: "hidden", addEventListener: listen, head: { innerHTML: page("index-old.js") } };
  const fetch = vi.fn(async () => new Response(page("index-old.js")));
  vi.stubGlobal("document", doc);
  vi.stubGlobal("window", { addEventListener: listen, setInterval: () => 0 });
  vi.stubGlobal("fetch", fetch);
  watchServedBuild();

  on.get("visibilitychange")?.(); // hidden: no check
  expect(fetch).not.toHaveBeenCalled();
  doc.visibilityState = "visible";
  on.get("visibilitychange")?.();
  expect(fetch).toHaveBeenCalledTimes(1);
});
