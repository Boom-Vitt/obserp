import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { OrganizationBranches, type BranchNode, type BranchView } from "../components/OrganizationBranches";
import { I18nProvider } from "../lib/i18n";

const east: BranchNode = { id: "east", name: "สาขาตะวันออก", selectable: true, children: [] };
const main: BranchNode = { id: "main", name: "สำนักงานใหญ่", selectable: false, children: [east] };
function render(view: Partial<BranchView> = {}) {
  return renderToStaticMarkup(<I18nProvider><OrganizationBranches view={{
    roots: [main], selectedId: east.id, switching: false, select: vi.fn(), ...view,
  }} /></I18nProvider>);
}

describe("organization branches", () => {
  it("names the current branch with its disclosed parent and selects only the granted child", () => {
    const html = render();
    expect(html).toContain("สำนักงานใหญ่ › สาขาตะวันออก");
    expect(html).toContain('<span class="cl-branch-parent">สำนักงานใหญ่</span>');
    expect(html.match(/<button /g)).toHaveLength(1);
    expect(html).toContain('aria-current="true"');
  });
  it("does not treat a missing or revoked selection as current", () => {
    for (const selectedId of [null, "revoked", main.id]) {
      const html = render({ selectedId });
      expect(html).toContain("ทุกสาขาที่ได้รับสิทธิ์");
      expect(html).not.toContain("aria-current");
      expect(html).not.toContain("revoked");
    }
  });
  it("handles zero grants and a switch in progress", () => {
    const empty = render({ roots: [] });
    expect(empty).toContain("ไม่มีสาขาที่ได้รับสิทธิ์");
    expect(empty).not.toContain("<button");
    const pending = render({ switching: true });
    expect(pending).toContain('disabled=""');
    expect(pending).toContain('role="status"');
  });
});
