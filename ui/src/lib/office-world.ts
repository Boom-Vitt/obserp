export type OfficeZoneId =
  | "overview"
  | "accounting"
  | "clinic"
  | "inventory"
  | "purchasing"
  | "people"
  | "crm"
  | "documents"
  | "projects"
  | "assistant"
  | "factory"
  | "settings";

export type DepartmentId = Exclude<OfficeZoneId, "overview">;

export type Vec3 = readonly [number, number, number];

type OfficeZone = {
  label: string;
  labelTh: string;
  detail: string;
  detailTh: string;
  route: string;
  /** Floor centre of the zone's room (y is the floor level). */
  at: Vec3;
  /** Room width, height and depth; the camera frames this box when the zone's module is open. */
  size: Vec3;
};

/** Storey height shared by the office wings and the stepped HQ. */
export const COMPANY_PITCH = 3.2;
const level = (n: number) => n * COMPANY_PITCH;

/** The five buildings share the existing department IDs. The POS storefront keeps the legacy clinic key. */
export const COMPANY_ZONES: Record<OfficeZoneId, OfficeZone> = {
  overview: { label: "Company", labelTh: "บริษัท", detail: "Every department on one campus.", detailTh: "ทุกแผนกในที่เดียว", route: "/", at: [0, 0, 1], size: [72, 21, 44] },
  accounting: { label: "Finance", labelTh: "การเงิน", detail: "Income, spending and the books.", detailTh: "รายรับ รายจ่าย และงบการเงิน", route: "/finance", at: [-14, 0, 13], size: [17, level(2), 10] },
  clinic: { label: "Shop", labelTh: "หน้าร้าน", detail: "The shop counter and its sales.", detailTh: "ขายหน้าร้านและโชว์รูม", route: "/pos", at: [-19.5, 0, -8], size: [8, 6, 12] },
  inventory: { label: "Warehouse", labelTh: "คลังสินค้า", detail: "Stock on hand and its movements.", detailTh: "สินค้าคงคลังและการเคลื่อนไหว", route: "/inventory", at: [-29, 0, -8], size: [11, 6, 12] },
  purchasing: { label: "Receiving", labelTh: "จัดซื้อรับของ", detail: "Purchase orders and goods received.", detailTh: "ใบสั่งซื้อและการรับสินค้า", route: "/purchases", at: [-29, 0, 1.5], size: [11, 3.6, 7] },
  people: { label: "HR", labelTh: "บุคคล", detail: "People, payroll and leave.", detailTh: "พนักงาน เงินเดือน และการลา", route: "/hr", at: [17, 0, 14], size: [17, COMPANY_PITCH, 10] },
  crm: { label: "Sales", labelTh: "ฝ่ายขาย", detail: "Customers, deals and their chats.", detailTh: "ลูกค้า ดีล และแชทลูกค้า", route: "/clients", at: [12.75, COMPANY_PITCH, 14], size: [8.5, COMPANY_PITCH, 10] },
  documents: { label: "Documents", labelTh: "เอกสาร", detail: "Files, notes and scanned documents.", detailTh: "ไฟล์ บันทึก และเอกสารสแกน", route: "/ocr", at: [-14, level(2), 13], size: [17, COMPANY_PITCH, 10] },
  projects: { label: "Planning", labelTh: "แผนงาน", detail: "Plans and the organisation chart.", detailTh: "แผนงานและผังองค์กร", route: "/planner", at: [21.25, COMPANY_PITCH, 14], size: [8.5, COMPANY_PITCH, 10] },
  assistant: { label: "AI Centre", labelTh: "ศูนย์ AI", detail: "Headquarters, AI and the company knowledge base.", detailTh: "สำนักงานใหญ่ ถาม AI และค้นคลังความรู้", route: "/ai", at: [0, 0, -12], size: [21, level(5), 12] },
  factory: { label: "Data Factory", labelTh: "โรงงานข้อมูล", detail: "Document, vision and voice imports for AI.", detailTh: "นำเข้าเอกสาร ภาพ และเสียงสำหรับ AI", route: "/data-factory", at: [25, 0, -9], size: [20, 7, 13] },
  settings: { label: "Management", labelTh: "ผู้บริหาร", detail: "System settings and users.", detailTh: "ตั้งค่าระบบและผู้ใช้", route: "/settings", at: [-1, level(5), -12], size: [16, COMPANY_PITCH, 11] },
};

export const OFFICE_ZONES = COMPANY_ZONES;

const OFFICE_ROUTE_ZONES: Readonly<Record<string, OfficeZoneId | undefined>> = {
  "/dashboard": "overview",
  "/finance": "accounting",
  "/reports": "accounting",
  "/expenses": "accounting",
  "/close": "accounting",
  "/withholding": "accounting",
  "/clinic-charts": "clinic",
  "/clinic": "clinic",
  "/hospital": "clinic",
  "/appointments": "clinic",
  "/inventory": "inventory",
  "/erp-suite": "inventory",
  "/products": "inventory",
  "/warehouse": "inventory",
  "/purchases": "purchasing",
  "/requisitions": "purchasing",
  "/vendors": "purchasing",
  "/hr": "people",
  "/payroll": "people",
  "/self-service": "people",
  "/meetings": "people",
  "/chat": "people",
  "/clients": "crm",
  "/deals": "crm",
  "/quotes": "crm",
  "/pos": "clinic",
  "/telesale": "crm",
  "/crm": "crm",
  "/drive": "documents",
  "/notes": "documents",
  "/ocr": "documents",
  "/planner": "projects",
  "/org-chart": "projects",
  "/ai": "assistant",
  "/data-factory": "factory",
  "/settings": "settings",
};

export function officeZoneFor(pathname: string | null | undefined): OfficeZoneId {
  const segment = (pathname ?? "").split(/[/?#]/)[1];
  const route = `/${segment ?? ""}`;
  return OFFICE_ROUTE_ZONES[route] ?? "overview";
}

/** Window edges (CSS px) that the top bar, the home overlay or a module panel cover over the 3D office. */
export type ViewInset = { top: number; right: number; bottom: number };
