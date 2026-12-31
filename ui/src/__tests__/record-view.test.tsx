import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { opensRecord, RecordView, useRecordView } from "../components/RecordView";
import { I18nProvider } from "../lib/i18n";

function Rows() {
  const record = useRecordView(() => []);
  return <table><tbody><tr {...record.rowProps({ id: "1" })}><td>ผู้ขาย</td></tr></tbody></table>;
}

describe("record view", () => {
  it("makes a row clickable and reachable by keyboard", () => {
    expect(renderToStaticMarkup(<Rows />)).toContain('<tr data-opens="true" tabindex="0">');
  });
  it("leaves a click on a control inside the row to that control", () => {
    const on = (control: boolean) => ({ closest: () => (control ? {} : null) });
    expect(opensRecord(on(false))).toBe(true);
    expect(opensRecord(on(true))).toBe(false);
  });
  it("shows each field with its Thai label and one close button", () => {
    const html = renderToStaticMarkup(<I18nProvider><RecordView onClose={() => {}} fields={[{ label: "ชื่อ", value: "บริษัท ตัวอย่าง" }]} /></I18nProvider>);
    expect(html).toContain("<dt>ชื่อ</dt><dd>บริษัท ตัวอย่าง</dd>");
    expect(html.match(/<button/g)).toHaveLength(1);
  });
});
