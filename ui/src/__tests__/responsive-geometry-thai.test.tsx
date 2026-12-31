import { readdirSync, readFileSync } from "node:fs";
import { resolve, sep } from "node:path";
import { expect, it } from "vitest";
import { contrastRatio } from "../components/ai/dataFactoryGraphModel";

const src = resolve(__dirname, "..");
const sheets: Record<string, string> = Object.fromEntries(
  readdirSync(src, { recursive: true, encoding: "utf8" })
    .filter(file => file.endsWith(".css"))
    .map(file => [file.split(sep).join("/"), readFileSync(resolve(src, file), "utf8").replace(/\/\*[\s\S]*?\*\//g, "")] as const),
);
const chat = sheets["styles/chat-first-2d.css"];
const theme = sheets["styles/oled-executive.css"];
const knowledge = sheets["styles/ai-knowledge.css"];

function declarations(css: string, target: RegExp) {
  return Array.from(css.matchAll(/([^{};]+)\{([^{}]*)\}/g))
    .filter(([, selectors]) => target.test(selectors.trim()))
    .map(([, , body]) => body)
    .join(";");
}

it("checks every source stylesheet for grids wider than their container", () => {
  expect(Object.keys(sheets).length).toBeGreaterThanOrEqual(17);
  const fixed = /repeat\(\s*auto-(?:fit|fill)\s*,\s*minmax\(\s*\d+(?:\.\d+)?px/gi;
  expect(Object.entries(sheets).flatMap(([file, css]) =>
    Array.from(css.matchAll(fixed), match => file + " " + match[0]),
  )).toEqual([]);
});

it("keeps hover selectors inside hover-capable media queries on touch devices", () => {
  for (const [file, css] of Object.entries(sheets)) {
    const stack: boolean[] = [];
    for (const [, header, brace] of css.matchAll(/([^{};]*)([{}])/g)) {
      if (brace === "}") {
        stack.pop();
        continue;
      }
      const media = /^\s*@media\b/i.test(header);
      if (!media && /:hover\b/i.test(header)) {
        expect(stack.includes(true), file + " " + header.trim()).toBe(true);
      }
      stack.push(media && header.split(",").every(query =>
        !/^\s*not\b/i.test(query) && /\(\s*hover\s*:\s*hover\s*\)/i.test(query),
      ));
    }
  }
});

it("keeps the chat scrollbar at the viewport edge", () => {
  const messages = declarations(chat, /\.cl-ai-messages\s*(?:,|$)/);
  expect(messages).toMatch(/(?:^|;)\s*width:\s*100%\s*;/);
  // The initial max-width is none. Check every explicit override, including desktop rules.
  for (const [, value] of messages.matchAll(/(?:^|;)\s*max-width\s*:\s*([^;]+)/gi)) {
    expect(value.trim()).toBe("none");
  }
});

it("scrolls the rail navigation without clipping the inline account menu", () => {
  for (const css of [chat, theme]) {
    const rail = declarations(css, /\.cl-rail(?:\[data-custom-tabs\])?\s*(?:,|$)/);
    expect(rail).not.toMatch(/overflow-y\s*:\s*auto\b/i);
  }
  expect(declarations(chat, /\.cl-rail-nav$/)).toMatch(/overflow-y\s*:\s*auto\b/);
});

it("contains Knowledge rail content and leaves room for Thai heading marks", () => {
  const item = declarations(knowledge, /^\.ak-rail-item$/);
  expect(item).toMatch(/grid-template-columns:\s*minmax\(0,\s*1fr\)/);
  expect(item).toMatch(/overflow:\s*hidden\b/);
  const headings = declarations(knowledge, /^\.ak-page :is\(h1, h2, h3, strong\)$/);
  expect(Number(headings.match(/line-height:\s*([\d.]+)\s*;/)?.[1])).toBeGreaterThanOrEqual(1.45);
});

it.each([
  [/^:root$/, "#171719", "#ffffff"],
  [/^:root\[data-theme="dark"\]$/, "#f5f5f7", "#111111"],
  [/^:root:not\(\[data-theme="light"\]\)$/, "#f5f5f7", "#111111"],
] as const)("sets neutral, high-contrast button and focus tokens for %s", (selector, fill, ink) => {
  const tokens = Object.fromEntries(
    Array.from(declarations(theme, selector).matchAll(/(--[\w-]+)\s*:\s*([^;]+)/g),
      ([, key, value]) => [key, value.trim()]),
  );
  expect(tokens["--border"]).toMatch(/^rgba\(\s*(?:0,\s*0,\s*0|255,\s*255,\s*255),/);
  expect(tokens["--ring"]).toBe(fill);
  expect(tokens["--primary"]).toBe(fill);
  expect(tokens["--primary-ink"]).toBe(ink);
  expect(contrastRatio(tokens["--primary"], tokens["--primary-ink"])).toBeGreaterThanOrEqual(4.5);
});
