import { submitVatBoundary } from "./hospitalVatInput";
import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { randomBytes } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setFlagsFromString, writeHeapSnapshot } from "node:v8";
import { runInNewContext } from "node:vm";
import { act } from "react";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { apportionVat, calculateDf, createSimLedger, HospitalIngestError, ingestHl7, type SimLedger } from "../components/hospital/engine";
import { demoBiomedAssets, demoOverview, sampleMessages } from "../components/hospital/fixtures";
import { fetchHospitalOverview, postHisIngest } from "../lib/hospitalApi";
import { I18nProvider } from "../lib/i18n";
import { HospitalPage } from "../routes/hospital";
import { byTestId, FakeDocument, FakeElement, FakeNode } from "./fakeDom";

// Exercise legacy fixture transitions explicitly. The real loader rejects missing or
// seeded books and strips sample messages (hospital.test.ts).
vi.mock("../components/hospital/source", async importOriginal => ({
  ...await importOriginal<typeof import("../components/hospital/source")>(),
  loadOverview: async () => {
    const live = await fetchHospitalOverview();
    const data = live ?? demoOverview();
    const messages = sampleMessages(data.sample_hl7, data.as_of);
    return live ? { source: "live", data, messages } : { source: "demo", data, messages, assets: demoBiomedAssets(data.as_of) };
  },
}));

// Each row runs a sequence of server answers and user steps through the real hospital page.
// After every step it checks the source label, whether figures are on screen, and which
// requests left the browser (T3 fix r2). Isolated renders miss these cases.
// Round 3 adds answers that arrive late (a deferred reply), remounts that keep the QueryClient,
// and a check of what the page still holds in memory.
// Round 4 adds submissions paused offline, live → demo → live, the bytes on the wire and a
// whole-page memory check after a refusal or a replaced editor.
// Round 5 adds paused sends whose editor goes, late refusals after the draft changed, and
// credits answered by the demo engine holding the charge they reverse.
// Round 6 searches a heap snapshot for the patient id, which also finds copies held in a closure's scope.
// Round 7 waits one idle second instead of a render before that search, and checks the ledger's balances.

type Plain = number | "network" | { status: number; body: unknown } | ((body: never) => Response);
type Reply = Plain | Promise<Plain>;
type Sent = { path: string; body: { hl7?: string } | null; text: string | null };

let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let queues: Record<string, Reply[]> = {};
let sent: Sent[] = [];

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const ok = (body: unknown): Plain => ({ status: 200, body });

async function answer(reply: Reply, body: unknown): Promise<Response> {
  const r = await reply;
  if (r === "network") throw new TypeError("Failed to fetch");
  if (typeof r === "number") return json(r, { error: `server said no ${r}` });
  if (typeof r === "function") return r(body as never);
  return json(r.status, r.body);
}

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, { document: doc, HTMLIFrameElement: class {} });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
    const path = String(input).replace(/^.*\/api\/v2\/hospital\//, "");
    const body = init?.body ? JSON.parse(String(init.body)) : null;
    sent.push({ path, body, text: init?.body ? String(init.body) : null });
    const queue = queues[path] ?? [];
    return answer((queue.length > 1 ? queue.shift() : queue[0]) ?? 404, body); // the last answer repeats
  }));
  // The fake DOM has no <dialog>; the record view only needs these to exist.
  Object.assign(FakeElement.prototype, { showModal() {}, close() {} });
  ({ createRoot } = await import("react-dom/client"));
});

afterAll(() => {
  vi.unstubAllGlobals();
});

beforeEach(() => {
  queues = {};
  sent = [];
  onlineManager.setOnline(true);
});

const settle = async () => {
  for (let i = 0; i < 6; i++) await act(async () => new Promise((r) => setTimeout(r, 0)));
};

const reactProps = (el: FakeNode) => {
  const key = Object.keys(el).find((k) => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, Record<string, (e: unknown) => void>>)[key];
};
async function fire(el: FakeNode, handler: "onChange" | "onClick" | "onSubmit", target: Record<string, unknown> = {}) {
  const props = reactProps(el);
  // Not awaited: a handler waiting on a deferred reply must not hold the step.
  await act(async () => {
    void props[handler]({ target, preventDefault() {} });
  });
  await settle();
}

// A reply the row releases later, so an answer can arrive after a switch or a remount.
function later() {
  let resolve!: (r: Plain) => void;
  const reply = new Promise<Plain>((r) => (resolve = r));
  const release = (r: Plain) => async () => {
    await act(async () => resolve(r));
    await settle();
  };
  return { reply, release, resolve };
}

function all(root: FakeNode | null, tag: string, out: FakeElement[] = []): FakeElement[] {
  for (const child of root?.childNodes ?? []) {
    if (child instanceof FakeElement && child.tagName === tag) out.push(child);
    all(child, tag, out);
  }
  return out;
}

function byId(root: FakeNode, id: string): FakeElement | null {
  for (const child of root.childNodes) {
    if (child instanceof FakeElement && child.getAttribute("id") === id) return child;
    const found = byId(child, id);
    if (found) return found;
  }
  return null;
}

const session = {
  authenticated: true,
  hospital: true,
  email: "finance@example.com",
  role: "member",
  permissions: ["hospital_finance:access", "hospital_finance:create", "doctor_fees:access", "mixed_vat:access", "pharmacy_stock:access"],
};

async function mountPage(qc = new QueryClient(), permissions = session.permissions) {
  const view = doc.createElement("div");
  doc.body.appendChild(view);
  const root = createRoot(view as unknown as HTMLElement);
  await act(async () => {
    root.render(
      <QueryClientProvider client={qc}>
        <I18nProvider>
          <AuthContext.Provider value={{ status: "authenticated", ready: true, session: { ...session, permissions }, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
            <HospitalPage />
          </AuthContext.Provider>
        </I18nProvider>
      </QueryClientProvider>,
    );
  });
  await settle();
  const refetch = async () => {
    await act(async () => {
      void qc.refetchQueries({ queryKey: ["hospital", "overview"] });
    });
    await settle();
  };
  const unmount = async () => {
    await act(async () => root.unmount());
  };
  return { view, refetch, qc, unmount };
}

// What the page's mutations still hold once they settle.
const held = (qc: QueryClient) => JSON.stringify(qc.getMutationCache().getAll().map((m) => m.state.variables));

// Everything the mounted page still holds: every component's props and hook state in React's current
// tree, and what the editor's DOM node keeps. Functions and DOM nodes are not followed.
type Fiber = { memoizedProps: unknown; memoizedState: unknown; child: Fiber | null; sibling: Fiber | null };
function pageMemory(view: FakeElement): string {
  const out: string[] = [];
  const seen = new Set<unknown>();
  const skip = new Set(["_owner", "_debugOwner", "return", "child", "sibling", "alternate", "stateNode", "next"]);
  const walk = (v: unknown, depth: number): void => {
    if (typeof v === "string") out.push(v);
    if (!v || typeof v !== "object" || depth > 12 || seen.has(v) || v instanceof FakeNode) return;
    seen.add(v);
    for (const [k, x] of Object.entries(v)) if (!skip.has(k)) walk(x, depth + 1);
  };
  const visit = (fiber: Fiber | null): void => {
    for (let f = fiber; f; f = f.sibling) {
      walk(f.memoizedProps, 0);
      // A function component's hooks are a list linked by next; anything else is one object.
      for (let h = f.memoizedState as Record<string, unknown> | null; h && typeof h === "object"; h = (h.next ?? null) as typeof h) walk(h, 0);
      visit(f.child);
    }
  };
  const container = Object.entries(view).find(([k]) => k.startsWith("__reactContainer$"))![1] as { stateNode: { current: Fiber } };
  visit(container.stateNode.current);
  for (const t of all(view, "TEXTAREA")) {
    const node = t as unknown as { value?: unknown; defaultValue?: unknown };
    out.push(String(node.value ?? ""), String(node.defaultValue ?? ""), t.textContent);
  }
  return out.join("\n");
}
const nothingHeld = ({ qc, view }: { qc: QueryClient; view: FakeElement }) => {
  expect(held(qc), "mutation memory").not.toContain("LEAK");
  expect(pageMemory(view), "page memory").not.toContain("LEAK");
};
// A patient whose id is made at run time and kept reversed, so any forward copy in the heap was made by
// the page. A heap snapshot after a forced GC sees what JSON and the React tree cannot: a closure's scope.
const forceGc = (setFlagsFromString("--expose-gc"), runInNewContext("gc") as () => void);
function hiddenPatient() {
  const kept = randomBytes(16).toString("hex");
  const id = () => [...kept].reverse().join("");
  const message = () => withPatient(sample).replace("HN-LEAK-0001", `HN-${id()}`);
  const inHeap = () => {
    forceGc();
    const dir = mkdtempSync(join(tmpdir(), "hx-heap-"));
    try {
      return readFileSync(writeHeapSnapshot(join(dir, "page.heapsnapshot"))).includes(id());
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  };
  return {
    type: async (view: FakeElement) => typeIn(message())(view),
    sent: () => expect(wire()).toEqual([asEntered(message())]),
    shown: (view: FakeElement) => expect(editor(view)).toBe(message()),
    kept: () => expect(inHeap(), "the patient id is in the heap").toBe(true),
    gone: (ctx: { qc: QueryClient; view: FakeElement }) => (nothingHeld(ctx), expect(inHeap(), "the patient id is in the heap").toBe(false)),
  };
}
const wire = (path = "his-ingest") => sent.filter((s) => s.path === path).map((s) => s.text);

const overview = demoOverview();
const live = { ...overview, demo: false, persistence: "postgres" };
// A server that marks stock says real_stock on every answer; an older one leaves it out.
const unmarked = { ...overview, demo: true, persistence: "postgres" };
const seeded = { ...unmarked, pharmacy: { ...overview.pharmacy, real_stock: false } };
const seededWithRealStock = { ...seeded, pharmacy: { ...overview.pharmacy, real_stock: true } };
const sample = sampleMessages(overview.sample_hl7, overview.as_of)[0].hl7;
const withPatient = (hl7: string) =>
  hl7
    .split("\r")
    .flatMap((s) => (s.startsWith("PID") ? ["PID|1||HN-LEAK-0001^^^DGH^MR||LEAKNAME^PATIENT||19800101|F", "NK1|1|LEAKKIN^MOTHER"] : [s]))
    .concat("DG1|1||LEAKDX^Leak diagnosis")
    .join("\r");

const LIVE = "ข้อมูลจริง";
const DEMO = "ข้อมูลสาธิต";
const MIXED = "ข้อมูลสาธิต ยกเว้นคลังยา";
const QUALIFIED = "ข้อมูลสาธิต คลังยาอาจมาจากสต็อกจริง"; // never contains the live label "ข้อมูลจริง"
const ALL_SAMPLE = "ตัวเลขทั้งหมดเป็นข้อมูลตัวอย่าง";
const REFUSED = "ขอสิทธิ์";
// The server's answer to the sample charge message: a 15,560 baht journal.
const posted = ingestHl7(createSimLedger({ as_of: overview.as_of, entities: overview.entities }), sample);
const edit = (hl7: string, name: string, change: (fields: string[]) => void) =>
  hl7
    .split("\r")
    .map((s) => {
      if (!s.startsWith(`${name}|`)) return s;
      const f = s.split("|");
      change(f);
      return Array.from(f, (v) => v ?? "").join("|");
    })
    .join("\r");

const openFirstRow = (table: string) => async (view: FakeElement) => {
  const row = all(byTestId(view, table), "TR").find((tr) => tr.hasAttribute("data-opens"));
  expect(row, `${table} has a row to open`).toBeDefined();
  await fire(row!, "onClick", { closest: () => null });
};
async function compareFees(view: FakeElement) {
  const inputs = all(byId(view, "hx-panel-df")!, "INPUT");
  for (const [i, value] of ["1250.55", "70", "0", "0"].entries()) {
    await fire(inputs[i], "onChange", { value });
  }
  await panelForm("df")(view);
}

const enterBelowThreshold = (view: FakeElement) => submitVatBoundary(view, 8999);
const panelForm = (panel: string) => async (view: FakeElement) => fire(all(byId(view, `hx-panel-${panel}`)!, "FORM")[0], "onSubmit");
const click = (testId: string) => async (view: FakeElement) => fire(byTestId(view, testId)!, "onClick");
const typeIn = (hl7: string) => async (view: FakeElement) => fire(byTestId(view, "hl7-message")!, "onChange", { value: hl7 });
const sendEdited = (hl7: string) => async (view: FakeElement) => {
  await typeIn(hl7)(view);
  await confirmPost(view);
};
const pickSample = (id: string) => async (view: FakeElement) => fire(byTestId(view, "hl7-sample")!, "onChange", { value: id });
const network = (on: boolean) => async () => {
  await act(async () => onlineManager.setOnline(on));
  await settle();
};
const inOrder = (...acts: Array<(view: FakeElement) => Promise<void>>) => async (view: FakeElement) => {
  for (const a of acts) await a(view);
};
const confirmPost = inOrder(click("hl7-send"), click("hl7-confirm"));
const confirmReplay = inOrder(click("hl7-replay"), click("hl7-confirm"));
// What the box shows: its value once set, else its default, as a browser does.
const editor = (view: FakeElement) => {
  const node = byTestId(view, "hl7-message") as unknown as { value?: unknown; defaultValue?: unknown };
  return String(node.value ?? node.defaultValue);
};
const asEntered = (hl7: string) => JSON.stringify({ hl7 });
const messages = sampleMessages(overview.sample_hl7, overview.as_of);
const credit = messages.find((m) => m.id === "credit")!.hl7;
// The reviewer's credit: FT1-11 is U+001C (the MLLP end byte) and a final pipe follows it. The Go parser
// refuses it; with the final pipe stripped, its frame trimming empties FT1-11 and the credit becomes a void.
const creditFS = edit(credit, "FT1", (f) => { f[11] = "\x1c"; f.splice(12, f.length, ""); });
// The room credit with its payer split and a final pipe: 10,000 insurer and 2,500 self-pay, which the charge left.
const creditAmount = edit(credit, "FT1", (f) => void f.push(""));
// The same credit as all self-pay: 12,500 baht against the 2,500 self-pay the charge left, so it is refused.
const creditOverSelfPay = edit(credit, "FT1", (f) => void f.splice(12, f.length, ""));
// A newer draft of each sample: FT1-10, the quantity, changed.
const typed = edit(sample, "FT1", (f) => void (f[10] = "2"));
const typedCredit = edit(credit, "FT1", (f) => void (f[10] = "2"));
// Answers like the server: a demo ledger that holds the sample charge posts or refuses each message,
// and keeps each answer so a row can check what the ledger did.
const holdingCharge = () => {
  const ledger = createSimLedger({ as_of: overview.as_of, entities: overview.entities });
  ingestHl7(ledger, sample);
  const answers: Array<[string, number]> = [];
  return Object.assign((body: { hl7: string }) => {
    try {
      const result = ingestHl7(ledger, body.hl7);
      answers.push([result.status, result.posted_satang]);
      return json(200, result);
    } catch (e) {
      if (e instanceof HospitalIngestError) return json(e.status, { error: e.code, detail: e.message });
      throw e;
    }
  }, { answers, ledger });
};
// What posts moved in a ledger since an earlier copy: the change per GL account and the HIS total.
// Each balance's change on its own, keyed gl|entity|day|account and his|day|payer; unchanged balances are left out.
const moved = (from: SimLedger, to: SimLedger) => {
  const keyed = (l: SimLedger) =>
    new Map<string, number>([
      ...Object.entries(l.gl).map(([k, v]) => [`gl|${k}`, v] as const),
      ...Object.entries(l.his).flatMap(([at, payers]) => Object.entries(payers).map(([payer, v]) => [`his|${at}|${payer}`, v ?? 0] as const)),
    ]);
  const a = keyed(from);
  const b = keyed(to);
  return Object.fromEntries(
    [...new Set([...a.keys(), ...b.keys()])].map((k) => [k, (b.get(k) ?? 0) - (a.get(k) ?? 0)] as const).filter(([, d]) => d !== 0),
  );
};
const total = (m: Record<string, number>, prefix: "gl|" | "his|", suffix = "") =>
  Object.entries(m).filter(([k]) => k.startsWith(prefix) && k.endsWith(suffix)).reduce((t, [, d]) => t + d, 0);
const pickScope = (id: string) => async (view: FakeElement) => fire(byTestId(view, "hospital-scope")!, "onChange", { value: id });
// One second with no user action and no render asked for: erasing the message must not wait for one.
const idle = async () => {
  await act(async () => new Promise((r) => setTimeout(r, 1000)));
};
// The test's own record of a request is not the page's: drop it before searching the heap.
const forgetRequests = async () => {
  sent = [];
  vi.mocked(fetch).mockClear();
};
// Class S (T3 fix r8): one day's overview, with the server's own sample charge or without one (the page
// then makes it from as_of), and the sample the page shows for it.
type Day = { as_of: string; sample_hl7?: string; demo?: boolean };
const day = (asOf: string, own: boolean) => ({
  ...live,
  as_of: asOf,
  sample_hl7: own ? edit(sampleMessages(undefined, asOf)[0].hl7, "MSH", (f) => void (f[9] = `HIS-${asOf}`)) : undefined,
});
const sampleOf = (o: Day, id: string) => sampleMessages(o.sample_hl7, o.as_of).find((m) => m.id === id)!.hl7;
const pickNow = (view: FakeElement, id: string) => reactProps(byTestId(view, "hl7-sample")!).onChange({ target: { value: id }, preventDefault() {} });
// The new overview is in the query cache but not on screen: the cache tells React a macrotask later, so
// `then` runs in the same task and the editor is checked before any render of the new overview.
const beforeRender = (next: Reply, then: (view: FakeElement) => void, shown: string) => async (view: FakeElement, qc: QueryClient) => {
  queues.overview = [next];
  await act(async () => {
    await qc.refetchQueries({ queryKey: ["hospital", "overview"] });
    then(view);
    for (let i = 0; i < 1000 && editor(view) !== shown; i++) await Promise.resolve();
    expect(editor(view), "the editor before the new overview renders").toBe(shown);
  });
  await settle();
};
type Refresh = { finding: string; how: string; before: Day; after: Day; reply?: Reply; switch?: true; ids: string[] };
const D11 = "2026-12-11";
const D12 = "2026-12-12";
const BLOCKS_S = "BLOCKS TieOutPanel.tsx:91";
const refreshes: Refresh[] = [
  { finding: BLOCKS_S, how: "Dec 11 → Dec 12 without sample_hl7", before: day(D11, false), after: day(D12, false), ids: ["charge", "credit", "void"] },
  { finding: BLOCKS_S, how: "Dec 11 → Dec 12 with sample_hl7", before: day(D11, true), after: day(D12, true), ids: ["charge", "credit", "void"] },
  { finding: BLOCKS_S, how: "sample_hl7 appears on Dec 12", before: day(D11, false), after: day(D12, true), ids: ["charge"] },
  { finding: BLOCKS_S, how: "sample_hl7 goes on Dec 12", before: day(D11, true), after: day(D12, false), ids: ["charge"] },
  {
    finding: BLOCKS_S,
    how: "a switch to seeded figures on Dec 12",
    before: day(D11, false),
    after: { ...day(D12, false), demo: true, pharmacy: { ...overview.pharmacy, real_stock: false } } as Day,
    switch: true,
    ids: ["charge"],
  },
  { finding: BLOCKS_S, how: "a switch to the demo book", before: day(D11, false), after: overview, reply: 404, switch: true, ids: ["charge"] },
  { finding: "must pass", how: "the same day again", before: day(D11, false), after: day(D11, false), ids: ["charge"] },
  { finding: "must pass", how: "the same day again with sample_hl7", before: day(D11, true), after: day(D11, true), ids: ["charge"] },
];
// Every way a refusal can meet a newer overview: the editor shows the chosen sample as loaded now, and the next
// send sends it. A switch of source remounts the editor on the first sample.
const staleSample = (e: Refresh, id: string, status: 403 | 401): Row[] => {
  const shown = sampleOf(e.after, id);
  const edited = withPatient(sampleOf(e.before, id));
  const label = e.after.demo ? DEMO : LIVE;
  const refresh = e.reply ?? ok(e.after);
  const start: Step = { overview: ok(e.before), expect: { label: LIVE, figures: true } };
  const sentOnce: Expect = { label: LIVE, figures: true, requests: { "his-ingest": 1 } };
  // An answer to a send made before a switch belongs to a view that is gone: no refusal card, no reset.
  const refused = (sentBefore: boolean): Expect => ({
    label,
    figures: true,
    ...(e.switch && sentBefore ? { absent: [REFUSED] } : { present: [REFUSED] }),
    check: ({ view }) => expect(editor(view)).toBe(shown),
  });
  const waiting = later();
  const oneTask = later();
  const forms: Array<[string, Reply, Step[], boolean]> = [
    ["a refresh, an edit and a send", status, [{ ...start, act: pickSample(id) }, { overview: refresh, act: sendEdited(edited), expect: refused(false) }], true],
    ["an edit, a refresh and a send", status, [{ ...start, act: inOrder(pickSample(id), typeIn(edited)) }, { overview: refresh, act: confirmPost, expect: refused(false) }], true],
    ["a send and a refresh while it waits", waiting.reply, [{ ...start, act: inOrder(pickSample(id), sendEdited(edited)), expect: sentOnce }, { overview: refresh, act: waiting.release(status), expect: refused(true) }], false],
    [
      "a send, then a refresh and the answer in one task before a render",
      oneTask.reply,
      [{ ...start, act: inOrder(pickSample(id), sendEdited(edited)), expect: sentOnce }, { act: beforeRender(refresh, () => oneTask.resolve(status), shown), expect: refused(true) }],
      false,
    ],
    ["a refresh, the sample picked, an edit and a send", status, [start, { overview: refresh, act: inOrder(pickSample(id), sendEdited(withPatient(shown))), expect: refused(false) }], true],
    [
      "a refresh with the sample picked before it renders, an edit and a send",
      status,
      [start, { act: beforeRender(refresh, (view) => pickNow(view, id), shown), expect: { label, figures: true } }, { act: sendEdited(withPatient(shown)), expect: refused(false) }],
      true,
    ],
  ];
  return forms
    .filter(([, , , sendsAfter]) => !sendsAfter || e.reply === undefined) // the demo book answers in the page, never refuses
    .map(([how, first, steps]): Row => ({
      finding: e.finding,
      name: `a ${status} after ${how} (${e.how}, ${id}) shows the ${id} sample as loaded now and resends it`,
      replies: { "his-ingest": [first, ok(posted)] },
      steps:
        e.reply === undefined
          ? [...steps, { act: confirmPost, expect: { label, figures: true, requests: { "his-ingest": 2 }, check: () => expect(wire()[1]).toBe(asEntered(shown)) } }]
          : steps,
    }));
};

type Expect = {
  label: string | null; // badge text, null when no badge
  figures: boolean; // pharmacy stock table on screen
  error?: boolean; // the refusal or load failure card
  stale?: boolean; // the "figures are from the earlier load" alert
  record?: boolean; // an open record view
  logItems?: number; // HL7 ingest log entries
  present?: string[];
  absent?: string[];
  requests?: Record<string, number>; // cumulative requests per path
  check?: (ctx: { qc: QueryClient; view: FakeElement }) => void;
};
type Step = { overview?: Reply; remount?: boolean; act?: (view: FakeElement, qc: QueryClient) => Promise<void>; expect: Expect };
type Row = { finding: string; name: string; replies?: Record<string, Reply[]>; steps: Step[] };

const advice = "ระบบขัดข้อง";
const rows: Row[] = [
  // Class A: figures outlive a refusal.
  {
    finding: "BLOCKS index.tsx:58",
    name: "200 → 403 → 502 never brings the refused figures back",
    steps: [
      { overview: ok(live), expect: { label: LIVE, figures: true } },
      { overview: 403, expect: { label: null, figures: false, error: true, present: ["ขอสิทธิ์"] } },
      { overview: 502, expect: { label: null, figures: false, error: true, absent: ["HTTP", "502"] } },
    ],
  },
  {
    finding: "BLOCKS index.tsx:58",
    name: "200 → 401 → 502 never brings the refused figures back",
    steps: [
      { overview: ok(live), expect: { label: LIVE, figures: true } },
      { overview: 401, expect: { label: null, figures: false, error: true } },
      { overview: 502, expect: { label: null, figures: false, error: true } },
    ],
  },
  {
    finding: "BLOCKS index.tsx:58",
    name: "200 → 403 → network error never brings the refused figures back",
    steps: [
      { overview: ok(live), expect: { label: LIVE, figures: true } },
      { overview: 403, expect: { label: null, figures: false, error: true } },
      { overview: "network", expect: { label: null, figures: false, error: true } },
    ],
  },
  {
    finding: "must pass",
    name: "200 → 502 keeps the earlier figures under the stale alert",
    steps: [
      { overview: ok(live), expect: { label: LIVE, figures: true } },
      { overview: 502, expect: { label: LIVE, figures: true, stale: true, absent: ["HTTP"] } },
    ],
  },
  {
    finding: "must pass",
    name: "200 → 403 → 200 shows the figures again once the server allows them",
    steps: [
      { overview: ok(live), expect: { label: LIVE, figures: true } },
      { overview: 403, expect: { label: null, figures: false, error: true } },
      { overview: ok(live), expect: { label: LIVE, figures: true, error: false, stale: false } },
    ],
  },
  // Class B: state from an earlier source survives a switch.
  {
    finding: "BLOCKS PharmacyBiomedPanel.tsx:81",
    name: "demo → live with a sample asset record open drops the record and its book value",
    steps: [
      { overview: 404, expect: { label: DEMO, figures: true, present: ["BME-"] } },
      { act: openFirstRow("cmms-assets"), expect: { label: DEMO, figures: true, record: true, present: ["มูลค่าตามบัญชี"] } },
      { overview: ok(live), expect: { label: LIVE, figures: true, record: false, absent: ["BME-", "มูลค่าตามบัญชี"] } },
    ],
  },
  {
    finding: "BLOCKS PharmacyBiomedPanel.tsx:81",
    name: "demo → live after a demo ingest drops the demo ingest log",
    steps: [
      { overview: 404, act: confirmPost, expect: { label: DEMO, figures: true, logItems: 1, requests: { "his-ingest": 0 } } },
      { overview: ok(live), expect: { label: LIVE, figures: true, logItems: 0 } },
    ],
  },
  {
    finding: "BLOCKS PharmacyBiomedPanel.tsx:81",
    name: "seeded (demo=true) → real with a stock record open drops the seeded record",
    steps: [
      { overview: ok(seeded), act: openFirstRow("pharmacy-stock"), expect: { label: DEMO, figures: true, record: true } },
      { overview: ok(live), expect: { label: LIVE, figures: true, record: false } },
    ],
  },
  // Class C: one label claims one provenance for sections from different sources.
  {
    finding: "BLOCKS index.tsx:204",
    name: "demo=true with pharmacy stock from PostgreSQL labels the stock as real and the rest as demo",
    steps: [
      {
        overview: ok(seededWithRealStock),
        expect: {
          label: MIXED,
          figures: true,
          present: ["ยกเว้นคลังยาซึ่งมาจากสต็อกจริงขององค์กร", "สต็อกยาจากคลังสินค้าจริงขององค์กร"],
          absent: ["ตัวเลขทั้งหมดเป็นข้อมูลตัวอย่าง"],
        },
      },
    ],
  },
  {
    finding: "BLOCKS index.tsx:73,225",
    name: "demo=true from a server that does not mark stock says the stock may be real, never that every figure is sample",
    steps: [
      {
        overview: ok(unmarked),
        expect: {
          label: QUALIFIED,
          figures: true,
          present: ["ยกเว้นคลังยาซึ่งอาจมาจากสต็อกจริงขององค์กร", "สต็อกยาอาจมาจากคลังสินค้าจริงขององค์กร"],
          absent: [ALL_SAMPLE],
        },
      },
      { overview: ok(seeded), expect: { label: DEMO, figures: true, present: [ALL_SAMPLE], absent: ["อาจมาจาก"] } },
      { overview: ok(seededWithRealStock), expect: { label: MIXED, figures: true, absent: [ALL_SAMPLE, "อาจมาจาก"] } },
    ],
  },
  {
    finding: "must pass",
    name: "demo=true with seeded stock keeps the all-sample notice",
    steps: [
      { overview: ok(seeded), expect: { label: DEMO, figures: true, present: ["ตัวเลขทั้งหมดเป็นข้อมูลตัวอย่าง"], absent: ["ยกเว้นคลังยาซึ่ง", "สต็อกยาจากคลังสินค้าจริง"] } },
    ],
  },
  // Class H: the browser rewrites the HL7 it sends. Commander r4: the wire carries exactly what was entered.
  {
    finding: "BLOCKS hospitalApi.ts:398",
    name: "a refused save sends the entered message byte for byte, patient fields included",
    replies: { "his-ingest": [403] },
    steps: [
      {
        overview: ok(live),
        act: sendEdited(withPatient(sample)),
        expect: { label: LIVE, figures: true, requests: { "his-ingest": 1 }, present: [REFUSED], absent: ["HTTP", "403"], check: () => expect(wire()).toEqual([asEntered(withPatient(sample))]) },
      },
    ],
  },
  {
    finding: "BLOCKS hospitalApi.ts:398",
    name: "the reviewer's CD credit (FT1-11 U+001C then a final pipe) goes out unchanged, so the server refuses it instead of posting a void",
    replies: { "his-ingest": [400] },
    steps: [
      {
        overview: ok(live),
        act: sendEdited(creditFS),
        expect: { label: LIVE, figures: true, requests: { "his-ingest": 1 }, present: ["ระบบไม่รับรายการนี้"], check: () => expect(wire()).toEqual([asEntered(creditFS)]) },
      },
    ],
  },
  {
    finding: "BLOCKS hospitalApi.ts:398",
    name: "a resend of the CD credit after the server rejects it sends the same bytes again",
    replies: { "his-ingest": [400] },
    steps: [
      { overview: ok(live), act: sendEdited(creditFS), expect: { label: LIVE, figures: true, requests: { "his-ingest": 1 } } },
      { act: confirmReplay, expect: { label: LIVE, figures: true, requests: { "his-ingest": 2 }, check: () => expect(wire()).toEqual([asEntered(creditFS), asEntered(creditFS)]) } },
    ],
  },
  ((): Row => {
    // One ledger answers both posts, as the server does; it holds the charge, so the credit must fit what
    // each payer has left (his_bridge.go:508).
    const server = holdingCharge();
    const start = structuredClone(server.ledger);
    let first: SimLedger | null = null;
    const statuses = (view: FakeElement) => all(byTestId(view, "hl7-log"), "LI").map((li) => li.getAttribute("data-status"));
    return {
      finding: "FOLLOW-UP hospital-transitions.test.tsx:438,499",
      name: "a resend after a success sends the same bytes, the ledger answers duplicate_ignored and its balances move by one credit only",
      replies: { "his-ingest": [server] },
      steps: [
        {
          overview: ok(live),
          act: sendEdited(creditAmount),
          expect: {
            label: LIVE,
            figures: true,
            logItems: 1,
            requests: { "his-ingest": 1 },
            check: () => {
              expect(server.answers).toEqual([["posted", -1_250_000]]);
              // One credit: AR self-pay 2,500 and AR insurer 10,000 baht less, the entry balanced, HIS 12,500 less.
              const credit = moved(start, server.ledger);
              expect(total(credit, "gl|", "|113001")).toBe(-250_000);
              expect(total(credit, "gl|", "|113002")).toBe(-1_000_000);
              expect(total(credit, "gl|")).toBe(0);
              expect(total(credit, "his|")).toBe(-1_250_000);
              first = structuredClone(server.ledger);
            },
          },
        },
        {
          act: confirmReplay,
          expect: {
            label: LIVE,
            figures: true,
            logItems: 2,
            requests: { "his-ingest": 2 },
            present: ["ข้อความซ้ำ ไม่ลงบัญชี"],
            check: ({ view }) => {
              expect(wire()).toEqual([asEntered(creditAmount), asEntered(creditAmount)]);
              expect(server.answers).toEqual([["posted", -1_250_000], ["duplicate_ignored", 0]]);
              expect(statuses(view).sort()).toEqual(["duplicate_ignored", "posted"]);
              // No second debit or credit: the replay moves no GL account and no HIS total.
              expect(moved(first!, server.ledger)).toEqual({});
            },
          },
        },
      ],
    };
  })(),
  {
    finding: "FOLLOW-UP hospital-transitions.test.tsx:415",
    name: "a credit larger than the self-pay left is refused by the server and the page says so in Thai",
    replies: { "his-ingest": [holdingCharge()] },
    steps: [{ overview: ok(live), act: sendEdited(creditOverSelfPay), expect: { label: LIVE, figures: true, logItems: 0, requests: { "his-ingest": 1 }, present: ["ระบบไม่รับรายการนี้"] } }],
  },
  // Class R2: the raw message outlives its editor in mutation state while a send waits for the network.
  ...([
    ["another business view replaces the editor", { act: pickScope("new_hospital") }],
    ["the long-stay view replaces the editor", { act: pickScope("longstay") }],
    ["the page is opened again", { remount: true }],
  ] as const).map(
    ([how, gone]): Row => ({
      finding: "BLOCKS index.tsx:335",
      name: `a send paused offline keeps no copy of the message once ${how}, and sends nothing on reconnect`,
      replies: { "his-ingest": [ok(posted)] },
      steps: [
        { overview: ok(live), act: inOrder(network(false), sendEdited(withPatient(sample))), expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 } } },
        { ...gone, expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 }, check: nothingHeld } },
        { act: network(true), expect: { label: LIVE, figures: true, logItems: 0, requests: { "his-ingest": 0 }, check: nothingHeld } },
      ],
    }),
  ),
  ((): Row => {
    const load = later();
    return {
      finding: "BLOCKS index.tsx:335",
      name: "a send paused offline keeps no copy of the message once a source switch replaces the editor, and sends nothing on reconnect",
      replies: { "his-ingest": [ok(posted)] },
      steps: [
        { overview: ok(live), expect: { label: LIVE, figures: true } },
        { overview: load.reply, act: inOrder(network(false), sendEdited(withPatient(sample))), expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 } } },
        { act: load.release(404), expect: { label: DEMO, figures: true, requests: { "his-ingest": 0 }, check: nothingHeld } },
        { act: network(true), expect: { label: DEMO, figures: true, logItems: 0, requests: { "his-ingest": 0 }, check: nothingHeld } },
      ],
    };
  })(),
  {
    finding: "BLOCKS index.tsx:335",
    name: "a send paused offline keeps the message only in the editor, and the editor's message goes out on reconnect",
    replies: { "his-ingest": [ok(posted)] },
    steps: [
      { overview: ok(live), act: inOrder(network(false), sendEdited(withPatient(sample))), expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 }, check: ({ qc }) => expect(held(qc)).not.toContain("LEAK") } },
      { act: network(true), expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 1 }, check: ({ qc }) => (expect(wire()).toEqual([asEntered(withPatient(sample))]), expect(held(qc)).not.toContain("LEAK")) } },
    ],
  },
  {
    finding: "BLOCKS index.tsx:335",
    name: "a send paused offline whose draft is typed over sends nothing on reconnect, and the new draft goes out only when sent",
    replies: { "his-ingest": [ok(posted)] },
    steps: [
      { overview: ok(live), act: inOrder(network(false), sendEdited(withPatient(sample)), typeIn(typed)), expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 }, check: nothingHeld } },
      { act: network(true), expect: { label: LIVE, figures: true, logItems: 0, requests: { "his-ingest": 0 }, check: nothingHeld } },
      { act: confirmPost, expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 1 }, check: () => expect(wire()).toEqual([asEntered(typed)]) } },
    ],
  },
  // Class R3: the message stays reachable through a closure's scope after its editor or its draft goes.
  ...([
    ["another business view replaces the editor and the first view comes back", { act: inOrder(pickScope("new_hospital"), pickScope("group")) }],
    ["the long-stay view replaces the editor and the first view comes back", { act: inOrder(pickScope("longstay"), pickScope("group")) }],
    ["the page is opened again", { remount: true }],
  ] as const).map(([how, gone]): Row => {
    const patient = hiddenPatient();
    return {
      finding: "BLOCKS TieOutPanel.tsx:52,76",
      name: `a send paused offline leaves the patient id nowhere in the heap once ${how}`,
      replies: { "his-ingest": [ok(posted)] },
      steps: [
        { overview: ok(live), act: inOrder(network(false), patient.type, confirmPost), expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 }, check: patient.kept } },
        { ...gone, expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 }, check: patient.gone } },
        { act: network(true), expect: { label: LIVE, figures: true, logItems: 0, requests: { "his-ingest": 0 }, check: patient.gone } },
      ],
    };
  }),
  ((): Row => {
    const load = later();
    const patient = hiddenPatient();
    return {
      finding: "BLOCKS TieOutPanel.tsx:52,76",
      name: "a send paused offline leaves the patient id nowhere in the heap once a source switch replaces the editor",
      replies: { "his-ingest": [ok(posted)] },
      steps: [
        { overview: ok(live), expect: { label: LIVE, figures: true } },
        { overview: load.reply, act: inOrder(network(false), patient.type, confirmPost), expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 }, check: patient.kept } },
        { act: load.release(404), expect: { label: DEMO, figures: true, requests: { "his-ingest": 0 }, check: patient.gone } },
        { act: network(true), expect: { label: DEMO, figures: true, logItems: 0, requests: { "his-ingest": 0 }, check: patient.gone } },
      ],
    };
  })(),
  // Class R4: erasing the message waits for a render that may never come. Every form that replaces or drops the
  // draft, in every context it happens in, then one idle second with no user action, a forced GC and a heap search.
  ...((): Row[] => {
    type Act = (view: FakeElement) => Promise<void>;
    type Patient = ReturnType<typeof hiddenPatient>;
    type Context = { name: string; start: (p: Patient) => Act; replies: Reply[]; sends: number; reconnect?: boolean };
    type Form = { pending?: Reply; act?: Act; remount?: boolean; replies?: Reply[]; label?: string; shows?: string; check?: Expect["check"] };
    const typedOnly: Context = { name: "a typed message", start: (p) => p.type, replies: [], sends: 0 };
    const paused: Context = { name: "a send paused offline", start: (p) => inOrder(network(false), p.type, confirmPost), replies: [ok(posted)], sends: 0, reconnect: true };
    const postedSend: Context = { name: "a posted message", start: (p) => inOrder(p.type, confirmPost), replies: [ok(posted)], sends: 1 };
    const sendBlocked: Expect["check"] = ({ view }) => expect(byTestId(view, "hl7-send")!.hasAttribute("disabled"), "Send with an empty draft").toBe(true);
    const forms: Array<[string, Context[], () => Form]> = [
      ["the draft is typed over", [typedOnly, paused, postedSend], () => ({ act: typeIn(typed), shows: typed })],
      ["the draft is emptied", [typedOnly, paused, postedSend], () => ({ act: typeIn(""), shows: "", check: sendBlocked })],
      ["another sample is picked", [typedOnly, paused, postedSend], () => ({ act: pickSample("credit"), shows: credit })],
      ["the same sample is picked again", [typedOnly, paused, postedSend], () => ({ act: pickSample("charge"), shows: sample })],
      ["another business view replaces the editor", [typedOnly, paused, postedSend], () => ({ act: pickScope("new_hospital") })],
      ["the long-stay view replaces the editor", [typedOnly, paused, postedSend], () => ({ act: pickScope("longstay") })],
      ["the page is opened again", [typedOnly, paused, postedSend], () => ({ remount: true, shows: sample })],
      ["a source switch replaces the editor", [typedOnly, paused, postedSend], () => {
        const load = later();
        return { pending: load.reply, act: load.release(404), label: DEMO, shows: sample };
      }],
      ...([403, 401] as const).flatMap((status): Array<[string, Context[], () => Form]> => [
        [`a ${status} answers the send`, [typedOnly], () => ({ act: confirmPost, replies: [status], shows: sample })],
        [`a ${status} answers a resend`, [postedSend], () => ({ act: confirmReplay, replies: [status], shows: sample })],
      ]),
    ];
    return forms.flatMap(([how, contexts, make]) =>
      contexts.map((ctx): Row => {
        const patient = hiddenPatient();
        const form = make();
        const label = form.label ?? LIVE;
        return {
          finding: "BLOCKS TieOutPanel.tsx:61,246",
          name: `${ctx.name} leaves the patient id nowhere in the heap one idle second after ${how}`,
          replies: { "his-ingest": [...ctx.replies, ...(form.replies ?? [])] },
          steps: [
            { overview: ok(live), expect: { label: LIVE, figures: true } },
            { overview: form.pending, act: ctx.start(patient), expect: { label: LIVE, figures: true, requests: { "his-ingest": ctx.sends }, check: patient.kept } },
            {
              remount: form.remount,
              act: inOrder(form.act ?? (async () => undefined), forgetRequests, idle),
              expect: {
                label,
                figures: true,
                requests: { "his-ingest": 0 },
                check: (c) => {
                  form.check?.(c);
                  if (form.shows !== undefined) expect(editor(c.view), "the editor shows").toBe(form.shows);
                  patient.gone(c);
                },
              },
            },
            ...(ctx.reconnect ? [{ act: network(true), expect: { label, figures: true, requests: { "his-ingest": 0 }, check: patient.gone } }] : []),
          ],
        };
      }),
    );
  })(),
  ((): Row => {
    const patient = hiddenPatient();
    return {
      finding: "must pass",
      name: "a typed message stays in an editor that stays through an idle second, and goes out byte for byte",
      replies: { "his-ingest": [ok(posted)] },
      steps: [
        { overview: ok(live), act: inOrder(patient.type, idle), expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 }, check: ({ view }) => (patient.shown(view), patient.kept()) } },
        { act: confirmPost, expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 1 }, check: patient.sent } },
      ],
    };
  })(),
  ((): Row => {
    const patient = hiddenPatient();
    return {
      finding: "must pass",
      name: "a send paused offline keeps the patient id while its editor stays through an idle second, and the editor's bytes go out on reconnect",
      replies: { "his-ingest": [ok(posted)] },
      steps: [
        { overview: ok(live), act: inOrder(network(false), patient.type, confirmPost, idle), expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 }, check: patient.kept } },
        { act: network(true), expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 1 }, check: patient.sent } },
      ],
    };
  })(),
  // Class L: a late answer is applied to a draft other than the one it answers.
  ...([403, 401] as const).flatMap((status) =>
    ([
      ["the message is edited", sendEdited(withPatient(sample)), typeIn(typed), typed],
      ["another sample is picked", sendEdited(withPatient(sample)), pickSample("credit"), credit],
      ["another sample is picked and edited", sendEdited(withPatient(sample)), inOrder(pickSample("credit"), typeIn(typedCredit)), typedCredit],
      ["the credit sample is sent and the void picked", inOrder(pickSample("credit"), confirmPost), pickSample("void"), messages.find((m) => m.id === "void")!.hl7],
    ] as const).map(([how, send, change, shown]): Row => {
      const ingest = later();
      return {
        finding: "BLOCKS TieOutPanel.tsx:66",
        name: `a ${status} that answers after ${how} leaves the newer draft in the editor`,
        replies: { "his-ingest": [ingest.reply] },
        steps: [
          { overview: ok(live), act: inOrder(send, change), expect: { label: LIVE, figures: true, requests: { "his-ingest": 1 } } },
          { act: ingest.release(status), expect: { label: LIVE, figures: true, present: [REFUSED], check: (ctx) => (nothingHeld(ctx), expect(editor(ctx.view)).toBe(shown)) } },
        ],
      };
    }),
  ),
  ...([
    ["with nothing changed", async () => undefined],
    ["after another sample is picked and the first picked back", inOrder(pickSample("credit"), pickSample("charge"))],
  ] as const).map(([how, change]): Row => {
    const ingest = later();
    return {
      finding: "must pass",
      name: `a 403 that answers late ${how} puts the sample back in place of the sent message`,
      replies: { "his-ingest": [ingest.reply] },
      steps: [
        { overview: ok(live), act: inOrder(sendEdited(withPatient(sample)), change), expect: { label: LIVE, figures: true, requests: { "his-ingest": 1 } } },
        { act: ingest.release(403), expect: { label: LIVE, figures: true, present: [REFUSED], check: (ctx) => (nothingHeld(ctx), expect(editor(ctx.view)).toBe(sample)) } },
      ],
    };
  }),
  // Class R: the raw message outlives a refusal or a replaced editor in page memory.
  ...([403, 401] as const).map(
    (status): Row => ({
      finding: "BLOCKS TieOutPanel.tsx:59",
      name: `a ${status} on an edited message leaves no copy of it in the page and puts the chosen sample back`,
      replies: { "his-ingest": [status] },
      steps: [
        {
          overview: ok(live),
          act: sendEdited(withPatient(sample)),
          expect: { label: LIVE, figures: true, requests: { "his-ingest": 1 }, present: [REFUSED], check: (ctx) => (nothingHeld(ctx), expect(editor(ctx.view)).toBe(sample)) },
        },
      ],
    }),
  ),
  {
    finding: "BLOCKS TieOutPanel.tsx:59",
    name: "a refused resend of a posted message leaves no copy of it in the page",
    replies: { "his-ingest": [ok(posted), 403] },
    steps: [
      { overview: ok(live), act: sendEdited(withPatient(sample)), expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 1 } } },
      { act: confirmReplay, expect: { label: LIVE, figures: true, requests: { "his-ingest": 2 }, present: [REFUSED], check: nothingHeld } },
    ],
  },
  {
    finding: "BLOCKS TieOutPanel.tsx:59",
    name: "picking another sample after a send leaves no copy of the sent message, and resend has nothing to send",
    replies: { "his-ingest": [ok(posted)] },
    steps: [
      { overview: ok(live), act: sendEdited(withPatient(sample)), expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 1 } } },
      { act: pickSample("credit"), expect: { label: LIVE, figures: true, check: (ctx) => (nothingHeld(ctx), expect(editor(ctx.view)).toBe(credit)) } },
      { act: click("hl7-replay"), expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 1 } } },
    ],
  },
  {
    finding: "BLOCKS TieOutPanel.tsx:59",
    name: "typing over a sent message leaves no copy of it, and resend has nothing to send",
    replies: { "his-ingest": [ok(posted)] },
    steps: [
      { overview: ok(live), act: sendEdited(withPatient(sample)), expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 1 } } },
      { act: typeIn(sample), expect: { label: LIVE, figures: true, check: nothingHeld } },
      { act: click("hl7-replay"), expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 1 } } },
    ],
  },
  {
    finding: "must pass",
    name: "opening the page again after a send leaves no copy of the message",
    replies: { "his-ingest": [ok(posted)] },
    steps: [
      { overview: ok(live), act: sendEdited(withPatient(sample)), expect: { label: LIVE, figures: true, logItems: 1 } },
      { remount: true, expect: { label: LIVE, figures: true, logItems: 0, check: nothingHeld } },
    ],
  },
  {
    finding: "must pass",
    name: "after a server failure the entered message stays in the editor and a resend sends it unchanged",
    replies: { "his-ingest": [502, ok(posted)] },
    steps: [
      // The editor still holding LEAK here is also what shows the memory scan can see the editor.
      { overview: ok(live), act: sendEdited(withPatient(sample)), expect: { label: LIVE, figures: true, present: [advice], check: ({ view }) => expect(pageMemory(view)).toContain("LEAK") } },
      { act: confirmPost, expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 2 }, check: () => expect(wire()).toEqual([asEntered(withPatient(sample)), asEntered(withPatient(sample))]) } },
    ],
  },
  {
    finding: "must pass",
    name: "a refusal of the unedited sample keeps that sample in the editor",
    replies: { "his-ingest": [403] },
    steps: [{ overview: ok(live), act: confirmPost, expect: { label: LIVE, figures: true, present: [REFUSED], check: ({ view }) => expect(editor(view)).toBe(sample) } }],
  },
  // Class F2: a request runs or lands under a source or page other than the one it was made under.
  ((): Row => {
    const load = later();
    return {
      finding: "BLOCKS index.tsx:90",
      name: "a demo submission paused offline is not sent to live HIS when a pending overview turns live first",
      steps: [
        { overview: 404, expect: { label: DEMO, figures: true } },
        { overview: load.reply, act: inOrder(network(false), confirmPost), expect: { label: DEMO, figures: true, logItems: 0, requests: { "his-ingest": 0 } } },
        { act: inOrder(load.release(ok(live)), network(true)), expect: { label: LIVE, figures: true, logItems: 0, requests: { "his-ingest": 0 } } },
      ],
    };
  })(),
  ((): Row => {
    const load = later();
    return {
      finding: "BLOCKS index.tsx:90",
      name: "a live submission paused offline is not posted into the demo ledger when the overview turns 404 first",
      steps: [
        { overview: ok(live), expect: { label: LIVE, figures: true } },
        { overview: load.reply, act: inOrder(network(false), confirmPost), expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 } } },
        { act: inOrder(load.release(404), network(true)), expect: { label: DEMO, figures: true, logItems: 0, requests: { "his-ingest": 0 } } },
      ],
    };
  })(),
  {
    finding: "BLOCKS index.tsx:90",
    name: "a submission paused offline is not sent after the page is opened again",
    replies: { "his-ingest": [ok(posted)] },
    steps: [
      { overview: ok(live), act: inOrder(network(false), confirmPost), expect: { label: LIVE, figures: true, requests: { "his-ingest": 0 } } },
      { remount: true, act: network(true), expect: { label: LIVE, figures: true, logItems: 0, requests: { "his-ingest": 0 } } },
    ],
  },
  {
    finding: "must pass",
    name: "a demo submission paused offline posts once the network returns with no switch",
    steps: [
      { overview: 404, act: inOrder(network(false), confirmPost), expect: { label: DEMO, figures: true, logItems: 0 } },
      { act: network(true), expect: { label: DEMO, figures: true, logItems: 1, requests: { "his-ingest": 0 } } },
    ],
  },
  {
    finding: "must pass",
    name: "a live submission paused offline posts once the network returns with no switch",
    replies: { "his-ingest": [ok(posted)] },
    steps: [
      { overview: ok(live), act: inOrder(network(false), confirmPost), expect: { label: LIVE, figures: true, logItems: 0, requests: { "his-ingest": 0 } } },
      { act: network(true), expect: { label: LIVE, figures: true, logItems: 1, requests: { "his-ingest": 1 }, check: () => expect(wire()).toEqual([asEntered(sample)]) } },
    ],
  },
  ((): Row => {
    const ingest = later();
    return {
      finding: "BLOCKS source.ts:104",
      name: "a first-live HL7 success that answers after live → demo → live adds nothing and refreshes nothing",
      replies: { "his-ingest": [ingest.reply] },
      steps: [
        { overview: ok(live), act: confirmPost, expect: { label: LIVE, figures: true, requests: { "his-ingest": 1, overview: 1 } } },
        { overview: 404, expect: { label: DEMO, figures: true } },
        { overview: ok(live), act: ingest.release(ok(posted)), expect: { label: LIVE, figures: true, logItems: 0, requests: { overview: 3 } } },
      ],
    };
  })(),
  ((): Row => {
    const ingest = later();
    return {
      finding: "BLOCKS source.ts:104",
      name: "a first-live HL7 refusal that answers after live → demo → live shows no advice",
      replies: { "his-ingest": [ingest.reply] },
      steps: [
        { overview: ok(live), act: confirmPost, expect: { label: LIVE, figures: true, requests: { "his-ingest": 1 } } },
        { overview: 404, expect: { label: DEMO, figures: true } },
        { overview: ok(live), act: ingest.release(403), expect: { label: LIVE, figures: true, logItems: 0, absent: [REFUSED] } },
      ],
    };
  })(),
  ((): Row => {
    const refusal = later();
    return {
      finding: "must pass",
      name: "a first-live overview refusal that answers after live → demo → live keeps the live figures",
      steps: [
        { overview: ok(live), expect: { label: LIVE, figures: true } },
        { overview: refusal.reply, expect: { label: LIVE, figures: true } },
        { overview: 404, expect: { label: DEMO, figures: true } },
        { overview: ok(live), act: refusal.release(403), expect: { label: LIVE, figures: true, error: false } },
      ],
    };
  })(),
  ((): Row => {
    const first = later();
    return {
      finding: "BLOCKS source.ts:104",
      name: "DF: a first-live refusal that answers after live → demo → live shows no advice",
      replies: { "df/calculate": [first.reply, (body) => json(200, calculateDf(body))] },
      steps: [
        { overview: ok(live), act: compareFees, expect: { label: LIVE, figures: true, requests: { "df/calculate": 1 } } },
        { overview: 404, expect: { label: DEMO, figures: true } },
        { overview: ok(live), act: async view => { await compareFees(view); await first.release(403)(); }, expect: { label: LIVE, figures: true, requests: { "df/calculate": 2 }, absent: [REFUSED] } },
      ],
    };
  })(),
  ((): Row => {
    const first = later();
    return {
      finding: "BLOCKS source.ts:104",
      name: "VAT: a first-live refusal that answers after live → demo → live shows no advice",
      replies: { "vat/apportion": [first.reply, (body) => json(200, apportionVat(body))] },
      steps: [
        { overview: ok(live), act: enterBelowThreshold, expect: { label: LIVE, figures: true, requests: { "vat/apportion": 1 } } },
        { overview: 404, expect: { label: DEMO, figures: true } },
        { overview: ok(live), act: inOrder(enterBelowThreshold, first.release(403)), expect: { label: LIVE, figures: true, requests: { "vat/apportion": 2 }, absent: [REFUSED] } },
      ],
    };
  })(),
  // Class F: an answer applies after the source or the page it was asked under has changed.
  ((): Row => {
    const ingest = later();
    return {
      finding: "BLOCKS index.tsx:91",
      name: "a live HL7 success that answers after the overview turns 404 adds nothing to the demo log",
      replies: { "his-ingest": [ingest.reply] },
      steps: [
        { overview: ok(live), act: confirmPost, expect: { label: LIVE, figures: true, logItems: 0, requests: { "his-ingest": 1 } } },
        { overview: 404, act: ingest.release(ok(posted)), expect: { label: DEMO, figures: true, logItems: 0 } },
      ],
    };
  })(),
  ((): Row => {
    const ingest = later();
    return {
      finding: "BLOCKS index.tsx:91",
      name: "a live HL7 refusal that answers after the overview turns 404 shows no advice in the demo view",
      replies: { "his-ingest": [ingest.reply] },
      steps: [
        { overview: ok(live), act: confirmPost, expect: { label: LIVE, figures: true, requests: { "his-ingest": 1 } } },
        { overview: 404, act: ingest.release(403), expect: { label: DEMO, figures: true, logItems: 0, absent: [REFUSED] } },
      ],
    };
  })(),
  ((): Row => {
    const ingest = later();
    return {
      finding: "must pass",
      name: "a live HL7 success that answers after the page was opened again adds nothing to the new log",
      replies: { "his-ingest": [ingest.reply] },
      steps: [
        { overview: ok(live), act: confirmPost, expect: { label: LIVE, figures: true, requests: { "his-ingest": 1 } } },
        { remount: true, act: ingest.release(ok(posted)), expect: { label: LIVE, figures: true, logItems: 0 } },
      ],
    };
  })(),
  ((): Row => {
    const refusal = later();
    return {
      finding: "BLOCKS index.tsx:91",
      name: "a refusal that answers after a newer 404 does not wipe the demo figures",
      steps: [
        { overview: ok(live), expect: { label: LIVE, figures: true } },
        { overview: refusal.reply, expect: { label: LIVE, figures: true } },
        { overview: 404, act: refusal.release(403), expect: { label: DEMO, figures: true, error: false } },
      ],
    };
  })(),
  ((): Row => {
    const refusal = later();
    return {
      finding: "BLOCKS index.tsx:91",
      name: "a refusal that answers after a newer success does not wipe the newer figures",
      steps: [
        { overview: ok(live), expect: { label: LIVE, figures: true } },
        { overview: refusal.reply, expect: { label: LIVE, figures: true } },
        { overview: ok(live), act: refusal.release(403), expect: { label: LIVE, figures: true, error: false } },
      ],
    };
  })(),
  // Class E: an unchanged retry of a failed what-if sends nothing.
  {
    finding: "FOLLOW-UP DoctorFeePanel.tsx:138",
    name: "DF: an unchanged submit after a 502 asks the server again",
    replies: { "df/calculate": [502, (body) => json(200, calculateDf(body))] },
    steps: [
      { overview: ok(live), act: compareFees, expect: { label: LIVE, figures: true, requests: { "df/calculate": 1 }, present: [advice] } },
      { act: panelForm("df"), expect: { label: LIVE, figures: true, requests: { "df/calculate": 2 }, absent: [advice] } },
    ],
  },
  {
    finding: "FOLLOW-UP MixedVatPanel.tsx:133",
    name: "VAT: the same boundary twice after a 502 asks the server again",
    replies: { "vat/apportion": [502, (body) => json(200, apportionVat(body))] },
    steps: [
      { overview: ok(live), act: enterBelowThreshold, expect: { label: LIVE, figures: true, requests: { "vat/apportion": 1 }, present: [advice] } },
      { act: enterBelowThreshold, expect: { label: LIVE, figures: true, requests: { "vat/apportion": 2 }, absent: [advice] } },
    ],
  },
  {
    finding: "FOLLOW-UP MixedVatPanel.tsx:133",
    name: "VAT: an unchanged form submit after a 502 asks the server again",
    replies: { "vat/apportion": [502, (body) => json(200, apportionVat(body))] },
    steps: [
      { overview: ok(live), act: panelForm("vat"), expect: { label: LIVE, figures: true, requests: { "vat/apportion": 1 }, present: [advice] } },
      { act: panelForm("vat"), expect: { label: LIVE, figures: true, requests: { "vat/apportion": 2 }, absent: [advice] } },
    ],
  },
  // Class E2: a what-if answer cached under one page or source replays under another.
  {
    finding: "BLOCKS DoctorFeePanel.tsx:135",
    name: "DF: after a switch, a retry of a refusal asks the server instead of replaying the earlier success",
    replies: { "df/calculate": [502, (body) => json(200, calculateDf(body)), 403] },
    steps: [
      { overview: ok(seeded), act: compareFees, expect: { label: DEMO, figures: true, requests: { "df/calculate": 1 }, present: [advice] } },
      { act: panelForm("df"), expect: { label: DEMO, figures: true, requests: { "df/calculate": 2 }, absent: [advice] } },
      { overview: ok(live), act: compareFees, expect: { label: LIVE, figures: true, requests: { "df/calculate": 3 }, present: [REFUSED] } },
      { act: panelForm("df"), expect: { label: LIVE, figures: true, requests: { "df/calculate": 4 }, present: [REFUSED] } },
    ],
  },
  {
    finding: "BLOCKS MixedVatPanel.tsx:121",
    name: "VAT: after a switch, a retry of a refusal asks the server instead of replaying the earlier success",
    replies: { "vat/apportion": [502, (body) => json(200, apportionVat(body)), 403] },
    steps: [
      { overview: ok(seeded), act: enterBelowThreshold, expect: { label: DEMO, figures: true, requests: { "vat/apportion": 1 }, present: [advice] } },
      { act: enterBelowThreshold, expect: { label: DEMO, figures: true, requests: { "vat/apportion": 2 }, absent: [advice] } },
      { overview: ok(live), act: enterBelowThreshold, expect: { label: LIVE, figures: true, requests: { "vat/apportion": 3 }, present: [REFUSED] } },
      { act: enterBelowThreshold, expect: { label: LIVE, figures: true, requests: { "vat/apportion": 4 }, present: [REFUSED] } },
    ],
  },
  {
    finding: "BLOCKS DoctorFeePanel.tsx:135",
    name: "DF: opening the page again asks the server instead of replaying a cached answer",
    replies: { "df/calculate": [(body) => json(200, calculateDf(body))] },
    steps: [
      { overview: ok(live), act: compareFees, expect: { label: LIVE, figures: true, requests: { "df/calculate": 1 } } },
      { remount: true, act: compareFees, expect: { label: LIVE, figures: true, requests: { "df/calculate": 2 } } },
    ],
  },
  {
    finding: "BLOCKS MixedVatPanel.tsx:121",
    name: "VAT: opening the page again asks the server instead of replaying a cached answer",
    replies: { "vat/apportion": [(body) => json(200, apportionVat(body))] },
    steps: [
      { overview: ok(live), act: enterBelowThreshold, expect: { label: LIVE, figures: true, requests: { "vat/apportion": 1 } } },
      { remount: true, act: enterBelowThreshold, expect: { label: LIVE, figures: true, requests: { "vat/apportion": 2 } } },
    ],
  },
  // Class S (T3 fix r8): the editor is filled from a copy of the sample older than the moment it is used.
  ...refreshes.flatMap((e) => e.ids.flatMap((id) => staleSample(e, id, 403))),
  ...staleSample(refreshes[0], "charge", 401),
  ...([403, 401] as const).map((status): Row => {
    const ingest = later();
    const after = day(D12, false);
    return {
      finding: BLOCKS_S,
      name: `a ${status} after a send, a refresh to Dec 12 and another business view leaves the Dec 12 sample in the new editor and resends it`,
      replies: { "his-ingest": [ingest.reply, ok(posted)] },
      steps: [
        { overview: ok(day(D11, false)), act: sendEdited(withPatient(sampleOf(day(D11, false), "charge"))), expect: { label: LIVE, figures: true, requests: { "his-ingest": 1 } } },
        { overview: ok(after), act: inOrder(pickScope("new_hospital"), ingest.release(status)), expect: { label: LIVE, figures: true, check: ({ view }) => expect(editor(view)).toBe(sampleOf(after, "charge")) } },
        { act: confirmPost, expect: { label: LIVE, figures: true, requests: { "his-ingest": 2 }, check: () => expect(wire()[1]).toBe(asEntered(sampleOf(after, "charge"))) } },
      ],
    };
  }),
];

describe("hospital page transitions (T3 fix r2, r3, r4, r5, r6, r7, r8)", () => {
  let page: Awaited<ReturnType<typeof mountPage>> | null = null;
  // A row that fails offline must not leave a paused send for the next row's reconnect to resume.
  afterEach(async () => {
    await page?.unmount();
    page?.qc.clear();
    page = null;
  });
  it("keeps the stock table but offers dispense only for a marked book, regardless of the demo flag", async () => {
    queues.overview = [ok(seeded)];
    page = await mountPage(new QueryClient(), ["pharmacy_stock:access", "pharmacy_stock:edit"]);
    const { view } = page;
    const offered = () => !!byTestId(view, "save-pharmacy-dispense");
    expect(offered()).toBe(true);
    for (const data of [seededWithRealStock, live, unmarked, { ...seededWithRealStock, demo: false }, { ...seeded, demo: false }]) {
      queues.overview = [ok(data)];
      await page.refetch();
      expect(byTestId(view, "pharmacy-stock")).toBeTruthy();
      expect(offered()).toBe(data.pharmacy.real_stock === false);
    }
    expect(sent.filter((s) => s.path !== "overview")).toEqual([]);
  });

  it.each(rows.map((r) => [`${r.finding}: ${r.name}`, r] as const))("%s", async (_name, row) => {
    queues = { ...row.replies };
    for (const [i, step] of row.steps.entries()) {
      if (step.overview !== undefined) queues.overview = [step.overview];
      if (!page) page = await mountPage();
      else if (step.remount) {
        await page.unmount();
        page = await mountPage(page.qc);
      } else if (step.overview !== undefined) await page.refetch();
      const { view } = page;
      if (step.act) await step.act(view, page.qc);
      const e = step.expect;
      const at = `step ${i + 1}`;
      const badge = byTestId(view, "hospital-source");
      expect(badge?.textContent ?? null, `${at} label`).toBe(e.label);
      expect(byTestId(view, "pharmacy-stock") !== null, `${at} figures`).toBe(e.figures);
      if (e.error !== undefined) expect(byTestId(view, "hospital-error") !== null, `${at} error card`).toBe(e.error);
      if (e.stale !== undefined) expect(byTestId(view, "hospital-stale") !== null, `${at} stale alert`).toBe(e.stale);
      if (e.record !== undefined) expect(byTestId(view, "record-view") !== null, `${at} record view`).toBe(e.record);
      if (e.logItems !== undefined) expect(all(byTestId(view, "hl7-log"), "LI").length, `${at} log entries`).toBe(e.logItems);
      for (const text of e.present ?? []) expect(view.textContent, `${at} shows ${text}`).toContain(text);
      for (const text of e.absent ?? []) expect(view.textContent, `${at} hides ${text}`).not.toContain(text);
      for (const [path, n] of Object.entries(e.requests ?? {})) expect(sent.filter((s) => s.path === path).length, `${at} ${path} requests`).toBe(n);
      e.check?.({ qc: page.qc, view });
    }
  }, 60_000); // a heap snapshot takes a few seconds
});

// Class H, every case: the browser sends the entered HL7 byte for byte (commander r4; the r3
// component filter turned the reviewer's CD credit into a void). Every case and the bytes that went
// out go to a fixture; hl7_sent_test.go checks sent == raw and parses the CD cases.
describe("HL7 goes to the server exactly as entered (T3 fix r4)", () => {
  const voided = messages.find((m) => m.id === "void")!.hl7;
  const segs = sample.split("\r");
  const field = (hl7: string, seg: string, i: number, value: string) => edit(hl7, seg, (f) => void (f[i] = value));
  const ft1 = (change: (f: string[]) => void) => edit(sample, "FT1", change);
  // Field indexes the parser reads, by segment and FT1 type (MSH index n is MSH-(n+1)).
  const READ: Record<string, number[]> = { MSH: [1, 2, 3, 6, 8, 9], PID: [], PV1: [3, 19], CG: [2, 6, 7, 11, 13, 14, 15], CD: [2, 6, 11, 14, 15] };
  const WHOLE = ["MSH-2", "MSH-10"]; // the encoding characters and the control id are read whole

  const generated: Array<[string, string]> = (["MSH", "PID", "PV1", "CG", "CD"] as const).flatMap((kind) => {
    const hl7 = kind === "CD" ? credit : sample;
    const seg = kind === "CG" || kind === "CD" ? "FT1" : kind;
    const width = hl7.split("\r").find((s) => s.startsWith(`${seg}|`))!.split("|").length;
    return Array.from({ length: width + 1 }, (_, n) => n + 1).flatMap((i): Array<[string, string]> => {
      const name = `${seg === "FT1" ? `FT1 ${kind}` : seg}-${seg === "MSH" ? i + 1 : i}`;
      if (!READ[kind].includes(i)) return [[`${name} unread`, field(hl7, seg, i, "LEAK")]];
      if (WHOLE.includes(name)) return [];
      return [
        [`${name} extra component`, edit(hl7, seg, (f) => void (f[i] = `${f[i] ?? ""}^LEAK`))],
        [`${name} second component`, edit(hl7, seg, (f) => { const c = (f[i] ?? "").split("^"); f[i] = [c[0], "LEAK", ...c.slice(1)].join("^"); })],
        [`${name} third component`, edit(hl7, seg, (f) => { const c = (f[i] ?? "").split("^"); f[i] = [c[0], c[1] ?? "", "LEAK", ...c.slice(3)].join("^"); })],
      ];
    });
  });
  const named: Array<[string, string]> = [
    ["reviewer: PV1-19 AN^HN", field(sample, "PV1", 19, "AN-DEMO-0077^HN-LEAK")],
    ["reviewer: FT1-7 code^patient^L", field(sample, "FT1", 7, "CODE^PATIENT-LEAK^L")],
    ["a self-pay line's insured amount", ft1((f) => { f[14] = "SELF_PAY"; f[15] = "LEAK"; })],
    ["a void line's unread fields", edit(voided, "FT1", (f) => { f[7] = "LEAK"; f[13] = "LEAK"; f[14] = "LEAK"; f[15] = "LEAK"; })],
    ["an unknown FT1 type", ft1((f) => { f[6] = "XX"; f[7] = "LEAK^LEAK"; })],
    ["a currency subcomponent", ft1((f) => void (f[11] = "100.00&LEAK"))],
    ["PID-3 patient identifier", field(sample, "PID", 3, "HN-LEAK-0001^^^DGH^MR")],
    ["PID-5 patient name", field(sample, "PID", 5, "LEAKNAME^PATIENT")],
    ["NK1 next of kin", sample.replace("\rPV1", "\rNK1|1|LEAKKIN^MOTHER|MTH\rPV1")],
    ["DG1 diagnosis", `${sample}\rDG1|1||LEAKDX^Leak diagnosis`],
    ["IN1 insurance member", `${sample}\rIN1|1|GOP|INS01|LEAK INSURER||||||||||||LEAKMEMBER`],
    ["NTE free-text note", `${sample}\rNTE|1||LEAK note about the patient`],
    ["a line with no segment id", `${sample}\rLEAK free text`],
    ["EVN operator", field(sample, "EVN", 3, "LEAKOP")],
    ["a second MSH later in the message", `${sample}\rMSH|^~\\&|LEAK|LEAK`],
    ["LF line breaks", withPatient(sample).replace(/\r/g, "\n")],
    ["MLLP framing", `\x0b${withPatient(sample)}\x1c\r`],
  ];
  const mustPass: Array<[string, string]> = [
    ...messages.map((m): [string, string] => [`fixture ${m.id}`, m.hl7]),
    ["the overview sample_hl7", overview.sample_hl7 ?? sample],
    ["garbage before MSH", `garbage\r${sample}`],
    ["no PID", segs.filter((s) => !s.startsWith("PID")).join("\r")],
    ["FT1 before PV1", [segs[0], ...segs.filter((s) => s.startsWith("FT1")), ...segs.slice(1).filter((s) => !s.startsWith("FT1"))].join("\r")],
    ["two PV1", sample.replace(/(PV1\|[^\r]*)/, "$1\r$1")],
    ["not DFT^P03", sample.replace("DFT^P03", "ADT^A01")],
    ["PV1 without encounter", field(sample, "PV1", 19, "")],
    ["empty", ""],
    ["MSH-7 short", field(sample, "MSH", 6, "2026120")],
    ["MSH-7 full-width digits", field(sample, "MSH", 6, "２０２６１２０２")],
    ["MSH-7 with a component", field(sample, "MSH", 6, "20261202093000^0700")],
    ["MSH-7 padded", field(sample, "MSH", 6, " 20261202 ")],
    ["MSH-7 impossible date", field(sample, "MSH", 6, "20261332")],
    ["MSH-7 with dashes", field(sample, "MSH", 6, "2026-12-02")],
    ["MSH-9 three components", field(sample, "MSH", 8, "DFT^P03^DFT_P03")],
    ["MSH-9 padded component", field(sample, "MSH", 8, "DFT ^P03")],
    ["MSH-9 byte-order mark", field(sample, "MSH", 8, "﻿DFT^P03")],
    ["MSH-9 lower case", field(sample, "MSH", 8, "dft^p03")],
    ["MSH-10 with a component", field(sample, "MSH", 9, "DEMO-1^X")],
    ["MSH-10 empty", field(sample, "MSH", 9, "")],
    ["MSH-3/4 padded with components", edit(sample, "MSH", (f) => { f[2] = " HIS ^X"; f[3] = " DGH-NEW ^Y"; })],
    ["MSH-4 and MSH-7 invalid", edit(sample, "MSH", (f) => { f[3] = "bad id!"; f[6] = "20261332"; })],
    ["FT1-6 with a component", ft1((f) => void (f[6] = "CG^X"))],
    ["FT1-6 lower case", ft1((f) => void (f[6] = "cg"))],
    ["FT1-6 padded", ft1((f) => void (f[6] = " CG "))],
    ["FT1-7 padded TMT", ft1((f) => void (f[7] = " 999 ^x^ TMT "))],
    ["FT1-7 empty TMT code", ft1((f) => void (f[7] = "^x^TMT"))],
    ["FT1-7 two components", ft1((f) => void (f[7] = "CODE^name"))],
    ["FT1-7 empty", ft1((f) => void (f[7] = ""))],
    ...["", "^", "^X", "100&USD", "100&", "-50", "&THB", " 100 ", "100.005", "1,000.00", "\u0085100\u0085", "﻿100", "100 & THB "].map(
      (v): [string, string] => [`FT1-11 ${JSON.stringify(v)}`, ft1((f) => void (f[11] = v))],
    ),
    ...["", "^", " ", "-5.00&THB", "5.00&USD"].map((v): [string, string] => [`credit FT1-11 ${JSON.stringify(v)}`, edit(credit, "FT1", (f) => void (f[11] = v))]),
    ["FT1-14 empty with FT1-15 set", ft1((f) => { f[14] = ""; f[15] = "100.00&THB"; })],
    ["FT1-14 empty with FT1-15 blank", ft1((f) => { f[14] = ""; f[15] = " "; })],
    ["FT1-14 padded SELF_PAY with garbage FT1-15", ft1((f) => { f[14] = " SELF_PAY ^X"; f[15] = "garbage"; })],
    ["FT1-15 over the total", ft1((f) => { f[14] = "INSURER_GOP"; f[15] = "99999999.00&THB"; })],
    ["FT1-15 a bare caret", ft1((f) => { f[14] = "INSURER_GOP"; f[15] = "^"; })],
    ["FT1-15 next-line character", ft1((f) => { f[14] = "INSURER_GOP"; f[15] = "\u0085"; })],
    ["FT1-13 empty", ft1((f) => void (f[13] = ""))],
    ["PV1-3 empty", field(sample, "PV1", 3, "")],
    ["PV1-19 component only", field(sample, "PV1", 19, "^AN")],
    ["PV1-19 padded", field(sample, "PV1", 19, " AN-1 ^X")],
    ["FT1-2 empty on a charge", ft1((f) => void (f[2] = ""))],
    ["FT1-2 empty on a credit", edit(credit, "FT1", (f) => void (f[2] = ""))],
  ];
  // hl7_sent_test.go reads these names: "CD FT1-11 U+001C" must be refused, never a void,
  // "CD with an amount" must post as a credit of 12,500.00 baht after the fixture charge, and
  // "CD over the self-pay left" must be refused by the ledger.
  const cd: Array<[string, string]> = [
    ["reviewer: CD FT1-11 U+001C then a final pipe", creditFS],
    ["CD FT1-11 U+001C then a final pipe, MLLP framed", `\x0b${creditFS}\x1c\r`],
    ["CD FT1-11 U+001C then a final pipe and CR", `${creditFS}\r`],
    ["CD FT1-11 U+001C then a final pipe, LF line breaks", creditFS.replace(/\r/g, "\n")],
    ["CD with an amount then a final pipe", creditAmount],
    ["CD with an amount then a final pipe, MLLP framed", `\x0b${creditAmount}\x1c\r`],
    ["CD over the self-pay left", creditOverSelfPay],
    ["CD over the self-pay left, MLLP framed", `\x0b${creditOverSelfPay}\x1c\r`],
    ["CD FT1-11 tab then a final pipe", edit(credit, "FT1", (f) => { f[11] = "\t"; f.splice(12, f.length, ""); })],
  ];
  const cases = [...generated, ...named, ...mustPass, ...cd];
  const bytes = (text: string) => Array.from(new TextEncoder().encode(text));
  const send = async (raw: string) => {
    queues = { "his-ingest": [ok(posted)] };
    sent = [];
    await postHisIngest(raw).catch(() => undefined);
    expect(sent.map((s) => s.path)).toEqual(["his-ingest"]);
    return sent[0];
  };

  it.each(cases)("%s goes out byte for byte", async (_name, raw) => {
    const { text, body } = await send(raw);
    expect(text).toBe(asEntered(raw));
    expect(bytes(body!.hl7!)).toEqual(bytes(raw));
  });

  it("writes every case and the bytes it sent for the Go cross-check", async () => {
    const written: Array<{ name: string; raw: string; sent: string }> = [];
    for (const [name, raw] of cases) written.push({ name, raw, sent: (await send(raw)).body!.hl7! });
    expect(new Set(written.map((c) => c.name)).size).toBe(written.length);
    await expect(`${JSON.stringify(written, null, 1)}\n`).toMatchFileSnapshot("../../../obserp/internal/hospital/testdata/hl7_sent.json");
  });
});

// FOLLOW-UP r8 (test:315): the replay check compares each balance on its own. An equal transfer between two
// payers, days, entities or accounts is a change; a key that only appears at zero is not.
describe("a ledger's balances are compared one by one (T3 fix r8)", () => {
  const base = createSimLedger({ as_of: overview.as_of, entities: overview.entities });
  ingestHl7(base, sample);
  const [hisDay] = Object.keys(base.his);
  const add = (l: SimLedger, key: string, d: number) => void (l.gl[key] = (l.gl[key] ?? 0) + d);
  const pay = (l: SimLedger, at: string, payer: string, d: number) => {
    const row = (l.his[at] ??= {}) as Record<string, number>;
    row[payer] = (row[payer] ?? 0) + d;
  };
  const none = moved(base, structuredClone(base));
  it.each([
    ["between two payers on one day", (l: SimLedger) => (pay(l, hisDay, "SELF_PAY", 100), pay(l, hisDay, "INSURER_GOP", -100))],
    ["between two days of one payer", (l: SimLedger) => (pay(l, hisDay, "SELF_PAY", 100), pay(l, `${hisDay}-later`, "SELF_PAY", -100))],
    ["between two days of one GL account", (l: SimLedger) => (add(l, "DGH9|2026-12-03|113001", 100), add(l, "DGH9|2026-12-04|113001", -100))],
    ["between two entities on one GL account", (l: SimLedger) => (add(l, "DGH9|2026-12-03|113001", 100), add(l, "NEW|2026-12-03|113001", -100))],
    ["between two GL accounts", (l: SimLedger) => (add(l, "DGH9|2026-12-03|113001", 100), add(l, "DGH9|2026-12-03|113002", -100))],
  ])("an equal transfer %s is a change", (_how, change) => {
    const after = structuredClone(base);
    change(after);
    expect(moved(base, after)).not.toEqual(none);
  });
  it.each([
    ["a copy", () => undefined],
    ["a GL key added at zero", (l: SimLedger) => add(l, "DGH9|2026-12-03|113001", 0)],
    ["a HIS payer added at zero", (l: SimLedger) => pay(l, hisDay, "SSO", 0)],
  ])("%s is no change", (_how, change) => {
    const after = structuredClone(base);
    change(after);
    expect(moved(base, after)).toEqual(none);
  });
});
