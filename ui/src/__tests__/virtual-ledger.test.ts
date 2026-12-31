import { describe, expect, it } from "vitest";
import type { LedgerEntry } from "../lib/api";
import { ledgerCountText, ledgerRowMatches } from "../components/VirtualLedgerTable";

const row = (doc_no: string, description: string): LedgerEntry => ({
  id: doc_no, doc_no, posted_at: "2026-12-01", account_code: "6100-OPEX", description,
  subtotal_baht: "100.00", vat_baht: "7.00", net_baht: "107.00",
});

describe("ledger search (VirtualLedgerTable)", () => {
  it("finds a row by the Thai text it shows, not only the stored English memo", () => {
    const claim = row("JE-0042", "Expense claim EXP-0007");
    expect(ledgerRowMatches(claim, "เบิกค่าใช้จ่าย", "th")).toBe(true);
    expect(ledgerRowMatches(claim, "exp-0007", "th")).toBe(true);
    expect(ledgerRowMatches(claim, "6100", "th")).toBe(true);
    expect(ledgerRowMatches(claim, "ใบแจ้งหนี้", "th")).toBe(false);
    // No document number column (#995), so the entry's own number is not searched.
    expect(ledgerRowMatches(claim, "je-0042", "th")).toBe(false);
  });

  it("counts a search against the loaded rows, not the server total", () => {
    expect(ledgerCountText(3, 120, 5000, true, "en")).toBe("3 of 120 loaded rows");
    expect(ledgerCountText(3, 120, 5000, true, "th")).toBe("พบ 3 จาก 120 แถวที่โหลด");
    expect(ledgerCountText(120, 120, 5000, false, "en")).toBe("Showing 120 of 5,000 rows");
    expect(ledgerCountText(120, 120, 5000, false, "th")).toBe("แสดง 120 จาก 5,000 แถว");
    expect(ledgerCountText(3, 40, 40, true, "th")).toBe("3 แถว");
    expect(ledgerCountText(40, 40, null, false, "en")).toBe("40 rows");
  });
});
