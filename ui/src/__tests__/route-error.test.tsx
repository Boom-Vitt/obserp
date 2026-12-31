import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it, vi } from "vitest";
import { RouteError, reloadForMissingPageScript } from "../components/RouteError";

afterEach(() => vi.unstubAllGlobals());

const render = (error: unknown) => renderToStaticMarkup(<RouteError error={error} reset={() => {}} />);
const gone = () => new TypeError("Importing a module script failed.");

it("a missing page script reloads the window once, and a second miss shows the Thai screen", () => {
  const store = new Map<string, string>();
  vi.stubGlobal("sessionStorage", {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => void store.set(key, value),
  });

  // Nothing on screen while the effect decides; rendering alone spends no reload.
  expect(render(gone())).toBe("");
  expect(store.size).toBe(0);

  // The effect's decision: the first miss reloads; a second miss within a minute (the reload did not help)
  // shows the screen; a later update in the same window gets its own reload.
  const now = Date.now();
  expect(reloadForMissingPageScript(gone(), now)).toBe(true);
  expect(reloadForMissingPageScript(gone(), now + 1_000)).toBe(false);
  expect(reloadForMissingPageScript(gone(), now + 61_000)).toBe(true);
  expect(reloadForMissingPageScript(new Error("boom"), now + 200_000)).toBe(false);

  // The screen: Thai, one reload button, no technical text.
  const screen = render(new Error("boom"));
  expect(screen).toContain("หน้านี้เปิดไม่สำเร็จ");
  expect(screen.match(/<button/g)).toHaveLength(1);
  expect(screen).not.toMatch(/Something went wrong|boom/);

  // Without session storage it never reloads, so it cannot loop.
  vi.stubGlobal("sessionStorage", undefined);
  expect(reloadForMissingPageScript(gone(), now + 400_000)).toBe(false);
});

it("an English session gets the screen in English", () => {
  vi.stubGlobal("window", { localStorage: { getItem: (key: string) => (key === "obserp:locale" ? "en" : null) } });
  const screen = render(new Error("boom"));
  expect(screen).toContain("This page did not open");
  expect(screen).toContain("Reload page");
  expect(screen.match(/<button/g)).toHaveLength(1);
  expect(screen).not.toMatch(/หน้านี้|Something went wrong|boom/);
});
