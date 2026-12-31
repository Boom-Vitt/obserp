import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createElement, type ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { AiHarnessInspector, canDecideApproval } from "../components/ai/AiHarnessInspector";
import { AiApprovalQueue, ApprovalCard, canSeeTechnicalApprovalDetails } from "../components/ai/ApprovalCard";
import { AccountingAssetsTab } from "../components/erp-suite/AccountingAssetsTab";
import { HrDmsTab } from "../components/erp-suite/HrDmsTab";
import { OperationsTab } from "../components/erp-suite/OperationsTab";
import { LotRecallResult, SupplyChainTab } from "../components/erp-suite/SupplyChainTab";
import {
  fixtureHarnessStatus,
  fixtureRememberMemory,
  fixtureForgetMemory,
  fixtureListApprovals,
  fixtureListMemories,
  fixtureSearchRag,
  getFixtureErpOverview,
  resetErpSuiteFixtures,
} from "../components/erp-suite/fixtures";
import {
  allocateFefoLots,
  calculatePayroll2026Local,
  computeMonthlyDepreciationSatang,
  decideAiApproval,
  ErpAuthError,
  ErpNotFoundError,
  evaluateJournalEntry,
  evaluateThreeWayMatchLocal,
  fetchAiApprovals,
  fetchAiHarnessStatus,
  fetchErpLotRecall,
  fetchErpOverview,
  forgetAiHarnessMemory,
  formatBaht,
  formatSatang,
  parseBahtToSatang,
  postErpJournalEntry,
  postErpPayroll2026Calculate,
  rememberAiHarnessMemory,
  satangFieldsAreIntegers,
  screenNonSamdQuery,
  searchAiHarnessRag,
  SSO_2026_MAX_SATANG,
  SSO_2026_WAGE_CAP_SATANG,
  validateLpaLeaveLocal,
  validateMemoryTextGuard,
} from "../lib/erpSuiteApi";
import { buildAccess } from "../lib/access";
import { I18nProvider } from "../lib/i18n";
import { REGISTERED_ROUTE_PATHS } from "../router";

vi.mock("../components/AccessLink", () => ({ AccessLink: "a" }));

const OWNER_SESSION: SessionInfo = {
  authenticated: true,
  user_id: "owner-1",
  email: "owner@creamledger.local",
  role: "owner",
};

function renderNode(node: ReactNode, qc = new QueryClient(), session: SessionInfo | null = OWNER_SESSION): string {
  return renderToStaticMarkup(
    createElement(
      QueryClientProvider,
      { client: qc },
      createElement(
        I18nProvider,
        null,
        createElement(
          AuthContext.Provider,
          {
            value: {
              status: session ? "authenticated" : "unauthenticated",
              ready: true,
              session,
              signOut: async () => {},
              landing: false,
              clearLanding: () => {},
            },
          },
          node,
        ),
      ),
    ),
  );
}

describe("Wave 2 Track D: ERP Suite satang & business domain logic", () => {
  beforeEach(() => {
    resetErpSuiteFixtures();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("handles exact satang formatting, parsing, and trust-boundary integer checks", () => {
    expect(formatSatang(0)).toBe("0.00");
    expect(formatSatang(1_750_000)).toBe("17,500.00");
    expect(formatSatang(87_500)).toBe("875.00");
    expect(formatBaht(-1_250)).toBe("฿-12.50");

    expect(parseBahtToSatang("17,500.00")).toBe(1_750_000);
    expect(parseBahtToSatang("875.5")).toBe(87_550);
    expect(parseBahtToSatang("10.555")).toBeNull();
    expect(parseBahtToSatang("-100")).toBeNull();

    expect(satangFieldsAreIntegers({ total_satang: 100, ratio_bps: 500, confidence: 0.95 })).toBe(true);
    expect(satangFieldsAreIntegers({ nested: [{ debit_satang: 12.34 }] })).toBe(false);
    expect(satangFieldsAreIntegers({ rate_bps: 7.5 })).toBe(false);
  });

  it("enforces balanced Debit == Credit satang checks, period locks, and straight-line depreciation", () => {
    const balanced = evaluateJournalEntry(
      [
        { account_code: "1110", debit_satang: 150_000, credit_satang: 0 },
        { account_code: "4110", debit_satang: 0, credit_satang: 150_000 },
      ],
      "2026-12-02",
      ["2026-10"],
    );
    expect(balanced.valid).toBe(true);
    expect(balanced.diff_satang).toBe(0);

    const unbalanced = evaluateJournalEntry(
      [
        { account_code: "1110", debit_satang: 150_000, credit_satang: 0 },
        { account_code: "4110", debit_satang: 0, credit_satang: 149_999 },
      ],
      "2026-12-02",
      ["2026-10"],
    );
    expect(unbalanced.valid).toBe(false);
    expect(unbalanced.reason).toBe("UNBALANCED");
    expect(unbalanced.diff_satang).toBe(1);

    const locked = evaluateJournalEntry(
      [
        { account_code: "1110", debit_satang: 100_000, credit_satang: 0 },
        { account_code: "4110", debit_satang: 0, credit_satang: 100_000 },
      ],
      "2026-10-15",
      ["2026-10"],
    );
    expect(locked.valid).toBe(false);
    expect(locked.reason).toBe("PERIOD_LOCKED");

    expect(computeMonthlyDepreciationSatang(120_000_000, 12_000_000, 60)).toBe(1_800_000);
  });

  it("allocates earliest non-expired FEFO lots, blocks expired/recalled lots, and evaluates 3-Way Match", () => {
    const overview = getFixtureErpOverview();
    const fefo = allocateFefoLots(overview.supply_chain.lots, {
      sku: "SKU-SAL-1000",
      qty: 150,
      as_of: overview.as_of,
    });
    expect(fefo.status).toBe("ALLOCATED");
    expect(fefo.picks).toEqual([
      { lot_no: "LOT-SAL-2612A", warehouse_id: "WH-PHARM-DGH9", expiry: "2027-02-18", qty: 120 },
      { lot_no: "LOT-SAL-2706B", warehouse_id: "WH-CENTRAL", expiry: "2027-08-30", qty: 30 },
    ]);
    expect(fefo.blocked_lots.map((b) => b.lot_no)).toContain("LOT-SAL-2605X");

    const matched = evaluateThreeWayMatchLocal({
      po_no: "PO-1",
      po_qty: 100,
      po_unit_satang: 4_500,
      grn_no: "GRN-1",
      grn_qty: 100,
      bill_no: "B-1",
      bill_qty: 100,
      bill_unit_satang: 4_500,
    });
    expect(matched.status).toBe("MATCHED");
    expect(matched.variance_satang).toBe(0);

    const heldQty = evaluateThreeWayMatchLocal({
      po_no: "PO-2",
      po_qty: 50,
      po_unit_satang: 38_000,
      grn_no: "GRN-2",
      grn_qty: 40,
      bill_no: "B-2",
      bill_qty: 50,
      bill_unit_satang: 38_000,
    });
    expect(heldQty.status).toBe("HELD");
    expect(heldQty.reason).toBe("QTY_EXCEEDS_GRN");
  });

  it("computes exact Thai 2026 Payroll SSO 17,500 THB / 875 THB cap and LPA No. 9 leave caps", () => {
    const p15k = calculatePayroll2026Local(1_500_000);
    expect(p15k.sso_wage_base_satang).toBe(1_500_000);
    expect(p15k.sso_employee_satang).toBe(75_000);
    expect(p15k.sso_capped).toBe(false);

    const p175k = calculatePayroll2026Local(1_750_000);
    expect(p175k.sso_wage_base_satang).toBe(SSO_2026_WAGE_CAP_SATANG);
    expect(p175k.sso_employee_satang).toBe(SSO_2026_MAX_SATANG);
    expect(p175k.sso_capped).toBe(true);

    const p30k = calculatePayroll2026Local(3_000_000);
    expect(p30k.sso_wage_base_satang).toBe(1_750_000);
    expect(p30k.sso_employee_satang).toBe(87_500);
    expect(p30k.sso_employer_satang).toBe(87_500);
    expect(p30k.sso_capped).toBe(true);

    const p85k = calculatePayroll2026Local(8_500_000);
    expect(p85k.sso_employee_satang).toBe(87_500);
    expect(p85k.pnd1_wht_satang).toBeGreaterThan(0);

    const matOk = validateLpaLeaveLocal("MATERNITY", 120);
    expect(matOk.allowed).toBe(true);
    expect(matOk.employer_paid_days).toBe(60);
    expect(matOk.sso_paid_days).toBe(60);
    expect(validateLpaLeaveLocal("MATERNITY", 121).allowed).toBe(false);

    expect(validateLpaLeaveLocal("PATERNITY", 15).allowed).toBe(true);
    expect(validateLpaLeaveLocal("PATERNITY", 16).allowed).toBe(false);

    const care = validateLpaLeaveLocal("NEWBORN_CARE", 15);
    expect(care.allowed).toBe(true);
    expect(care.pay_rate_bps).toBe(5_000);
  });
});

describe("Wave 2 Track D: API fallback, fail-closed auth, and AI Harness guardrails", () => {
  beforeEach(() => {
    resetErpSuiteFixtures();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  const mockFetch = (status: number, body: unknown) => {
    const spy = vi.fn(async () =>
      new Response(typeof body === "string" ? body : JSON.stringify(body), { status }),
    );
    vi.stubGlobal("fetch", spy);
    return spy;
  };

  it("never serves fixture data for a 404, 405 or network error, and switches to live API on 200", async () => {
    // Fixture strings that must never reach a signed-in organisation's page.
    const fixtureStrings = /LOT-CEF-2609A|LOT-SAL-2612A|PO-2026-0412|Krungthep Cold Logistics|ENC-2611-084/;
    mockFetch(404, "not found");
    await expect(fetchErpOverview()).rejects.toBeInstanceOf(ErpNotFoundError);
    await expect(fetchErpOverview()).rejects.toThrow("ไม่พบข้อมูล (HTTP 404)");
    await expect(postErpPayroll2026Calculate({ gross_monthly_satang: 3_000_000 })).rejects.toThrow("HTTP 404");

    // An unknown lot (the recall route answers 404 unknown_lot) renders "not found" and nothing invented.
    mockFetch(404, { error: "unknown_lot", detail: "no lot of that item has that number" });
    const recall = await fetchErpLotRecall("LOT-NEAR");
    expect(recall).toEqual({ source: "live", data: null });
    const recallHtml = renderNode(createElement(LotRecallResult, { trace: recall.data }));
    expect(recallHtml).toContain('data-testid="recall-not-found"');
    expect(recallHtml).not.toMatch(fixtureStrings);
    expect(recallHtml).not.toContain("RECALLED");

    mockFetch(405, "method not allowed");
    await expect(fetchAiHarnessStatus()).rejects.toBeInstanceOf(ErpNotFoundError);
    vi.stubGlobal("fetch", vi.fn(async () => {
      throw new TypeError("Failed to fetch");
    }));
    await expect(fetchErpOverview()).rejects.toThrow("เชื่อมต่อเซิร์ฟเวอร์ไม่ได้");

    mockFetch(200, { demo: true });
    await expect(fetchErpOverview()).rejects.toBeInstanceOf(ErpNotFoundError);
    mockFetch(200, { demo: true, accounting: { chart_of_accounts: [{ code: "FAKE" }] }, supply_chain: { on_hand: [{sku:"P1"}] } });
    const stockOnly = await fetchErpOverview();
    expect(stockOnly.data.supply_chain.on_hand?.[0]?.sku).toBe("P1");
    expect(stockOnly.data.accounting.coa).toEqual([]);

    // Live 200 path
    const liveData = getFixtureErpOverview();
    mockFetch(200, liveData);
    const liveRes = await fetchErpOverview();
    expect(liveRes.source).toBe("live");
    expect(liveRes.data.as_of).toBe("2026-12-02");
  });

  it("shows the organisation's own stock and a real lot's receipts and issues", async () => {
    mockFetch(200, {
      as_of: "2026-12-08",
      demo: false,
      supply_chain: {
        lots: [],
        on_hand: [{
          sku: "P1", name: "Product one", warehouse_code: "W1", warehouse_name: "North store", qty_on_hand: 7, unit: "box",
          value_satang: 70000, lots_in_stock: 2, reorder_min: 10, under_reorder: true, near_expiry: true, expired: false,
          expiring_lots: [{ lot_number: "LOT-NEAR", expiry_date: "2027-01-07", quantity: 2, expired: false }],
        }, {
          // A caller without finance or purchases access gets the row without value_satang.
          sku: "P2", name: "Product two", warehouse_code: "W1", warehouse_name: "North store", qty_on_hand: 3, unit: "box",
          lots_in_stock: 0, reorder_min: 0, under_reorder: false, near_expiry: false, expired: false, expiring_lots: [],
        }],
      },
    });
    const ov = (await fetchErpOverview()).data;
    expect(ov.supply_chain.on_hand?.[0]).toMatchObject({ sku: "P1", qty_on_hand: 7, value_satang: 70000, reorder_min: 10 });
    expect(ov.supply_chain.on_hand?.[1].value_satang).toBeUndefined();
    const html = renderNode(createElement(SupplyChainTab, {
      data: ov.supply_chain, asOf: ov.as_of, onLookupRecall: async () => null,
    }));
    expect(html).toContain('data-testid="erp-on-hand-list"');
    expect(html).toContain("North store");
    expect(html).toContain("LOT-NEAR (2027-01-07)");
    // Real stock replaces the sample lot table.
    expect(html).not.toContain('aria-labelledby="lots-h"');

    mockFetch(200, {
      source: "stock", lot_number: "LOT-NEAR",
      lots: [{
        lot_number: "LOT-NEAR", sku: "P1", name: "Product one", warehouse_code: "W1", warehouse_name: "North store",
        expiry_date: "2027-01-07", quantity: 2, unit: "box",
        moves: [
          { moved_at: "2026-10-31T18:30:00+00:00", kind: "receipt", quantity: 5, source_type: "purchase_order" },
          { moved_at: "2026-11-05T02:00:00+00:00", kind: "delivery", quantity: 3, source_type: "invoice" },
        ],
      }],
    });
    const recall = await fetchErpLotRecall("LOT-NEAR");
    const recallHtml = renderNode(createElement(LotRecallResult, { trace: recall.data }));
    // Dates are Bangkok business dates: 18:30 UTC on 31 Oct is 1 Nov in Bangkok.
    expect(recallHtml).toMatch(/2026-11-01 · รับเข้า · 5 box/);
    expect(recallHtml).toMatch(/2026-11-05 · จ่ายออก · 3 box/);
    expect(recallHtml).not.toContain("recall-not-found");
  });

  it("fails closed on 401/403 and rejects float _satang payloads", async () => {
    mockFetch(401, { error: "authentication_required" });
    await expect(fetchErpOverview()).rejects.toBeInstanceOf(ErpAuthError);

    mockFetch(403, { message: "forbidden" });
    await expect(fetchAiApprovals()).rejects.toBeInstanceOf(ErpAuthError);

    const bad = getFixtureErpOverview();
    bad.accounting.coa[0].balance_satang = 123.45;
    mockFetch(200, bad);
    await expect(fetchErpOverview()).rejects.toThrow("Invalid money or payload shape");

    mockFetch(409, { detail: "Fiscal period 2026-10 is closed" });
    await expect(
      postErpJournalEntry({
        posting_date: "2026-10-10",
        memo: "Closed period test",
        lines: [
          { account_code: "1110", debit_satang: 100, credit_satang: 0 },
          { account_code: "4110", debit_satang: 0, credit_satang: 100 },
        ],
      }),
    ).rejects.toThrow("Fiscal period 2026-10 is closed (HTTP 409)");
  });

  it("enforces Non-SaMD RAG screening, Maker-Checker approvals, and bi-temporal memory superseding", async () => {
    expect(screenNonSamdQuery("diagnose sepsis antibiotic dosage")).toBe("refused_clinical");
    expect(screenNonSamdQuery("แนะนำขนาดยาสำหรับผู้ป่วย")).toBe("refused_clinical");
    expect(screenNonSamdQuery("HN 1234567")).toBe("refused_sensitive_data");
    expect(screenNonSamdQuery("JCI FEFO quarantine protocol")).toBeNull();

    mockFetch(404, "not found");
    const refusedRag = await searchAiHarnessRag("diagnose antibiotic dosage");
    expect(refusedRag.data.status).toBe("refused_clinical");
    expect(refusedRag.data.hits).toEqual([]);

    mockFetch(200, fixtureSearchRag("FEFO"));
    const okRag = await searchAiHarnessRag("FEFO");
    expect(okRag.data.status).toBe("answered");
    expect(okRag.data.hits[0].grounded).toBe(true);

    // Approvals
    mockFetch(200, fixtureHarnessStatus());
    const statusRes = await fetchAiHarnessStatus();
    expect(statusRes.data.tools.length).toBeGreaterThanOrEqual(18);
    expect(statusRes.data.pending_approvals).toBe(3);

    mockFetch(404, "not found");
    await expect(decideAiApproval("apr-101", "approve")).rejects.toThrow("HTTP 404");
    expect(fixtureListApprovals().find((approval) => approval.id === "apr-101")?.status).toBe("PENDING_APPROVAL");
    mockFetch(409, { error: "approval_already_decided" });
    await expect(decideAiApproval("apr-101", "reject")).rejects.toThrow("HTTP 409");
    mockFetch(200, { item: { ...fixtureListApprovals()[0], status: "APPROVED" } });
    await expect(decideAiApproval("apr-101", "approve")).resolves.toMatchObject({ source: "live", data: { status: "APPROVED" } });

    // Memory guards & bi-temporal superseding
    expect(validateMemoryTextGuard("sk-1234567890123456", "semantic")).toContain("secrets");
    expect(validateMemoryTextGuard("Tax ID 1234567890123", "semantic")).toContain("9+ digit");

    const input = {
      content: "2026 SSO ceiling verified at 17,500 THB / 875 THB.",
      tier: "semantic",
      subject: "sso_cap_2026",
    } as const;
    mockFetch(404, "not found");
    await expect(rememberAiHarnessMemory(input)).rejects.toThrow("HTTP 404");
    const saved = fixtureRememberMemory(input);
    const oldMem = fixtureListMemories("", "semantic", true).find((m) => m.id === "mem-s-1");
    expect(oldMem?.valid_to).toBeTruthy();
    expect(oldMem?.superseded_by).toBe(saved.id);

    await expect(forgetAiHarnessMemory(saved.id)).rejects.toThrow("HTTP 404");
    fixtureForgetMemory(saved.id);
    expect(fixtureListMemories("", "semantic", false).some((m) => m.id === saved.id)).toBe(false);
  });
});

describe("Wave 2 Track D: Route registration & responsive SSR rendering", () => {
  beforeEach(() => {
    resetErpSuiteFixtures();
  });

  it("registers lazy /erp-suite route and renders all 4 ERP tabs + AI Harness Inspector", () => {
    expect(REGISTERED_ROUTE_PATHS).toContain("/erp-suite");

    const ov = getFixtureErpOverview();

    const accHtml = renderNode(
      createElement(AccountingAssetsTab, {
        data: ov.accounting,
        asOf: ov.as_of,
        onPostJe: async () => undefined,
        onTogglePeriod: async () => undefined,
        onReconcileBank: async () => undefined,
      }),
    );
    expect(accHtml).toContain("ex-desktop-table");
    expect(accHtml).toContain("ex-mobile-cards");
    expect(accHtml).toContain('data-testid="je-balance-check"');
    expect(accHtml).toContain("JE-2026-0891");
    // A closed period offers no Reopen (the server route only closes); an open one keeps Close Period.
    expect(accHtml).toContain('data-testid="period-reopen-unavailable-2026-10"');
    expect(accHtml).not.toContain('data-testid="period-toggle-2026-10"');
    expect(accHtml).toMatch(/data-testid="period-toggle-2026-1[12]"/);

    const supHtml = renderNode(
      createElement(SupplyChainTab, {
        data: ov.supply_chain,
        asOf: ov.as_of,
        onAllocateFefo: async () => allocateFefoLots(ov.supply_chain.lots, { sku: "SKU-SAL-1000", qty: 100, as_of: ov.as_of }),
        onLookupRecall: async () => {
          throw new Error("unused");
        },
        onEvaluateThreeWay: async () => ov.supply_chain.three_way_matches[0],
      }),
    );
    expect(supHtml).toContain('data-testid="fefo-allocate-btn"');
    expect(supHtml).toContain('data-testid="three-way-status"');
    expect(supHtml).toContain("LOT-CEF-2609A");

    const opsHtml = renderNode(
      createElement(OperationsTab, {
        data: ov.operations,
        onCreateWorkOrder: async () => undefined,
        onCreateTicket: async () => undefined,
      }),
    );
    expect(opsHtml).toContain("BME-9-0142");
    expect(opsHtml).toContain("HD-2612-104");
    expect(opsHtml).toContain("MO-2612-003");

    const hrHtml = renderNode(
      createElement(HrDmsTab, {
        data: ov.hr_dms,
        asOf: ov.as_of,
        onCalculatePayroll: async (g) => calculatePayroll2026Local(g),
        onSubmitLeave: async (i) => validateLpaLeaveLocal(i.leave_type, i.days),
      }),
    );
    expect(hrHtml).toContain("฿17,500.00");
    expect(hrHtml).not.toContain('data-testid="payroll-sample-note"');
    expect(hrHtml).not.toContain('data-testid="payroll-net-pay"');
    expect(hrHtml).toContain("฿875.00");
    expect(hrHtml).toContain("120");
    expect(hrHtml).toContain("SOP-JCI-MMU-04");

    const qc = new QueryClient();
    qc.setQueryData(["ai-harness", "status"], { source: "fixture", data: fixtureHarnessStatus() });
    qc.setQueryData(["ai-harness", "approvals"], { source: "fixture", data: { items: fixtureListApprovals() } });
    qc.setQueryData(["ai-harness", "rag", "FEFO"], { source: "fixture", data: fixtureSearchRag("FEFO") });
    qc.setQueryData(["ai-harness", "memories", "", "all", true], {
      source: "fixture",
      data: { items: fixtureListMemories("", "all", true) },
    });

    const inspectorApprovals = renderNode(
      createElement(AiHarnessInspector, { compact: true, initialTab: "approvals" }),
      qc,
    );
    expect(inspectorApprovals).toContain('data-testid="harness-non-samd-badge"');
    expect(inspectorApprovals).toContain('data-testid="approve-action-apr-101"');
    expect(inspectorApprovals).toContain("CaMeL Taint");

    const inspectorMemory = renderNode(
      createElement(AiHarnessInspector, { compact: true, initialTab: "memory" }),
      qc,
    );
    expect(inspectorMemory).toContain('data-testid="harness-remember-btn"');
    expect(inspectorMemory).toContain("sso_cap_2026");

    const inspectorRag = renderNode(
      createElement(AiHarnessInspector, { compact: true, initialTab: "rag" }),
      qc,
    );
    expect(inspectorRag).toContain('data-testid="harness-rag-hit"');
    expect(inspectorRag).toContain("SOP-JCI-MMU-04#3.2");
  });

  it("hides approvals on the AI-only (harness) server and never waits on them", () => {
    const qc = new QueryClient();
    qc.setQueryData(["ai-harness", "status"], { source: "fixture", data: fixtureHarnessStatus() });
    const html = renderNode(createElement(AiHarnessInspector, { compact: true, initialTab: "approvals" }), qc, {
      ...OWNER_SESSION,
      surface_mode: "harness",
    });
    expect(html).not.toContain("harness-tab-approvals");
    expect(html).not.toContain("harness-pending-count");
    expect(html).not.toContain("harness-loading");
    expect(html).not.toContain("approve-action-");
    expect(html).toContain('data-testid="harness-tab-rag"');
    expect(qc.getQueryState(["ai-harness", "approvals"])?.fetchStatus ?? "idle").toBe("idle");
  });

  it("shows the AI harness error, never default figures, when the status call fails", () => {
    // retryOnMount off: a static render then shows the settled failure instead of starting a new fetch.
    const qc = new QueryClient({ defaultOptions: { queries: { retryOnMount: false } } });
    qc.getQueryCache()
      .build(qc, { queryKey: ["ai-harness", "status"] })
      .setState({ status: "error", error: new Error("HTTP 503"), fetchStatus: "idle" });
    const html = renderNode(createElement(AiHarnessInspector, { compact: true, initialTab: "rag" }), qc);
    expect(html).toContain('data-testid="harness-error"');
    expect(html).toContain("HTTP 503");
    expect(html).not.toContain("CaMeL: ACTIVE");
    expect(html).not.toContain("RRF k=60");
    expect(html).not.toContain("รออนุมัติ 0");
    expect(html).not.toContain("0 Pending");

    const loading = renderNode(createElement(AiHarnessInspector, { compact: true, initialTab: "rag" }), new QueryClient());
    expect(loading).toContain('data-testid="harness-loading"');
    expect(loading).not.toContain("CaMeL:");
    expect(loading).not.toContain('data-testid="harness-pending-count"');
  });

  it("shows Approve and Reject exactly when obserpd accepts the decision", () => {
    const owner: SessionInfo = { authenticated: true, user_id: "u-owner", role: "owner" };
    const admin: SessionInfo = { authenticated: true, user_id: "u-admin", role: "admin" };
    const member: SessionInfo = {
      authenticated: true,
      user_id: "u-member",
      role: "member",
      permissions: ["assistant:access", "finance:access", "finance:approve", "expenses:access", "expenses:create"],
    };
    const legacyMember: SessionInfo = { authenticated: true, user_id: "u-member", role: "member" };
    const noExpenseMember: SessionInfo = {
      authenticated: true,
      user_id: "u-member",
      role: "member",
      permissions: ["dashboard:access"],
    };

    const items = [
      {
        id: "own-owner",
        action_type: "draft_journal_entry",
        status: "PENDING_APPROVAL" as const,
        proposed_by: "u-owner",
        created_at: "2026-12-07",
        rationale: "Owner own journal",
        camel_tainted: false,
        payload: {},
      },
      {
        id: "own-admin",
        action_type: "create_cmms_work_order",
        status: "PENDING_APPROVAL" as const,
        proposed_by: "u-admin",
        created_at: "2026-12-07",
        rationale: "Admin own work order",
        camel_tainted: false,
        payload: {},
      },
      {
        id: "own-member",
        action_type: "create_helpdesk_ticket",
        status: "PENDING_APPROVAL" as const,
        proposed_by: "u-member",
        created_at: "2026-12-07",
        rationale: "Member own ticket",
        camel_tainted: false,
        payload: {},
      },
      {
        id: "exp-member",
        action_type: "create_expense_claim",
        status: "PENDING_APPROVAL" as const,
        proposed_by: "u-member",
        created_at: "2026-12-07",
        rationale: "Member expense claim",
        camel_tainted: false,
        payload: { date: "2026-12-07", amount_satang: 12000, category: "ค่าเดินทาง" },
      },
      {
        id: "rem-member",
        action_type: "create_reminder",
        status: "PENDING_APPROVAL" as const,
        proposed_by: "u-member",
        created_at: "2026-12-07",
        rationale: "Remind morning report",
        camel_tainted: false,
        payload: { text: "ส่งเวรเช้า", remind_at: "2026-12-08T09:00:00+07:00" },
      },
    ];

    expect(canDecideApproval(items[0], owner)).toBe(true);
    expect(canDecideApproval(items[1], admin)).toBe(true);
    expect(canDecideApproval(items[2], member)).toBe(false);
    expect(canDecideApproval(items[2], legacyMember)).toBe(false);
    expect(canDecideApproval(items[2], owner)).toBe(true);
    expect(canDecideApproval(items[2], admin)).toBe(true);
    expect(canDecideApproval(items[0], member)).toBe(false);
    expect(canDecideApproval(items[3], member)).toBe(true);
    expect(canDecideApproval(items[3], noExpenseMember)).toBe(false);
    expect(canDecideApproval(items[3], owner)).toBe(false);
    expect(canDecideApproval(items[3], admin)).toBe(false);
    expect(canDecideApproval(items[4], member)).toBe(true);
    expect(canDecideApproval(items[4], owner)).toBe(false);
    expect(canDecideApproval(items[0], null)).toBe(false);

    const renderFor = (s: SessionInfo | null) => {
      const qc = new QueryClient();
      qc.setQueryData(["ai-harness", "approvals"], { source: "live", data: { items } });
      return renderNode(createElement(AiApprovalQueue, { card: true }), qc, s);
    };
    const hasButtons = (html: string, id: string) =>
      html.includes(`data-testid="approve-action-${id}"`) && html.includes(`data-testid="reject-action-${id}"`);
    const hasNeither = (html: string, id: string) =>
      !html.includes(`data-testid="approve-action-${id}"`) && !html.includes(`data-testid="reject-action-${id}"`);

    // A drafter may only reject their own journal; another owner or admin approves it.
    const onlyReject = (html: string, id: string) =>
      !html.includes(`data-testid="approve-action-${id}"`) && html.includes(`data-testid="reject-action-${id}"`);

    const ownerHtml = renderFor(owner);
    expect(onlyReject(ownerHtml, "own-owner")).toBe(true);
    expect(hasButtons(ownerHtml, "own-member")).toBe(true);
    expect(hasNeither(ownerHtml, "exp-member")).toBe(true);

    const adminHtml = renderFor(admin);
    expect(hasButtons(adminHtml, "own-admin")).toBe(true);
    expect(hasButtons(adminHtml, "own-member")).toBe(true);
    expect(hasNeither(adminHtml, "exp-member")).toBe(true);

    const memberHtml = renderFor(member);
    expect(hasNeither(memberHtml, "own-member")).toBe(true);
    expect(hasNeither(memberHtml, "own-owner")).toBe(true);
    expect(hasButtons(memberHtml, "exp-member")).toBe(true);
  });

  it("offers a retry when the approval queue cannot load (D1 F04 row 22)", () => {
    // retryOnMount off keeps the cached error on first render instead of an optimistic loading state.
    const qc = new QueryClient({ defaultOptions: { queries: { retryOnMount: false } } });
    qc.getQueryCache().build(qc, { queryKey: ["ai-harness", "approvals"] }).setState({
      data: undefined,
      dataUpdateCount: 0,
      dataUpdatedAt: 0,
      error: new Error("boom"),
      errorUpdateCount: 1,
      errorUpdatedAt: 1,
      fetchFailureCount: 1,
      fetchFailureReason: new Error("boom"),
      fetchMeta: null,
      isInvalidated: false,
      status: "error",
      fetchStatus: "idle",
    });
    const html = renderNode(createElement(AiApprovalQueue, { card: true }), qc);
    expect(html).toContain('data-testid="approval-queue-error"');
    expect(html).toContain('data-testid="approval-queue-retry"');
    expect(html).not.toContain("boom");
  });

  it("renders plain Thai sentences, hides technical blocks from staff, and collapses decided history", () => {
    const staff: SessionInfo = {
      authenticated: true,
      user_id: "u-staff",
      role: "member",
      permissions: ["assistant:access", "expenses:access", "expenses:create"],
    };
    const legacyStaff: SessionInfo = { authenticated: true, user_id: "u-staff", role: "member" };
    const techOps: SessionInfo = {
      authenticated: true,
      user_id: "u-tech",
      role: "member",
      roles: ["technology_ops"],
      permissions: ["assistant:access"],
    };
    const owner: SessionInfo = { authenticated: true, user_id: "u-owner", role: "owner" };

    expect(canSeeTechnicalApprovalDetails(buildAccess(staff), staff)).toBe(false);
    expect(canSeeTechnicalApprovalDetails(buildAccess(legacyStaff), legacyStaff)).toBe(false);
    expect(canSeeTechnicalApprovalDetails(buildAccess(techOps), techOps)).toBe(true);
    expect(canSeeTechnicalApprovalDetails(buildAccess(owner), owner)).toBe(true);

    const items = [
      {
        id: "wait-claim",
        action_type: "create_expense_claim",
        status: "PENDING_APPROVAL" as const,
        proposed_by: "u-staff",
        proposed_by_label: "staff@creamledger.local",
        created_at: "2026-12-06T20:12:22Z",
        rationale: "ผู้ใช้แจ้งขอเบิกค่าใช้จ่าย ต้องผ่าน Maker-Checker",
        camel_tainted: true,
        taint_source: "local_graph",
        payload: { amount_satang: 35000, category: "ค่าเดินทาง", date: "2026-02-12" },
      },
      {
        id: "old-decided",
        action_type: "create_helpdesk_ticket",
        status: "REJECTED" as const,
        proposed_by: "u-staff",
        proposed_by_label: "staff@creamledger.local",
        created_at: "2026-12-05T10:00:00Z",
        decided_at: "2026-12-05T11:00:00Z",
        decision_reason: "QA test cleanup",
        rationale: "Old decided item",
        camel_tainted: false,
        payload: { summary: "เครื่องพิมพ์ชั้น 2", location: "ฝ่ายบัญชี" },
      },
    ];

    const qc = new QueryClient();
    qc.setQueryData(["ai-harness", "approvals"], { source: "live", data: { items } });

    const staffHtml = renderNode(createElement(AiApprovalQueue, { card: true }), qc, staff);
    expect(staffHtml).toContain("ร่างจาก AI รออนุมัติ");
    expect(staffHtml).toContain("ขอเบิกค่าใช้จ่ายของคุณ หมวดค่าเดินทาง จำนวน ฿350.00");
    expect(staffHtml).toContain("12 ก.พ. 2569");
    expect(staffHtml).toContain("2569");
    expect(staffHtml).toContain("รออนุมัติ");
    expect(staffHtml).toContain('data-testid="approval-history-toggle"');
    expect(staffHtml).toContain("ประวัติ (1)");

    // Non-technical staff never sees raw JSON, tool names, CaMeL badges, internal headings, or decided cards by default.
    expect(staffHtml).not.toContain('data-testid="approval-card-old-decided"');
    expect(staffHtml).not.toContain('data-testid="approval-tech-wait-claim"');
    expect(staffHtml).not.toContain("create_expense_claim");
    expect(staffHtml).not.toContain("CaMeL");
    expect(staffHtml).not.toContain("Maker-Checker");
    expect(staffHtml).not.toContain("amount_satang");
    expect(staffHtml).not.toContain("PENDING_APPROVAL");
    expect(staffHtml).not.toContain("QA test cleanup");
    expect(staffHtml).not.toContain("2026-12-06T20:12:22Z");

    const techHtml = renderNode(createElement(AiApprovalQueue, { card: true }), qc, techOps);
    expect(techHtml).toContain('data-testid="approval-tech-wait-claim"');
    expect(techHtml).toContain("create_expense_claim");
    expect(techHtml).toContain("CaMeL Taint");

    const reminderHtml = renderNode(
      createElement(ApprovalCard, {
        id: "rem-1",
        summary: "จะเตือนคุณ พ. 8 ธ.ค. 09:00 น. ว่า “ส่งรายงานเวรเช้า”",
        status: "PENDING_APPROVAL",
        createdAt: "2026-12-07T08:00:00+07:00",
        canDecide: true,
        approveLabel: "ยืนยัน",
        rejectLabel: "ยกเลิก",
        onApprove: () => {},
        onReject: () => {},
      }),
      qc,
      staff,
    );
    expect(reminderHtml).toContain("จะเตือนคุณ พ. 8 ธ.ค. 09:00 น. ว่า “ส่งรายงานเวรเช้า”");
    expect(reminderHtml).toContain("ยืนยัน");
    expect(reminderHtml).toContain("ยกเลิก");
    expect(reminderHtml).not.toContain("CaMeL");

    const ownJournal = { id: "je-1", summary: "บันทึกบัญชี", status: "PENDING_APPROVAL" as const, canDecide: true, onApprove: () => {}, onReject: () => {} };
    const ownHtml = renderNode(createElement(ApprovalCard, { ...ownJournal, needsOtherApprover: true }), qc, staff);
    expect(ownHtml).toContain("ต้องให้เจ้าของหรือผู้ดูแลคนอื่นอนุมัติ");
    expect(ownHtml).not.toContain('data-testid="approve-action-je-1"');
    expect(ownHtml).toContain('data-testid="reject-action-je-1"');
    expect(renderNode(createElement(ApprovalCard, ownJournal), qc, staff)).toContain('data-testid="approve-action-je-1"');

    const writeOff = { id: "je-2", action_type: "draft_journal_entry", status: "PENDING_APPROVAL" as const, proposed_by: "u-other",
      created_at: "2026-12-20", rationale: "", camel_tainted: false, payload: {}, write_off_satang: 500_000 };
    expect(renderNode(createElement(ApprovalCard, { id: "je-2", item: writeOff }), qc, staff)).toContain("ตัดลูกหนี้ค่ารักษา");
    expect(renderNode(createElement(ApprovalCard, { id: "je-2", item: { ...writeOff, write_off_satang: undefined } }), qc, staff)).not.toContain("ตัดลูกหนี้");
  });
});
