import { describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { SettingsPage } from "../routes/ops";
import { SharedDomainPage } from "../routes/SharedDomainPage";
import { fire, settle, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const setPreference = vi.fn();
vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light", setPreference }) }));
vi.mock("@tanstack/react-router", () => ({
  useRouter: () => undefined,
  Link: ({ to, children }: { to: string; children: React.ReactNode }) => <a href={to}>{children}</a>,
}));

const endpoint = "/api/v2/ops/settings";

it.each(["th", "en"])("holds a rejected logo without posting or displaying server details (%s)", async locale => {
  const { get, fetcher, container } = await mountAiPage(<SettingsPage />, url =>
    json(url.endsWith("/brand") ? { can_edit: true } : { items: [] }), () => localStorage.setItem("obserp:locale", locale));
  fetcher.mockClear();
  fetcher.mockResolvedValueOnce(json({ error: "patient_data_blocked", message: "ข้อมูลลับ private-detail" }, 422));
  await fire(get("company-logo-camera"), "onChange", { currentTarget: { files: [new File(["x"], "image.heic")], value: "x" } });
  expect(container.textContent).toContain(locale === "en" ? "not approved for storage or sharing" : "ยังไม่อนุญาตให้เก็บหรือส่งต่อ");
  expect(container.textContent).not.toMatch(/private-detail|ข้อมูลลับ|patient_data_blocked/);
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual(["/api/v2/storage/files"]);
});
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.nodeName === tag);
function pngLogo(width: number, height: number) {
  const header = new DataView(new ArrayBuffer(24));
  new Uint8Array(header.buffer).set([137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 13, 73, 72, 68, 82]);
  header.setUint32(16, width);
  header.setUint32(20, height);
  return new File([header], "logo.png", { type: "image/png" });
}

it.each([
  ["company-logo-camera", new File(["synthetic"], "image.HEIC")],
  ["company-logo-input", new File(["synthetic"], "iPhone.JPEG", { type: "image/jpeg" })],
  ["company-logo-input", pngLogo(2401, 100)],
  ["company-logo-input", pngLogo(2000, 2001)],
] as const)("converts the logo from %s and waits for an explicit save (%#)", async (picker, file) => {
  const { get, click, fetcher } = await mountAiPage(<SettingsPage />, url =>
    json(url.endsWith("/brand") ? { can_edit: true } : { items: [] }));
  vi.stubGlobal("FileReader", class {
    onload?: () => void;
    result = "";
    readAsDataURL(file: File) { this.result = "data:" + file.type + ";base64,/9j/2Q=="; this.onload?.(); }
  });
  const camera = get("company-logo-camera");
  expect(camera.getAttribute("capture")).toBe("environment");
  expect(get("company-logo-input").getAttribute("accept")).toContain(".heic");
  fetcher.mockClear();
  fetcher.mockResolvedValueOnce(new Response(new Uint8Array([255, 216, 255, 217]), { headers: { "Content-Type": "image/jpeg" } }));
  const target = { files: [file], value: "pick" };
  await fire(get(picker), "onChange", { currentTarget: target, target });
  expect(target.value).toBe("");
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual(["/api/v2/storage/files"]);
  expect(get("settings-company-logo").getAttribute("src")).toBe("data:image/jpeg;base64,/9j/2Q==");
  await click("company-brand-save");
  expect(JSON.parse(String(fetcher.mock.calls[1][1]?.body)).logo_base64).toBe("data:image/jpeg;base64,/9j/2Q==");
});

it("does not resend the logo when final review is unavailable", async () => {
  const { get, click, fetcher, container } = await mountAiPage(<SettingsPage />, (url, init) =>
    init?.method === "POST" ? json({ error: "attachment_review_unavailable", message: "private-detail" }, 503)
      : json(url.endsWith("/brand") ? { can_edit: true } : { items: [] }), () => localStorage.setItem("obserp:locale", "en"));
  vi.stubGlobal("FileReader", class {
    onload?: () => void;
    result = "data:image/png;base64,ABCD";
    readAsDataURL() { this.onload?.(); }
  });
  fetcher.mockClear();
  await fire(get("company-logo-input"), "onChange", { currentTarget: { files: [pngLogo(100, 100)] } });
  await click("company-brand-save");
  await settle();
  expect(container.textContent).toContain("File review is unavailable");
  expect(container.textContent).not.toContain("private-detail");
  expect(fetcher).toHaveBeenCalledOnce();
});

it("ignores an earlier camera response after a second file is picked", async () => {
  const { get, fetcher } = await mountAiPage(<SettingsPage />, url => json(url.endsWith("/brand") ? { can_edit: true } : { items: [] }));
  vi.stubGlobal("FileReader", class {
    onload?: () => void;
    result = "";
    readAsDataURL(file: File) { this.result = "data:" + file.type + ";base64,new"; this.onload?.(); }
  });
  let finish!: (response: Response) => void;
  fetcher.mockClear();
  fetcher.mockReturnValueOnce(new Promise<Response>(resolve => { finish = resolve; }));
  const target = { files: [new File(["synthetic"], "old.heic")], value: "old" };
  await fire(get("company-logo-camera"), "onChange", { currentTarget: target });
  expect(get("company-brand-save").hasAttribute("disabled")).toBe(true);
  await fire(get("company-logo-input"), "onChange", { currentTarget: { files: [pngLogo(2000, 2000)] } });
  finish(new Response(new Uint8Array([255, 216, 255, 217]), { headers: { "Content-Type": "image/jpeg" } }));
  await settle();
  expect(fetcher.mock.calls[0][1]?.signal?.aborted).toBe(true);
  expect(get("settings-company-logo").getAttribute("src")).toBe("data:image/png;base64,new");
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it("leaves the logo and photo pickers unavailable for a read-only brand", async () => {
  const { find } = await mountAiPage(<SettingsPage />, url =>
    json(url.endsWith("/brand") ? { can_edit: false } : { items: [] }));
  expect(find("company-logo-camera")).toBeNull();
  expect(find("company-logo-input")).toBeNull();
});

const report = {
  observed_at: "2026-11-21T08:15:00.123456+00:00",
  sections: {
    stale: { count: 37, items: [{ id: "private-id", title: "private-title", href: "/private-link" }] },
    blocked: { count: 0 },
    approval: { count: 9 },
  },
  jobs: { count: 24, items: [] },
  agent: { runs: 42, failures: 2, window_days: 30, known_cost_satang: "123456" },
  unexpected: "secret",
};
const indicators = { sqlite_aead: "healthy", pqtls: "X25519MLKEM768", osjail: "active" };

// The fake DOM has no native keyboard or toggle dispatch. Check the native
// focus targets and send the toggle notification a browser would deliver.
async function disclose(details: FakeElement, open = true) {
  const summary = tags(details, "SUMMARY")[0];
  expect(summary.parentNode === details).toBe(true);
  expect(summary.hasAttribute("tabindex")).toBe(false);
  summary.focus();
  await fire(details, "onToggle", { currentTarget: Object.assign(details, { open }), target: details });
  expect(summary.ownerDocument?.activeElement === summary).toBe(true);
}

describe.each(["th", "en"] as const)("QA365 desktop settings (%s)", locale => {
  const th = locale === "th";
  const language = () => localStorage.setItem("obserp:locale", locale);
  const mount = (data: unknown, status = 200) => mountAiPage(
    <SharedDomainPage routeKey="settings" endpoint={endpoint} columns={[]} omitHeader />,
    () => json({ data }, status), language,
  );

  it("names the immediate destination and keeps appearance a separate native choice", async () => {
    setPreference.mockClear();
    const { container, click, get, fetcher, memory } = await mountAiPage(
      <SettingsPage />, url => json(url === endpoint ? { data: report } : { items: [] }), language,
    );
    const button = tags(container, "BUTTON")[0];
    const summary = tags(container, "SUMMARY")[0];
    const action = th ? "เปลี่ยนเป็นภาษาอังกฤษทันที" : "Switch to Thai now";
    expect(button.getAttribute("type")).toBe("button");
    expect.soft(button.textContent).toContain(action);
    expect.soft(button.getAttribute("aria-label") ?? button.textContent).toContain(action);
    expect.soft(tags(button, "SVG").length).toBe(1);
    expect.soft(summary.textContent).toContain(th ? "เลือกธีมสี" : "Choose theme");
    expect(summary.textContent).toContain(th ? "สว่าง" : "Light");
    expect(summary.parentNode?.nodeName).toBe("DETAILS");
    expect((summary.parentNode as FakeElement).hasAttribute("open")).toBe(false);
    expect(tags(summary, "SVG")).toHaveLength(2);
    expect(get("theme-pref-light").getAttribute("aria-pressed")).toBe("true");
    expect(get("theme-pref-dark").getAttribute("aria-pressed")).toBe("false");
    button.focus();
    await click(button);
    expect(button.ownerDocument?.activeElement === button).toBe(true);
    expect(memory.get("obserp:locale")).toBe(th ? "en" : "th");
    expect.soft(button.textContent).toContain(th ? "Switch to Thai now" : "เปลี่ยนเป็นภาษาอังกฤษทันที");
    expect(setPreference).not.toHaveBeenCalled();
    await click("theme-pref-dark");
    expect(setPreference.mock.calls).toEqual([["dark"]]);
    expect(get("raw-diagnostics").hasAttribute("open")).toBe(false);
    expect(fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"]).sort()).toEqual(
      ["ai/models", "ai/status", "network/tailscale", "ops/settings", "workspace/brand", "workspace/custom-roles/ai-team"].map(path => ["/api/v2/" + path, "GET"]),
    );
  });

  it("does not mount or fetch desktop diagnostics in the native mobile shell", async () => {
    const { find, fetcher } = await mountAiPage(<SettingsPage />, () => json({ items: [] }), () => {
      language();
      Object.assign(window, { innerWidth: 390, obserpNativeAndroid: {} });
    });
    expect(find("raw-diagnostics")).toBeNull();
    expect(fetcher.mock.calls.some(([url]) => url === endpoint)).toBe(false);
  });

  it("discloses only reported totals and Bangkok time, with a second deliberate raw view", async () => {
    const { get, container, fetcher } = await mount(report);
    const outer = get("raw-diagnostics");
    expect(outer.hasAttribute("open")).toBe(false);
    expect(container.textContent).not.toMatch(/private|secret|123456|37/);
    expect(tags(outer, "DL")).toHaveLength(0);
    await disclose(outer);
    const raw = tags(outer, "DETAILS")[0];
    expect(raw.hasAttribute("open")).toBe(false);
    expect(raw.textContent).toContain(th ? "ดูข้อมูลดิบ" : "View raw data");
    expect(tags(outer, "DT").map(el => el.textContent)).toEqual(th
      ? ["เวลาที่บันทึก (กรุงเทพฯ)", "งานที่ไม่มีความคืบหน้า", "งานที่ติดขัด", "รายการรออนุมัตินาน", "งานระบบที่ล่าช้าหรือล้มเหลว", "จำนวนครั้งที่เอเจนต์ทำงาน (30 วัน)", "ครั้งที่เอเจนต์ทำงานล้มเหลว (30 วัน)"]
      : ["Recorded (Bangkok)", "Stale work", "Blocked work", "Overdue approvals", "Delayed or failed jobs", "Agent runs (30 days)", "Failed agent runs (30 days)"]);
    expect(tags(outer, "DD").map(el => el.textContent)).toEqual([expect.stringContaining("15:15"), "37", "0", "9", "24", "42", "2"]);
    expect(container.textContent).not.toMatch(/private|secret|123456|unexpected/);
    expect(tags(container, "A")).toHaveLength(0);
    await disclose(raw);
    expect(tags(raw, "PRE")[0].textContent).toBe(JSON.stringify(report, null, 2));
    await disclose(outer, false);
    expect(outer.textContent).not.toMatch(/private|37/);
    await disclose(outer);
    expect(tags(outer, "PRE")).toHaveLength(0);
    expect(fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([[endpoint, "GET"]]);
  });

  it("presents only the known fixture values as reported information", async () => {
    const { get } = await mount(indicators);
    const outer = get("raw-diagnostics");
    await disclose(outer);
    expect(elements(outer).find(el => el.getAttribute("role") === "status")?.textContent)
      .toContain(th ? "ข้อมูลตามรายงานเท่านั้น" : "Reported values only");
    expect(tags(outer, "DT").map(el => el.textContent)).toEqual(th
      ? ["การเข้ารหัส SQLite", "การแลกเปลี่ยนกุญแจ TLS", "การแยกโปรเซส"]
      : ["SQLite encryption", "TLS key exchange", "Process isolation"]);
    expect(tags(outer, "DD").map(el => el.textContent)).toEqual([th ? "ปกติ" : "Healthy", indicators.pqtls, th ? "ทำงานอยู่" : "Active"]);
  });

  it("keeps real zeroes in mixed data without guessing from lists or printing untrusted values", async () => {
    const { get } = await mount({
      observed_at: "2026-11-21T08:15:00Z private",
      sections: { stale: { items: [1, 2] }, blocked: { count: -1 }, approval: { count: "9" }, extra: { count: 4 } },
      jobs: null, agent: { runs: 0, failures: 1.5 }, sqlite_aead: "private", osjail: "active", pqtls: "/private",
    });
    const outer = get("raw-diagnostics");
    await disclose(outer);
    expect(tags(outer, "DD").map(el => el.textContent)).toEqual(["0", th ? "ทำงานอยู่" : "Active"]);
    expect(outer.textContent).not.toMatch(/private|30/);
  });

  it.each([{ data: { unknown: "private" } }, { data: ["private"] }, { data: { jobs: { count: 1e25 } } }])(
    "keeps unsupported data behind the raw disclosure %#", async ({ data }) => {
      const { get } = await mount(data);
      const outer = get("raw-diagnostics");
      await disclose(outer);
      expect(tags(outer, "DD")).toHaveLength(0);
      expect(elements(outer).find(el => el.getAttribute("role") === "status")?.textContent)
        .toContain(th ? "ไม่มีข้อมูลสำหรับสรุป" : "No summary available");
      expect(outer.textContent).not.toContain("private");
    },
  );

  it.each([{ data: null }, { data: undefined }, { data: [] }])("preserves the empty state for missing reports %#", async ({ data }) => {
    const { get, find } = await mount(data);
    expect(get("empty-state")).toBeTruthy();
    expect(find("raw-diagnostics")).toBeNull();
  });

  it("leaves failed requests in the existing alert without disclosing data", async () => {
    const { get, find, container } = await mount(report, 403);
    expect(get("error-state").getAttribute("role")).toBe("alert");
    expect(find("raw-diagnostics")).toBeNull();
    expect(container.textContent).not.toContain("private");
  });

  it("keeps diagnostics out of non-admin settings even when a report was returned", async () => {
    const { get, find, container } = await mountAiPage(
      <AuthContext.Provider value={{
        status: "authenticated", ready: true, session: { authenticated: true, role: "technology_ops" },
        signOut: async () => {}, landing: false, clearLanding: () => {},
      }}>
        <SharedDomainPage routeKey="settings" endpoint={endpoint} columns={[]} />
      </AuthContext.Provider>,
      () => json({ data: report }), language,
    );
    expect(get("empty-state")).toBeTruthy();
    expect(find("raw-diagnostics")).toBeNull();
    expect(container.textContent).not.toMatch(/private|secret|37/);
  });

  it("keeps other admin RPC pages on the original single raw disclosure", async () => {
    const { get } = await mountAiPage(
      <SharedDomainPage routeKey="vendors" endpoint="/api/v2/finance/vendors" columns={[]} />,
      () => json({ data: report }), language,
    );
    const outer = get("raw-diagnostics");
    expect(outer.hasAttribute("open")).toBe(false);
    expect(tags(outer, "DETAILS")).toHaveLength(0);
    expect(tags(outer, "DL")).toHaveLength(0);
    expect(tags(outer, "PRE")[0].textContent).toBe(JSON.stringify(report, null, 2));
  });
});
