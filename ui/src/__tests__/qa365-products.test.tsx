import { act, useState, type ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext, useAuthSession } from "../components/AuthGate";
import { VendorsPage } from "../routes/finance";
import { ProductsPage } from "../routes/ops";
import { fire, settle, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));

const endpoint = "/api/v2/ops/products";
const product = { id: "00000000-0000-4000-8000-000000000001", sku: "AB", name: "Sample", unit: "piece", unit_price_baht: "1250.50", internal: "private" };
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.nodeName === tag);
const texts = (root: FakeNode, tag: string) => tags(root, tag).map(el => el.textContent);
const fields = ["sku", "name", "unit", "unit_price_baht"] as const;
type Field = typeof fields[number];

const memberSession = { authenticated: true, role: "member", permissions: ["products:access", "products:delete"] };

function Member() {
  const auth = useAuthSession();
  return <AuthContext.Provider value={{ ...auth, session: memberSession }}><ProductsPage /></AuthContext.Provider>;
}

function delayedSave() {
  let resolve!: (response: Response) => void;
  const pending = new Promise<Response>(done => { resolve = done; });
  return { pending, resolve };
}

// The fake DOM leaves focus on disabled controls. Model the browser dropping it.
function blurIfDisabled(control: FakeElement) {
  const doc = control.ownerDocument;
  if (doc?.activeElement === control && control.hasAttribute("disabled")) doc.body.focus();
}

async function mount(locale = "en", post = async () => json({ item: product }), page = <ProductsPage />) {
  const ui = await mountAiPage(
    page,
    (url, init) => init?.method === "POST" ? post() : json({ items: url === endpoint ? [product] : [] }),
    () => localStorage.setItem("obserp:locale", locale),
  );
  const { container, fetcher } = ui;
  const form = tags(container, "FORM")[0];
  const input = (name: Field) => tags(container, "INPUT").find(el => (el as FakeElement & { name: string }).name === name)!;
  const values = () => fields.map(name => (input(name) as FakeElement & { value: string }).value);
  const change = (name: Field, value: string) => fire(input(name), "onChange", { target: { value } });
  const submitEvent = { preventDefault() {}, currentTarget: { elements: { namedItem: input } } };
  const submit = () => fire(form, "onSubmit", submitEvent);
  const posts = () => fetcher.mock.calls.filter(([, init]) => init?.method === "POST")
    .map(([url, init]) => [url, JSON.parse(String(init?.body))]);
  const description = (name: Field) => (input(name).getAttribute("aria-describedby") ?? "").split(" ")
    .map(id => elements(form).find(el => el.getAttribute("id") === id)?.textContent).join(" ");
  return { ...ui, form, input, values, change, submit, submitEvent, posts, description };
}

describe("QA365 products", () => {
  describe.each(["th", "en"])("%s", locale => {
    const th = locale === "th";
    it("keeps localized labels, requirements and blank defaults visible while typing", async () => {
      const { form, change, input, description } = await mount(locale);
      await change("unit", "box");
      const labels = fields.map(name => tags(form, "LABEL").find(label => label.getAttribute("for") === input(name).getAttribute("id"))?.textContent);
      const expected = th ? [/รหัส.*SKU/, /ชื่อสินค้า/, /หน่วย/, /ราคาต่อหน่วย.*บาท/] : [/SKU/, /Product.*name/, /Unit/, /Unit price.*baht/];
      expect(labels).toEqual(expected.map(re => expect.stringMatching(re)));
      expect(fields.filter(name => input(name).hasAttribute("required"))).toEqual(["name"]);
      expect(description("name")).toMatch(th ? /จำเป็น.*200/ : /Required.*200/);
      expect(description("sku")).toMatch(th ? /ไม่บังคับ.*80/ : /Optional.*80/);
      expect(description("unit")).toMatch(th ? /ชิ้น.*40/ : /piece.*40/);
      expect(description("unit_price_baht")).toMatch(/0\.00/);
    });

    it("links a blank submission to the name, focuses it and clears the error on correction", async () => {
      const { input, form, submit, change, posts, description } = await mount(locale);
      await submit();
      expect(posts()).toEqual([]);
      expect(form.textContent).not.toMatch(/บันทึกข้อมูลไม่สำเร็จ|Failed to save/);
      expect(input("name").getAttribute("aria-invalid")).toBe("true");
      expect(description("name")).toMatch(th ? /กรุณาระบุชื่อสินค้า/ : /Enter a product/);
      expect(form.ownerDocument?.activeElement === input("name")).toBe(true);
      await change("name", "Sample");
      expect(input("name").getAttribute("aria-invalid")).not.toBe("true");
      expect(form.textContent).not.toMatch(/กรุณาระบุชื่อสินค้า|Enter a product/);
      await submit();
      expect(posts()).toEqual([[endpoint, { sku: "", name: "Sample", unit: "", unit_price_satang: 0 }]]);
    });

    it("keeps the corrected field focused through a delayed save", async () => {
      const { pending, resolve } = delayedSave();
      const { form, input, change, submit, values, posts } = await mount(locale, () => pending);
      await submit();
      await change("name", "Sample");
      expect(form.ownerDocument?.activeElement === input("name")).toBe(true);
      await submit();
      blurIfDisabled(input("name"));
      expect(form.ownerDocument?.activeElement === input("name")).toBe(true);
      const button = tags(form, "BUTTON")[0];
      expect(button.textContent).toBe(th ? "กำลังบันทึก…" : "Saving…");
      for (const name of fields) await change(name, "ignored");
      expect(values()).toEqual(["", "Sample", "", ""]);
      resolve(json({ item: product }, 201));
      await settle();
      expect(form.ownerDocument?.activeElement === input("name")).toBe(true);
      expect(values()).toEqual(["", "", "", ""]);
      expect(button.textContent).toBe(th ? "เพิ่มสินค้า" : "New Product");
      expect(posts()).toHaveLength(1);
    });

    it("shows a failed archive read as a localized load error until retry succeeds", async () => {
      const { click, get, find, container, fetcher, posts } = await mount(locale);
      fetcher.mockResolvedValueOnce(json({ error: "private" }, 500));
      await click("show-archived");
      expect(fetcher.mock.calls.at(-1)?.[0]).toBe(endpoint + "?archived=1");
      const error = get("error-state");
      expect(error.getAttribute("role")).toBe("alert");
      expect(error.textContent).toContain(th ? "โหลดข้อมูลไม่สำเร็จ" : "Failed to load workspace data");
      expect(container.textContent).not.toContain("private");
      expect(find("empty-state")).toBeNull();
      expect(tags(container, "FORM")).toHaveLength(0);
      const retry = tags(error, "BUTTON")[0];
      expect(retry.textContent).toBe(th ? "ลองใหม่" : "Retry");
      await click(retry);
      expect(fetcher.mock.calls.at(-1)?.[0]).toBe(endpoint + "?archived=1");
      expect(find("error-state")).toBeNull();
      expect(get("empty-state").textContent).toMatch(th ? /ยังไม่มีสินค้าที่เก็บเข้าคลัง/ : /No archived products/);
      expect(posts()).toEqual([]);
    });

    it("identifies the empty archive and returns to the active list without losing the draft", async () => {
      const { change, click, get, find, container, fetcher, values, posts } = await mount(locale);
      await change("name", "Unsaved");
      await click("show-archived");
      expect(fetcher.mock.calls.at(-1)?.[0]).toBe(endpoint + "?archived=1");
      expect(get("show-archived").getAttribute("aria-pressed")).toBe("true");
      expect(container.textContent).not.toMatch(/สร้างรายการแรก|Create your first|Restore|กู้คืน/);
      expect(texts(container, "H1")).toEqual([th ? "สินค้าที่เก็บเข้าคลัง" : "Archived products"]);
      expect(get("empty-state").textContent).toMatch(th ? /ยังไม่มีสินค้าที่เก็บเข้าคลัง/ : /No archived products/);
      expect(tags(container, "FORM")).toHaveLength(0);
      expect(find("row-more")).toBeNull();
      await click("show-archived");
      expect(values()[1]).toBe("Unsaved");
      expect(posts()).toEqual([]);
    });

    it("keeps stacked labels and opens named read-only details without create or admin actions for a member", async () => {
      const { container, get, find, posts } = await mount(locale, undefined, <Member />);
      expect(tags(container, "FORM")).toHaveLength(0);
      expect(find("row-more")).toBeNull();
      const headers = texts(container, "TH");
      expect(headers.at(-1)).toBe(th ? "ราคาต่อหน่วย (บาท)" : "Unit price (baht)");
      expect(tags(container, "TD").map(el => el.getAttribute("data-label"))).toEqual(headers);
      await fire(tags(container, "TR")[1], "onClick", { target: { closest: () => null } });
      const dialog = get("record-view");
      const heading = th ? "รายละเอียดสินค้า" : "Product details";
      expect(texts(dialog, "H2")).toEqual([heading]);
      expect(dialog.getAttribute("aria-label")).toBe(heading);
      expect(texts(dialog, "DT")).toEqual(headers);
      expect(texts(dialog, "DD")).toEqual(["AB", "Sample", th ? "ชิ้น" : "Piece", "฿1,250.50"]);
      expect(tags(dialog, "BUTTON")).toHaveLength(1);
      expect(tags(dialog, "INPUT")).toHaveLength(0);
      expect(dialog.textContent).not.toContain("private");
      expect(posts()).toEqual([]);
    });
  });

  it("removes the old submit error while correcting the name", async () => {
    const { form, change, submit } = await mount();
    await submit();
    const alerts = () => elements(form).filter(el => el.getAttribute("role") === "alert").map(el => el.textContent);
    expect(alerts()).toHaveLength(1);
    await change("name", "Sample");
    expect(alerts()).toHaveLength(0);
  });

  it("identifies an archived list with rows and offers no archive or create action there", async () => {
    const { client, click, find, container, posts } = await mount();
    client.setQueryData(["module", endpoint, "archived"], { items: [product] });
    await click("show-archived");
    expect(texts(container, "H1")).toEqual(["Archived products"]);
    expect(texts(container, "TD")).toContain("Sample");
    expect(find("row-more")).toBeNull();
    expect(tags(container, "FORM")).toHaveLength(0);
    expect(posts()).toEqual([]);
  });

  it("bounds desktop scrolling with a sticky header, retaining the stacked table", async () => {
    const { container } = await mount();
    const table = tags(container, "TABLE")[0];
    expect(table.getAttribute("class")).toContain("cl-table-stack");
    expect((table.parentNode as FakeElement).getAttribute("class")).toContain("sm:max-h-[60dvh]");
    expect(tags(table, "THEAD")[0].getAttribute("class")).toContain("sm:sticky");
  });

  it("checks trimmed Unicode code points for all text fields and advances focus as errors are fixed", async () => {
    const { form, input, change, description, submit, posts } = await mount();
    const limits = { sku: 80, name: 200, unit: 40 };
    const names = ["sku", "name", "unit"] as const;
    for (const field of names) await change(field, "𐐀".repeat(limits[field] + 1));
    for (const field of names) {
      await submit();
      expect(posts()).toEqual([]);
      expect(form.ownerDocument?.activeElement === input(field)).toBe(true);
      expect(input(field).getAttribute("aria-invalid")).toBe("true");
      expect(description(field)).toContain(String(limits[field]));
      await change(field, " \u0085" + "𐐀".repeat(limits[field]) + "\u3000");
      expect(input(field).getAttribute("aria-invalid")).not.toBe("true");
    }
    await submit();
    expect(posts()).toHaveLength(1);
  });

  it("rejects embedded controls and a whitespace-only required name", async () => {
    const { change, submit, posts, input } = await mount();
    await change("sku", "A\u0001B");
    await change("name", " \u0085\u3000");
    await change("unit", "A\u007fB");
    await submit();
    expect(posts()).toEqual([]);
    for (const field of ["sku", "name", "unit"] as const) expect(input(field).getAttribute("aria-invalid")).toBe("true");
    await change("name", "A\tB");
    expect(input("name").getAttribute("aria-invalid")).toBe("true");
  });

  it("rejects misplaced separators, signs, precision and unsafe satang before any POST", async () => {
    const { input, change, submit, posts, description } = await mount();
    await change("name", "Sample");
    for (const price of [
      "1,25", "1,,000", "1,0000", "1,0,000", ",1", "1,", "1 2", "12.3,4", "1฿2", "฿฿1",
      "-0", "-1", "+1", "1e3", "1.", "1.005", "90,071,992,547,409.92", "99999999999999999999",
    ]) {
      await change("unit_price_baht", price);
      await submit();
      expect(posts(), price).toEqual([]);
      expect(input("unit_price_baht").getAttribute("aria-invalid"), price).toBe("true");
      expect(description("unit_price_baht")).toContain("1,250.50");
    }
    await change("unit_price_baht", "฿90,071,992,547,409.91");
    expect(input("unit_price_baht").getAttribute("aria-invalid")).not.toBe("true");
    await submit();
    expect(posts()).toEqual([[endpoint, { name: "Sample", unit: "", sku: "", unit_price_satang: Number.MAX_SAFE_INTEGER }]]);
  });

  it("keeps the pending draft locked until a late success in the archive", async () => {
    const { pending, resolve } = delayedSave();
    const { click, change, submit, posts, values, get, container } = await mount("th", () => pending);
    await change("name", "Sample");
    await change("unit", "mL");
    await submit();
    await change("unit", "ignored");
    expect(values()).toEqual(["", "Sample", "mL", ""]);
    const archive = get("show-archived");
    archive.focus();
    await click("show-archived");
    resolve(json({ item: product }, 201));
    await settle();
    expect(tags(container, "FORM")).toHaveLength(0);
    expect(container.ownerDocument?.activeElement === archive).toBe(true);
    await click("show-archived");
    expect(values()).toEqual(["", "", "", ""]);
    expect(posts()).toEqual([[endpoint, { sku: "", name: "Sample", unit: "mL", unit_price_satang: 0 }]]);
  });

  it.each(["permission loss", "unmount"])("leaves focus outside the form after %s during save", async reason => {
    function Page() {
      const auth = useAuthSession();
      const [left, setLeft] = useState(false);
      return <>
        <button data-testid="leave" onClick={() => setLeft(true)}>Leave</button>
        <AuthContext.Provider value={left ? { ...auth, session: memberSession } : auth}>
          {left && reason === "unmount" ? null : <ProductsPage />}
        </AuthContext.Provider>
      </>;
    }
    const { pending, resolve } = delayedSave();
    const { get, click, change, submit, input, container, posts } = await mount("en", () => pending, <Page />);
    await change("name", "Sample");
    input("name").focus();
    await submit();
    const leave = get("leave");
    leave.focus();
    await click(leave);
    expect(tags(container, "FORM")).toHaveLength(0);
    expect(tags(container, "H1")).toHaveLength(reason === "unmount" ? 0 : 1);
    resolve(json({ item: product }, 201));
    await settle();
    expect(container.ownerDocument?.activeElement === leave).toBe(true);
    expect(tags(container, "FORM")).toHaveLength(0);
    expect(posts()).toHaveLength(1);
  });

  it("keeps the vendors heading and form when switching its shared list to archived", async () => {
    const { click, container, fetcher, posts } = await mount("en", undefined, <VendorsPage />);
    await click("show-archived");
    expect(fetcher.mock.calls.at(-1)?.[0]).toBe("/api/v2/finance/vendors?archived=1");
    expect(texts(container, "H1")).toEqual(["Vendors"]);
    expect(tags(container, "FORM")).toHaveLength(1);
    expect(container.textContent).not.toContain("No archived products");
    expect(posts()).toEqual([]);
  });

  it("sends an exact grouped price, preserves a custom unit and resets all four fields on success", async () => {
    const { change, submit, posts, values, fetcher } = await mount();
    await change("sku", "AB");
    await change("name", "Sample");
    await change("unit", "กล่อง XL");
    await change("unit_price_baht", "1,250.50");
    await submit();
    expect(posts()).toEqual([[endpoint, { sku: "AB", name: "Sample", unit: "กล่อง XL", unit_price_satang: 125050 }]]);
    expect(values()).toEqual(["", "", "", ""]);
    expect(fetcher.mock.calls.filter(([, init]) => !init?.method)).toHaveLength(2);
  });

  it("locks a pending save, retains a refused draft, dismisses stale feedback and retries once", async () => {
    const { pending, resolve } = delayedSave();
    const retry = delayedSave();
    const post = vi.fn(() => retry.pending).mockReturnValueOnce(pending);
    const { change, submit, submitEvent, posts, form, input, values } = await mount("en", post);
    await change("sku", "AB");
    await change("name", "Sample");
    await change("unit", "Box");
    await change("unit_price_baht", "0.5");
    const button = tags(form, "BUTTON")[0];
    button.focus();
    // Dispatch twice before React can render the pending state.
    const key = Object.keys(form).find(k => k.startsWith("__reactProps$"))!;
    const { onSubmit } = (form as unknown as Record<string, { onSubmit: (event: unknown) => void }>)[key];
    await act(async () => { onSubmit(submitEvent); onSubmit(submitEvent); });
    await settle();
    expect(posts()).toHaveLength(1);
    blurIfDisabled(button);
    expect(form.ownerDocument?.activeElement === button).toBe(true);
    for (const name of fields) {
      expect(input(name).hasAttribute("disabled")).toBe(false);
      expect(input(name).hasAttribute("readOnly")).toBe(true);
    }
    expect(button.hasAttribute("disabled")).toBe(false);
    expect(button.getAttribute("aria-disabled")).toBe("true");
    expect(button.getAttribute("aria-busy")).toBe("true");
    await submit();
    expect(posts()).toHaveLength(1);
    resolve(json({ error: "private" }, 403));
    await settle();
    expect(form.ownerDocument?.activeElement === button).toBe(true);
    expect(button.getAttribute("aria-disabled")).not.toBe("true");
    expect(button.getAttribute("aria-busy")).not.toBe("true");
    expect(fields.some(name => input(name).hasAttribute("readOnly"))).toBe(false);
    expect(values()).toEqual(["AB", "Sample", "Box", "0.5"]);
    expect(form.textContent).toContain("Not saved");
    expect(form.textContent).not.toContain("private");
    await change("unit", "Bag");
    expect(form.textContent).not.toContain("Not saved");
    await submit();
    expect(posts()).toHaveLength(2);
    expect(posts()[1]).toEqual([endpoint, { sku: "AB", name: "Sample", unit: "Bag", unit_price_satang: 50 }]);
    input("sku").focus();
    retry.resolve(json({ item: product }));
    await settle();
    expect(form.ownerDocument?.activeElement === input("sku")).toBe(true);
    expect(values()).toEqual(["", "", "", ""]);
  });

  it("keeps the owner archive action behind explicit confirmation", async () => {
    const { click, get, posts } = await mount();
    await click("row-more");
    await click("row-archive");
    expect(get("archive-confirm").textContent).toContain("AB Sample");
    expect(posts()).toEqual([]);
    await click("archive-confirm-button");
    expect(posts()).toEqual([[endpoint + "/archive", { id: product.id }]]);
  });
});
