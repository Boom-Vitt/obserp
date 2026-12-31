import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import { readStoredPreference, resolveThemePreference, THEME_STORAGE_KEY } from "../lib/theme";

function stubWindow(stored: string | null) {
  const store = new Map<string, string>(stored === null ? [] : [[THEME_STORAGE_KEY, stored]]);
  vi.stubGlobal("window", {
    localStorage: { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => store.set(k, v) },
  });
}

describe("native shell theme default", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("starts the iOS/Android shell in the dark Lantern Ledger theme on a light-mode phone", () => {
    stubWindow(null);
    expect(resolveThemePreference(readStoredPreference(), false, true)).toBe("dark");
    // Installs before this change stored "system" without the user choosing it.
    stubWindow("system");
    expect(resolveThemePreference(readStoredPreference(), false, true)).toBe("dark");
  });

  it("keeps an explicit light choice in the shell", () => {
    stubWindow("light");
    expect(resolveThemePreference(readStoredPreference(), false, true)).toBe("light");
    expect(resolveThemePreference(readStoredPreference(), true, true)).toBe("light");
  });

  it("leaves desktop and browsers following the system", () => {
    stubWindow(null);
    expect(resolveThemePreference(readStoredPreference(), false)).toBe("light");
    expect(resolveThemePreference(readStoredPreference(), true)).toBe("dark");
  });
});

describe("dark Lantern Ledger tokens", () => {
  const css = readFileSync(new URL("../styles/cream-ledger.css", import.meta.url), "utf8");
  const block = css.slice(css.indexOf('[data-theme="dark"] {'), css.indexOf("}", css.indexOf('[data-theme="dark"] {')));
  const token = (name: string) => block.match(new RegExp(`${name}:\\s*(#[0-9a-f]{6})`))?.[1] ?? "";
  const luminance = (hex: string) => {
    const [r, g, b] = [1, 3, 5].map((i) => {
      const c = parseInt(hex.slice(i, i + 2), 16) / 255;
      return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const contrast = (a: string, b: string) => {
    const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
    return (hi + 0.05) / (lo + 0.05);
  };

  it("matches the mockup palette", () => {
    expect([token("--stage"), token("--card"), token("--card-alt"), token("--ink"), token("--muted-ink"), token("--ok")]).toEqual([
      "#0b1222", "#131b2d", "#18223a", "#f4efe4", "#aab4c8", "#4ade80",
    ]);
  });

  it("keeps text at WCAG AA (4.5:1) on every dark surface", () => {
    for (const bg of ["--stage", "--card", "--card-alt"]) {
      for (const fg of ["--ink", "--muted-ink", "--primary", "--ok", "--warn"]) {
        expect(contrast(token(fg), token(bg)), `${fg} on ${bg}`).toBeGreaterThanOrEqual(4.5);
      }
    }
  });
});
