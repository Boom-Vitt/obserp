import { expect, it, vi } from "vitest";
import { fitFigure } from "../lib/fitFigure";

it("refits changed values, font loads and wider cards without rewriting amounts", () => {
  const fonts = new EventTarget();
  let resize!: () => void, change!: () => void;
  let natural = 200;
  const node = {
    clientWidth: 151, style: { fontSize: "" }, textContent: "-฿123,456.78",
    setAttribute: vi.fn(), removeAttribute: vi.fn(), toggleAttribute: vi.fn(),
    closest: () => null, querySelector: () => null,
    getBoundingClientRect: () => ({ width: node.clientWidth }),
  };
  vi.stubGlobal("document", { fonts, createRange: () => ({
    selectNodeContents: vi.fn(), getBoundingClientRect: () => ({ width: natural }),
  }) });
  vi.stubGlobal("getComputedStyle", () => ({ fontSize: "24px" }));
  vi.stubGlobal("ResizeObserver", class { constructor(fn: () => void) { resize = fn; } observe() {} disconnect() {} });
  vi.stubGlobal("MutationObserver", class { constructor(fn: () => void) { change = fn; } observe() {} disconnect() {} });
  vi.stubGlobal("requestAnimationFrame", (fn: () => void) => fn());
  vi.stubGlobal("cancelAnimationFrame", vi.fn());
  try {
    const cleanup = fitFigure(node as unknown as HTMLElement);
    expect(node.style.fontSize).toBe("18px");
    expect(node.textContent).toBe("-฿123,456.78");
    natural = 300;
    change();
    expect(node.style.fontSize).toBe("14px");
    expect(node.toggleAttribute).toHaveBeenCalledWith("data-wide-figure", true);
    node.clientWidth = 401;
    resize();
    expect(node.style.fontSize).toBe("");
    natural = 480;
    fonts.dispatchEvent(new Event("loadingdone"));
    expect(node.style.fontSize).toBe("20px");
    cleanup?.();
    fonts.dispatchEvent(new Event("loadingdone"));
    expect(node.style.fontSize).toBe("");
  } finally {
    vi.unstubAllGlobals();
  }
});
