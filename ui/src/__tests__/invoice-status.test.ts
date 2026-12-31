import { describe, expect, it } from "vitest";
import { bangkokToday, initials, invoiceState, matchesInvoice, tabCounts } from "../lib/invoiceStatus";

describe("mobile invoice status", () => {
  const today = "2026-12-05";

  it("classifies like the receivables rollup", () => {
    expect(invoiceState({ status: "draft", due_date: "2026-01-01" }, today)).toBe("draft");
    expect(invoiceState({ status: "paid" }, today)).toBe("paid");
    expect(invoiceState({ status: "void" }, today)).toBe("void");
    expect(invoiceState({ status: "cancelled" }, today)).toBe("void");
    expect(invoiceState({ status: "overdue", due_date: "2026-12-31" }, today)).toBe("overdue");
    expect(invoiceState({ status: "sent", due_date: "2026-12-04" }, today)).toBe("overdue");
    expect(invoiceState({ status: "sent", due_date: "2026-12-05" }, today)).toBe("open");
    expect(invoiceState({ status: "partially_paid", due_date: null }, today)).toBe("open");
    expect(invoiceState({ status: "sent", due_date: "2026-12-04", outstanding_satang: 0 }, today)).toBe("paid");
  });

  it("counts overdue invoices as outstanding too", () => {
    expect(tabCounts(["open", "overdue", "draft", "paid", "void"])).toEqual({ all: 5, open: 2, overdue: 1, draft: 1, paid: 1 });
  });

  it("uses the Bangkok calendar day", () => {
    expect(bangkokToday(new Date("2026-12-04T17:30:00Z"))).toBe("2026-12-05");
  });

  it("searches number, customer and amount", () => {
    const row = { doc_no: "INV-2026-0142", client_name: "Siam Artisan Coffee Co.", net_satang: 10_400_000 };
    expect(matchesInvoice(row, "0142")).toBe(true);
    expect(matchesInvoice(row, "artisan")).toBe(true);
    expect(matchesInvoice(row, "104,000")).toBe(true);
    expect(matchesInvoice(row, "104000.00")).toBe(true);
    expect(matchesInvoice(row, "99")).toBe(false);
    expect(matchesInvoice(row, "")).toBe(true);
  });

  it("makes avatar initials", () => {
    expect(initials("Siam Artisan Coffee Co.")).toBe("SA");
    expect(initials("ครัวไทย ดีไลท์")).toBe("ค");
    expect(initials("  ")).toBe("?");
  });
});
