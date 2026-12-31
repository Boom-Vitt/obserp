import { describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { OperationsTab } from "../components/erp-suite/OperationsTab";
import type { ErpCmmsWorkOrder, ErpOverviewData } from "../lib/erpSuiteApi";
import { elements, json, mountAiPage } from "./mountAiPage";

type Ops = ErpOverviewData["operations"];
const empty: Ops = { cmms_assets: [], cmms_work_orders: [], helpdesk_tickets: [], projects: [], mrp_orders: [], fleet: [] };
const assets: Ops["cmms_assets"] = [{ asset_tag: "A1", name_th: "ปั๊ม", name_en: "Pump", department: "Test",
  status: "OPERATIONAL", next_pm_date: "2027-01-01", calibration_expiry: "2027-02-01" }];
const orders: ErpCmmsWorkOrder[] = ["PM", "CALIBRATION", "CORRECTIVE", "OTHER"].map(type => ({
  wo_no: "WO-" + type, asset_tag: "A1", wo_type: type as ErpCmmsWorkOrder["wo_type"], priority: "NORMAL",
  summary: "Test", status: "OPEN", scheduled_date: "2027-01-01",
}));
const tickets: Ops["helpdesk_tickets"] = [{ ticket_no: "T1", subject: "Printer", department: "Test",
  priority: "NORMAL", status: "OPEN", escalated: false, sla_due: "2027-01-01" }];
const readers = ["cmms:access", "tickets:access"];
const creators = [...readers, "cmms:create", "tickets:create"];

async function mount(locale: string, lists: Partial<Ops>, permissions = creators, busy = false) {
  const create = vi.fn(async () => {});
  const page = await mountAiPage(
    <AuthContext.Provider value={{ ready: true, status: "authenticated", session: { authenticated: true, permissions },
      signOut: async () => {}, clearLanding() {}, landing: false }}>
      <OperationsTab data={{ ...empty, ...lists }} isBusy={busy}
        onCreateWorkOrder={permissions.includes("cmms:create") ? create : undefined} onCreateTicket={create} />
    </AuthContext.Provider>, () => json({}), () => window.localStorage.setItem("obserp:locale", locale));
  expect(page.fetcher).not.toHaveBeenCalled();
  expect(create).not.toHaveBeenCalled();
  return page;
}

describe.each(["th", "en"])("Operations lists in %s", locale => {
  const th = locale === "th";
  const equipment = th ? "ไม่มีเครื่องมือแสดงในหน้านี้" : "No equipment shown in this view.";
  const work = th ? "ไม่มีใบงานแสดงในหน้านี้" : "No work orders shown in this view.";
  const ticket = th ? "ไม่มีคำขอแสดงในหน้านี้" : "No tickets shown in this view.";
  const workHint = th ? "ระบุรายละเอียดงานในแบบฟอร์มด้านบน" : "Enter a summary in the form above";
  const ticketHint = th ? "ระบุหัวข้อในแบบฟอร์มด้านบน" : "Enter a subject in the form above";

  it("replaces empty tables in their named sections and keeps the equipment prerequisite once", async () => {
    const page = await mount(locale, {});
    const section = (id: string) => elements(page.container).find(el => el.getAttribute("aria-labelledby") === id)!.textContent;
    expect(section("cmms-h")).toContain(equipment);
    expect(section("cmms-h")).toContain(work);
    expect(section("cmms-h")).not.toContain(workHint);
    expect(section("cmms-h").split(th ? "ไม่มีเครื่องมือให้เลือก" : "No equipment available.")).toHaveLength(2);
    expect(section("helpdesk-h")).toContain(ticket);
    expect(section("helpdesk-h")).toContain(ticketHint);
    for (const id of ["erp-cmms-assets", "erp-cmms-wos", "erp-helpdesk-list"]) expect(page.find(id)).toBeFalsy();
  });

  it("offers work order guidance alongside equipment and populated tickets", async () => {
    const page = await mount(locale, { cmms_assets: assets, helpdesk_tickets: tickets });
    expect(page.get("erp-cmms-assets").textContent).toContain(th ? "ปั๊ม" : "Pump");
    expect(page.get("erp-helpdesk-list").textContent).toContain("Printer");
    expect(page.container.textContent).toContain(workHint);
    expect(page.container.textContent).not.toContain(equipment);
    expect(page.container.textContent).not.toContain(ticket);
  });

  it("localizes table and card types even when equipment is empty", async () => {
    const page = await mount(locale, { cmms_work_orders: orders });
    expect(page.container.textContent).toContain(equipment);
    expect(page.container.textContent).not.toContain(work);
    const list = elements(page.get("erp-cmms-wos"));
    const labels = th ? ["บำรุงรักษาเชิงป้องกัน (PM)", "สอบเทียบ", "ซ่อมแก้ไข"] :
      ["Preventive maintenance (PM)", "Calibration", "Corrective maintenance"];
    const cards = list.filter(el => el.tagName === "ARTICLE");
    const body = list.find(el => el.tagName === "TBODY")!;
    [...labels, "OTHER"].forEach((label, i) => {
      expect(body.textContent).toContain(`A1 (${label})`);
      expect(elements(cards[i]).some(el => el.textContent === label)).toBe(true);
    });
  });

  it.each([false, true])("omits creation instructions for readers or busy forms (busy=%s)", async busy => {
    const page = await mount(locale, { cmms_assets: assets }, busy ? creators : readers, busy);
    expect(page.container.textContent).toContain(work);
    expect(page.container.textContent).toContain(ticket);
    expect(page.container.textContent).not.toContain(workHint);
    expect(page.container.textContent).not.toContain(ticketHint);
  });

  it("keeps guidance inside module visibility boundaries", async () => {
    const page = await mount(locale, {}, ["inventory:access"]);
    for (const text of [equipment, work, ticket, workHint, ticketHint]) expect(page.container.textContent).not.toContain(text);
  });
});
