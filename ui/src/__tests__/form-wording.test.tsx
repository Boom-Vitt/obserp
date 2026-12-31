import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { readableRef } from "../components/BusinessActions";
import { RecordFieldInput } from "../routes/studio";

describe("forms speak to people, not to the database", () => {
  it("never shows a database id as a new record's number", () => {
    expect(readableRef("INV-00000-2026-000001")).toBe("INV-00000-2026-000001");
    expect(readableRef("3f2b9c1e-8d4a-4f6b-9a2e-1c5d7e9f0a1b")).toBe("");
    expect(readableRef("DRAFT-3f2b9c1e-8d4a-4f6b-9a2e-1c5d7e9f0a1b")).toBe("");
  });

  it("gives a studio date field a date picker, its name and the required rule", () => {
    const html = renderToStaticMarkup(
      <RecordFieldInput field={{ field_key: "bought_on", field_type: "date" } as never} label="วันที่ซื้อ" th required value="" onChange={() => {}} />,
    );
    expect(html).toContain('type="date"');
    expect(html).toContain("วันที่ซื้อ *");
    expect(html).toContain("required");
  });
});
