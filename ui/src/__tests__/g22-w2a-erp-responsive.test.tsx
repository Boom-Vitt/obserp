import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { AcceptedQuoteHandoff, ProcurementApprovals } from "../components/BusinessActions";
import { formatCompactBaht } from "../components/charts/FinanceCharts";
import LazyAppointmentsCalendar from "../components/LazyAppointmentsCalendar";
import { ToastProvider } from "../components/ToastProvider";
import { I18nProvider } from "../lib/i18n";
import { DeskEntry } from "../routes/commercial/HospitalDeskPage";
import RemindersPage from "../routes/workspace/RemindersPage";
import { FakeDocument, FakeElement, settle, type FakeNode } from "./fakeDom";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children, ...rest }: { children: ReactNode } & Record<string, unknown>) => <a {...rest}>{children}</a>,
  useNavigate: () => vi.fn(),
  useRouter: () => null,
  useRouterState: () => "/dashboard",
  useSearch: () => ({}),
}));

const srcRoot = resolve(__dirname, "..");
const readSrc = (rel: string) => readFileSync(resolve(srcRoot, rel), "utf8");

/** Checks that every `:hover` rule in a stylesheet is enclosed in `@media (hover: hover)`. */
function findUnguardedHovers(css: string): string[] {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const unguarded: string[] = [];
  let depth = 0;
  let hoverMediaDepth: number | null = null;
  let i = 0;
  while (i < stripped.length) {
    const ch = stripped[i];
    if (ch === "{") {
      const before = stripped.slice(Math.max(0, i - 160), i);
      const lastDelim = Math.max(before.lastIndexOf("}"), before.lastIndexOf(";"), before.lastIndexOf("{"));
      const header = before.slice(lastDelim + 1).trim();
      depth += 1;
      if (/@media[^{]*hover\s*:\s*hover/i.test(header)) {
        hoverMediaDepth = depth;
      } else if (/:hover\b/.test(header) && hoverMediaDepth === null) {
        unguarded.push(header);
      }
    } else if (ch === "}") {
      if (hoverMediaDepth === depth) hoverMediaDepth = null;
      depth = Math.max(0, depth - 1);
    }
    i += 1;
  }
  return unguarded;
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

function allElements(node: FakeNode): FakeElement[] {
  return node.childNodes.flatMap((c) => (c instanceof FakeElement ? [c, ...allElements(c)] : []));
}

let unmountActive: (() => void) | undefined;

afterEach(async () => {
  await act(async () => unmountActive?.());
  unmountActive = undefined;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function mountComponent(
  node: ReactNode,
  opts: {
    session?: Record<string, unknown>;
    respond?: (url: string) => Response | Promise<Response>;
  } = {},
) {
  const doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), {
    document: doc,
    HTMLIFrameElement: class {},
    location: { origin: "http://127.0.0.1:3000", hostname: "127.0.0.1", search: "" },
    localStorage: { getItem: () => null, setItem: () => undefined, removeItem: () => undefined },
    sessionStorage: { getItem: () => null, setItem: () => undefined, removeItem: () => undefined },
    innerWidth: 390,
    innerHeight: 844,
    setTimeout,
    clearTimeout,
    requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0),
    cancelAnimationFrame: clearTimeout,
  });
  doc.defaultView = win;
  const fetcher = vi.fn(async (input: RequestInfo | URL) =>
    opts.respond ? opts.respond(String(input)) : json({ items: [] }),
  );
  for (const [k, v] of Object.entries({
    window: win,
    document: doc,
    IS_REACT_ACT_ENVIRONMENT: true,
    fetch: fetcher,
    HTMLElement: FakeElement,
    Element: FakeElement,
    ShadowRoot: class {},
    HTMLIFrameElement: win.HTMLIFrameElement,
  })) {
    vi.stubGlobal(k, v);
  }
  const { createRoot } = await import("react-dom/client");
  const container = doc.body.appendChild(doc.createElement("div")) as FakeElement;
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const root = createRoot(container as unknown as Element);
  unmountActive = () => root.unmount();
  await act(async () => {
    root.render(
      <QueryClientProvider client={client}>
        <I18nProvider>
          <ToastProvider>
            <AuthContext.Provider
              value={{
                session: {
                  authenticated: true,
                  user_id: "u1",
                  org_id: "o1",
                  role: "member",
                  roles: ["member"],
                  permissions: ["finance:access", "requisitions:access", "requisitions:create"],
                  ...opts.session,
                },
                status: "authenticated",
                ready: true,
                signOut: async () => undefined,
                landing: false,
                clearLanding: () => undefined,
              }}
            >
              {node}
            </AuthContext.Provider>
          </ToastProvider>
        </I18nProvider>
      </QueryClientProvider>,
    );
  });
  await settle();
  return { container, fetcher };
}

describe("G22 W2-A — Studio (/studio) responsive tables, grids & touch targets", () => {
  it("wraps Schema, Pivot, and Audit tables in overflow-x-auto cl-fit-frame with cl-table-stack and data-label", () => {
    const src = readSrc("routes/studio/index.tsx");
    const fitFrames = src.match(/overflow-x-auto cl-fit-frame/g) ?? [];
    expect(fitFrames.length).toBeGreaterThanOrEqual(3);
    const stackedTables = src.match(/className="cl-table cl-table-stack/g) ?? [];
    expect(stackedTables.length).toBeGreaterThanOrEqual(4);
    expect(src).toContain('data-label={tx("รหัสฟิลด์", "Field key")}');
    expect(src).toContain('data-label={tx("จำนวน", "Count")}');
    expect(src).toContain('data-label={tx("การทำงาน", "Action")}');
  });

  it("uses auto-fit minmax(min(100%,220px),1fr) grid, wraps badges, labels archive button, and stacks date field", () => {
    const src = readSrc("routes/studio/index.tsx");
    expect(src).not.toContain("md:grid-cols-3");
    const autoFitGrids = src.match(/grid-cols-\[repeat\(auto-fit,minmax\(min\(100%,220px\),1fr\)\)\]/g) ?? [];
    expect(autoFitGrids.length).toBeGreaterThanOrEqual(3);
    expect(src).toContain("whitespace-normal [overflow-wrap:anywhere]");
    expect(src).toContain('aria-label={`${tx("เก็บถาวรฟิลด์", "Archive field")} ${f.field_key}`}');
    expect(src).toMatch(/field\.field_type === "date"[\s\S]{0,160}flex-col/);
  });
});

describe("G22 W2-A — Hospital responsive CSS & workflow forms", () => {
  const css = readSrc("components/hospital/hospital.css");

  it("guards all :hover rules inside @media (hover: hover)", () => {
    expect(findUnguardedHovers(css)).toEqual([]);
  });

  it("fixes statement tbody th wrapping, mobile input width, variance clamp, ratio clip, cert collapse, select styling, and split breakpoint", () => {
    expect(css).toMatch(/\.hx-statement tbody th\s*\{[^}]*white-space:\s*normal[^}]*overflow-wrap:\s*break-word/s);
    expect(css).toMatch(/@media\s*\(max-width:\s*639px\)\s*\{[\s\S]*\.hx-statement \.hx-field input\s*\{[^}]*width:\s*120px/s);
    expect(css).toMatch(/\.hx-variance-figure\s*\{[^}]*clamp\(24px,\s*6vw,\s*64px\)[^}]*line-height:\s*1\.25[^}]*overflow-wrap:\s*anywhere/s);
    expect(css).toMatch(/\.hx-form\s*\{[^}]*minmax\(min\(100%,\s*180px\),\s*1fr\)/s);
    expect(css).toMatch(/\.hx-field\s+(?:input,\s*\.hx-field\s+select|:is\(input,\s*select\))/s);
    expect(css).toMatch(/\.hx-field input\[inputmode="decimal"\],\s*\.hx-field input\[inputmode="numeric"\]\s*\{[^}]*text-align:\s*right/s);
    expect(css).toMatch(/@media\s*\(max-width:\s*1080px\)\s*\{\s*\.hx-split,\s*\.hx-split\.is-even/s);
    expect(css).toMatch(/@media\s*\(max-width:\s*480px\)[\s\S]*\.hx-cert dl[\s\S]*minmax\(0,\s*1fr\)/s);
    expect(css).toMatch(/@media\s*\(max-width:\s*480px\)[\s\S]*\.hx-ratio-mark span/s);
    expect(css).toMatch(/\.hx-title\s*\{[^}]*line-height:\s*1\.4/s);
    // Preserved contracts
    expect(css).toContain("repeat(auto-fit, minmax(min(170px, 100%), 1fr))");
    expect(css).toMatch(/\.hx-tap\s*\{\s*min-height:\s*44px;/);
  });

  it("uses .hx-form grid in HospitalWorkflowForms fieldset", () => {
    const src = readSrc("components/hospital/HospitalWorkflowForms.tsx");
    expect(src).toMatch(/<fieldset className="hx-form"/);
  });
});

describe("G22 W2-A — ERP Suite responsive CSS & components", () => {
  const css = readSrc("components/erp-suite/erp-suite.css");

  it("guards all :hover rules and fixes auto-fit grids, 480px 2-col floor, mobile cards, and Thai line-height", () => {
    expect(findUnguardedHovers(css)).toEqual([]);
    expect(css).toMatch(/\.ex-form-grid\s*\{[^}]*minmax\(min\(100%,\s*260px\),\s*1fr\)/s);
    expect(css).toMatch(/\.ex-kpis\s*\{[^}]*minmax\(min\(100%,\s*152px\),\s*1fr\)/s);
    expect(css).toMatch(/\.ex-grid-2\s*\{[^}]*minmax\(min\(100%,\s*480px\),\s*1fr\)/s);
    expect(css).toMatch(/\.ex-mcard-head\s*\{[^}]*flex-wrap:\s*wrap[^}]*min-width:\s*0/s);
    expect(css).toMatch(/\.ex-title\s*\{[^}]*line-height:\s*1\.4/s);
    expect(css).toMatch(/@media\s*\(max-width:\s*360px\)[\s\S]*\.ex-mcard-grid[\s\S]*minmax\(0,\s*1fr\)/s);
    expect(css).toMatch(/@media\s*\(min-width:\s*640px\)\s*and\s*\(max-width:\s*839px\)[\s\S]*\.ex-mobile-cards[\s\S]*repeat\(2,\s*minmax\(0,\s*1fr\)\)/s);
  });

  it("keeps fitted figures on one line while badge labels can wrap outside tables", () => {
    const shared = readSrc("styles/cream-ledger.css");
    expect(shared).toMatch(/\[data-fit-figure\]\s*\{[^}]*white-space: nowrap[^}]*overflow-x: auto/);
    expect(shared).toMatch(/\.cl-metric-badge\s*\{[^}]*max-width: 100%[^}]*overflow-wrap: anywhere[^}]*white-space: normal/);
    expect(shared).toMatch(/\.cl-badge\.tabular-nums:not\(table \*\)[^{]*\{[^}]*white-space: normal[^}]*overflow: visible/);
    expect(css).toContain(".ex-kpi:has([data-wide-figure])");
    const invoices = readSrc("components/finance/mobile-finance.css");
    expect(invoices).toMatch(/\.cl-minv-end\s*\{[^}]*max-width: 100%[^}]*grid-template-columns: minmax\(0, 1fr\)/);
  });

  it("styles bank reconciliation select and spans trash/alert elements across full grid row", () => {
    const acct = readSrc("components/erp-suite/AccountingAssetsTab.tsx");
    expect(acct).toContain('className="cl-input max-w-full min-w-0"');
    expect(acct).toMatch(/col-span-full|gridColumn:\s*"1 \/ -1"/);
    const ops = readSrc("components/erp-suite/OperationsTab.tsx");
    expect(ops).toMatch(/createTicket\.isError[\s\S]{0,80}(?:col-span-full|gridColumn:\s*"1 \/ -1")/);
    const suiteRoute = readSrc("routes/erp-suite/index.tsx");
    expect(suiteRoute).toContain("whitespace-normal [overflow-wrap:anywhere]");
  });
});

describe("G22 W2-A — FinanceCharts compact formatter & responsive container", () => {
  it("formats baht compactly for Y-axis ticks", () => {
    expect(formatCompactBaht(1_200_000)).toBe("1.2M");
    expect(formatCompactBaht(500_000)).toBe("500k");
    expect(formatCompactBaht(2_000_000)).toBe("2M");
    expect(formatCompactBaht(850)).toBe("850");
    expect(formatCompactBaht(-1_500_000)).toBe("-1.5M");
  });

  it("uses clamped container height, width={56}, and tick fontSize 12 on both charts", () => {
    const src = readSrc("components/charts/FinanceCharts.tsx");
    expect(src).toContain("min-w-0 h-[clamp(220px,32vh,380px)]");
    expect((src.match(/width=\{56\}/g) ?? []).length).toBeGreaterThanOrEqual(2);
    expect((src.match(/fontSize:\s*12/g) ?? []).length).toBeGreaterThanOrEqual(4);
  });
});

describe("G22 W2-A — Commercial, CRM Inbox, Workspace, Close, Calendar & BusinessActions", () => {
  it("keeps mobile-finance.css free of unguarded :hover, adds 1024px 2-col close layout, and sets 1.45 line-height on .cl-minv-sub", () => {
    const css = readSrc("components/finance/mobile-finance.css");
    expect(findUnguardedHovers(css)).toEqual([]);
    expect(css).toMatch(/\.cl-minv-sub\s*\{[^}]*line-height:\s*1\.45/s);
    expect(css).toMatch(/@media\s*\(min-width:\s*1024px\)[\s\S]*\.cl-close-layout/s);
  });

  it("renders RemindersPage heading with flex items-center gap-2 and semantic list (no .cl-nav)", async () => {
    const { container } = await mountComponent(<RemindersPage />, {
      respond: () =>
        json({
          items: [{ id: "r1", text: "ส่งรายงานบัญชี", remind_at: "2026-12-16T09:00:00Z", status: "pending" }],
        }),
    });
    const h1 = allElements(container).find((el) => el.nodeName === "H1");
    expect(h1?.getAttribute("class") ?? "").toContain("flex items-center gap-2");
    const ul = allElements(container).find((el) => el.nodeName === "UL");
    expect(ul?.getAttribute("class") ?? "").not.toContain("cl-nav");
  });

  it("wraps LazyAppointmentsCalendar DayPicker in max-w-full overflow-x-auto", () => {
    const html = renderToStaticMarkup(<LazyAppointmentsCalendar selected={new Date("2026-12-16T00:00:00Z")} onSelect={() => undefined} />);
    expect(html).toContain("max-w-full overflow-x-auto");
  });

  it("does not fetch or render AcceptedQuoteHandoff when session lacks ar_claims_acct role", async () => {
    const { container, fetcher } = await mountComponent(<AcceptedQuoteHandoff />, {
      session: { role: "owner", roles: ["owner"], permissions: ["finance:access", "finance:create"] },
    });
    expect(fetcher).not.toHaveBeenCalled();
    expect(container.textContent).toBe("");
  });

  it("gives ProcurementApprovals summary min-h-11 and stacks labels cleanly", async () => {
    const { container } = await mountComponent(<ProcurementApprovals />, {
      respond: () => json({ requisitions: [] }),
    });
    const summary = allElements(container).find((el) => el.nodeName === "SUMMARY");
    expect(summary?.getAttribute("class") ?? "").toContain("min-h-11");
  });

  it("uses sm:grid-cols-2 lg:grid-cols-4 in HospitalDeskPage DeskEntry", () => {
    const html = renderToStaticMarkup(
      <DeskEntry
        entry={{ queue_ref: "q-1", scheduled_at: "2026-12-16T09:00:00Z", destination: "OPD 1", status: "booked" }}
        locale="th"
        number={1}
      />,
    );
    expect(html).toContain("sm:grid-cols-2 lg:grid-cols-4");
  });

  it("updates CrmInboxPanel and commercial/index.tsx responsive rules without breaking inline minHeight 44", () => {
    const crm = readSrc("components/crm/CrmInboxPanel.tsx");
    expect(crm).not.toContain("max-h-[340px]");
    expect(crm).toContain("min-h-[min(68dvh,720px)]");
    expect(crm).toContain("max-w-[min(78%,72ch)]");
    expect(crm).toContain("break-all");
    expect(crm).toContain("leading-normal");

    const comm = readSrc("routes/commercial/index.tsx");
    expect(comm).toContain("matchMedia");
    expect(comm).toContain("ยังไม่อ่าน ${unreadChatCount}");
    expect(comm).toContain("max-h-[55dvh]");
    expect(comm).not.toContain("maxHeight: 320");
    // Preserved inline style contract for mobile-g18-erp-graph.test.tsx
    expect(comm).toContain("style={{ minHeight: 44");
  });
});
