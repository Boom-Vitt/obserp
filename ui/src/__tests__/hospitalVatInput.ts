import { byTestId, FakeElement, type FakeNode, fire } from "./fakeDom";

// Exercise the editable revenue rows and normal submit path, leaving input VAT untouched.
export async function submitVatBoundary(view: FakeNode, bps: 8999 | 9000 = 8999) {
  let form: FakeNode | null = byTestId(view, "vat-calculate");
  while (form && !(form instanceof FakeElement && form.tagName === "FORM")) form = form.parentNode;
  if (!(form instanceof FakeElement)) throw new Error("Missing VAT form");
  const queue = [...form.childNodes];
  while (queue.length) {
    const node = queue.pop()!;
    queue.push(...node.childNodes);
    if (!(node instanceof FakeElement) || node.tagName !== "INPUT") continue;
    const label = node.getAttribute("aria-labelledby");
    if (!label?.startsWith("hx-vat-")) continue;
    const units = label === "hx-vat-MEDICAL" ? bps : label === "hx-vat-COSMETIC" ? 10000 - bps : 0;
    await fire(node, "onChange", { target: { value: String(units * 100000) } });
  }
  await fire(form, "onSubmit", { preventDefault() {} });
}
