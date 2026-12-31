import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { MarkdownView } from "../components/ai/MarkdownView";

describe("AI answer markdown", () => {
  it("renders a markdown table as a table, not raw pipes", () => {
    const answer = [
      "- **ใบที่ค้าง:**",
      "| เลขที่ | รายการ | ยอด |",
      "|---|:---|---:|",
      "| INV-2026-000001 | LINE bot deposit 50% | 90,000 |",
      "| DRAFT-000006 | Krua Thai | **40,000** |",
      "",
      "รวม 2 ใบ",
    ].join("\n");
    const html = renderToStaticMarkup(<MarkdownView content={answer} />);
    expect(html).toContain("<table");
    expect(html).toContain("<th>เลขที่</th><th>รายการ</th><th>ยอด</th>");
    expect(html).toContain("<td>INV-2026-000001</td><td>LINE bot deposit 50%</td><td>90,000</td>");
    expect(html).toContain("<td><strong>40,000</strong></td>");
    expect(html).not.toContain("|");
    expect(html).toContain("<p class=\"my-1\">รวม 2 ใบ</p>");
  });

  it("keeps a line with pipes but no rule under it as text", () => {
    const html = renderToStaticMarkup(<MarkdownView content={"| not a table |"} />);
    expect(html).not.toContain("<table");
    expect(html).toContain("| not a table |");
  });
});

it("renders Thai tables without outer pipes and keeps long code inside the answer", () => {
  const html = renderToStaticMarkup(<MarkdownView content={"**สรุป**\nสินค้า | จำนวน\n--- | ---:\n**น้ำดื่ม** | `รหัสยาวมาก`"} />);
  expect(html).toContain("<strong>น้ำดื่ม</strong>");
  expect(html).toContain("overflow-x-auto");
  expect(html).toContain("<code");
  expect(html).not.toMatch(/\*\*|\|/);
});
