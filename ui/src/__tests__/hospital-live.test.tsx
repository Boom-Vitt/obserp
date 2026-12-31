import { expect, it } from "vitest";
import { demoOverview } from "../components/hospital/fixtures";
import { AuthContext } from "../components/AuthGate";
import HospitalPage from "../routes/hospital";
import { mountAiPage } from "./mountAiPage";

const session = { authenticated: true, role: "member", hospital: true, permissions: ["hospital_finance:access", "hospital_finance:create", "pharmacy_stock:access"] };
const page = (reply: Response) => mountAiPage(
  <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
    <HospitalPage />
  </AuthContext.Provider>, url =>
  url.endsWith("/hospital/overview") ? reply : new Response("", { status: 404 }));

it.each([404, 405])("missing service (%i) never offers a local HIS post", async status => {
  const ui = await page(new Response("", { status }));
  expect(ui.find("hospital-error")).toBeTruthy();
  expect(ui.find("hl7-send")).toBeNull();
  expect(ui.find("tieout-variance")).toBeNull();
});

it("keeps the real HIS editor blank until the user supplies a message", async () => {
  const ui = await page(Response.json({ ...demoOverview(), demo: false }));
  expect(ui.find("hl7-sample")).toBeNull();
  expect(ui.get("hl7-message").textContent).toBe("");
  expect(ui.get("hl7-send").hasAttribute("disabled")).toBe(true);
  expect(ui.find("tieout-variance")).toBeTruthy();
});

it("keeps verified inventory without seeded figures or a dispense action", async () => {
  const data = demoOverview();
  data.pharmacy.real_stock = true;
  const ui = await page(Response.json(data));
  expect(ui.find("pharmacy-stock")).toBeTruthy();
  expect(ui.find("save-pharmacy-dispense")).toBeNull();
  expect(ui.find("tieout-variance")).toBeNull();
  expect(ui.find("hl7-send")).toBeNull();
});
