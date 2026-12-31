// An install replaces the build while an app window stays open: the window keeps drawing the old pages and gives
// no sign. The daemon serves index.html uncached, naming the build's scripts and styles by content hash, so a name
// this window never loaded means a new build.
const ASSET = /\/assets\/[^"'\s>]+/g;
const RELOADED_FOR = "obserp:new-build-reload";
const CHECK_COOLDOWN_MS = 30_000;
const edited = new Set<EventTarget>();
const holds = new Set<object>();
let writes: { isMutating(): number } | null = null;

/** Holds the reload while work it would lose is under way, such as a recording; call the result to release it. */
export function holdReload(): () => void {
  const hold = {};
  holds.add(hold);
  return () => void holds.delete(hold);
}

/** The page's query cache: an upload or save it still has in flight holds the reload. */
export function watchWrites(cache: { isMutating(): number }) {
  writes = cache;
}

/** Input listener: remembers each field the user typed into. */
export function noteInput(event: Event) {
  if (event.target) edited.add(event.target);
}

/** True while a field the user typed into is still on screen and not empty. */
function hasUnsavedInput(): boolean {
  for (const target of edited) {
    const field = target as unknown as { isConnected?: boolean; value?: unknown; textContent?: string | null };
    if (!field.isConnected) edited.delete(target);
    else if (String(field.value ?? field.textContent ?? "").trim()) return true;
  }
  return false;
}

/** True while the member is in a text field of the focused window, even one still empty. */
const isTyping = () =>
  Boolean(document.hasFocus?.()) && Boolean(document.activeElement?.matches?.("input, textarea, select, [contenteditable]"));

const reloadHeld = () => holds.size > 0 || (writes?.isMutating() ?? 0) > 0 || hasUnsavedInput() || isTyping();

/** Reloads the window, once per build, when the served build is not the one it runs and nothing would be lost:
 * no typed input on screen, no field being typed in, no hold (a recording, draft or attachment), no upload or
 * save in flight. */
export async function checkServedBuild(reload = () => window.location.reload()): Promise<void> {
  if (reloadHeld()) return;
  const response = await fetch("/", { cache: "no-store" });
  if (!response.ok) return;
  const served = (await response.text()).match(ASSET) ?? [];
  const loaded = document.head.innerHTML;
  const unseen = served.filter((name) => !loaded.includes(name)).join(" ");
  if (!unseen || reloadHeld()) return;
  try {
    // A page this window can never match (a proxy that rewrites it) reloads once, not in a loop.
    if (sessionStorage.getItem(RELOADED_FOR) === unseen) return;
    sessionStorage.setItem(RELOADED_FOR, unseen);
  } catch {
    return; // no session storage: never risk a reload loop
  }
  reload();
}

/** Checks when the window gets focus, comes back into view and every minute; a failed check (app restarting)
 * waits for the next. */
export function watchServedBuild() {
  document.addEventListener("input", noteInput, true);
  let lastCheckAt = -Infinity;
  const check = () => {
    if (reloadHeld()) return;
    const now = Date.now();
    if (now - lastCheckAt < CHECK_COOLDOWN_MS) return;
    lastCheckAt = now;
    void checkServedBuild().catch(() => {});
  };
  window.addEventListener("focus", check);
  // A hidden window (another Space, a locked screen) runs no timers in WebKit, so it checks once it is seen again.
  document.addEventListener("visibilitychange", () => document.visibilityState === "visible" && check());
  window.setInterval(check, 60_000);
}
