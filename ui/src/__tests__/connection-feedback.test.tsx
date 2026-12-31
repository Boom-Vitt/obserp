import { act, useEffect, useState, type ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AiServerLinkRow } from "../components/network/AiServerLinkRow";
import { TailscaleConnectionCard } from "../components/network/TailscaleConnectionCard";
import RemoteServerDeck from "../components/remote/RemoteServerDeck";
import { ToastProvider, useToast } from "../components/ToastProvider";
import { mountAiPage } from "./mountAiPage";
import { byTestId, fire } from "./fakeDom";

afterEach(() => { vi.useRealTimers(); });

async function mount(children: ReactNode, reply: (url: string) => Response) {
  vi.useFakeTimers();
  const ui = await mountAiPage(children, reply, () => localStorage.setItem("obserp:locale", "en"));
  return ui.find;
}

it("never invents a phone destination or exposes a companion QR without a consumer", async () => {
  const get = await mount(<TailscaleConnectionCard />, () => Response.json({ available: true, running: true,
    serve_ready: false, can_manage: true, dns_name: "unverified.ts.net" }));
  expect(get("tailscale-pair-btn")).toBeNull();
  expect(get("tailscale-origin")).toBeNull();
});

it("shows retry instead of not-installed or silently hiding failures", async () => {
  let offline = true;
  const get = await mount(<><AiServerLinkRow /><TailscaleConnectionCard /></>, url => offline ?
    new Response("", { status: 503 }) : Response.json(url.includes("ai-link") ? { linked: false, local_only: true } :
      { available: true, running: true, serve_ready: true, origin: "https://phone.ts.net" }));
  expect(get("tailscale-status-badge")?.textContent).toContain("unavailable");
  expect(get("ai-link-status")?.textContent).toContain("unavailable");
  offline = false;
  await fire(get("tailscale-refresh")!, "onClick");
  await fire(get("ai-link-refresh")!, "onClick");
  expect(get("tailscale-origin")?.textContent).toBe("https://phone.ts.net");
  expect(get("ai-link-relink")).toBeTruthy();
});

it("D118 reports each manual read, including unchanged frames, without polling while paused", async () => {
  let granted = false, frames = 0, fail = false;
  const get = await mount(<RemoteServerDeck />, url => {
    if (url.includes("/status")) return Response.json({ supported: true, simulated: false, screen_recording_granted: granted });
    frames++;
    if (fail) return new Response("", { status: 503 });
    return new Response("same", { headers: { "Content-Type": "image/png" } });
  });
  const click = (id: string) => fire(get("remote-" + id)!, "onClick");
  const status = () => get("remote-refresh-status")?.textContent;
  await click("refresh-btn");
  expect(status()).toContain("Status checked");
  granted = true;
  await click("refresh-btn");
  expect(frames).toBe(1);
  await click("poll-toggle");
  expect(status()).toContain("Paused");
  await act(() => vi.advanceTimersByTimeAsync(5000));
  expect(frames).toBe(1);
  await click("refresh-btn");
  expect(status()).toContain("Frame refreshed");
  const first = status();
  await click("refresh-btn");
  expect(status()).not.toBe(first);
  expect(frames).toBe(3);
  fail = true;
  await click("refresh-btn");
  expect(status()).toContain("Refresh failed");
  expect(status()).toContain("Paused");
});

it("keeps simulated hosts out of live capture and control", async () => {
  const ui = await mountAiPage(<RemoteServerDeck />, () => Response.json({
    supported: true, simulated: true, screen_recording_granted: true, accessibility_granted: true,
  }));
  expect(ui.find("remote-unsupported")).toBeTruthy();
  expect(ui.find("remote-keys")).toBeNull();
  expect(ui.find("remote-type-send")).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
});

it("D118b uses the scrollable portal on desktop and leaves wake available without accessibility", async () => {
  const ui = await mountAiPage(<RemoteServerDeck />, () => Response.json({
    supported: true, simulated: false, screen_recording_granted: false, accessibility_granted: false, quick_actions: ["wake_display"],
  }));
  const doc = ui.container.ownerDocument!;
  const portal = doc.body.appendChild(doc.createElement("div"));
  Object.assign(doc, { getElementById: (id: string) => id === "cl-portal-root" ? portal : null });
  await fire(ui.get("remote-keys"), "onClick", { detail: 1 });
  expect(byTestId(portal, "remote-quick-wake")).toBeTruthy();
  expect(byTestId(portal, "remote-scroll-up")).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
});

it("does not claim an HTTPS link is on when Serve returns HTTP 200 but no link", async () => {
  const ui = await mountAiPage(<TailscaleConnectionCard />, () =>
    Response.json({ available: true, running: true, can_manage: true, serve_ready: false }),
    () => localStorage.setItem("obserp:locale", "en"));
  await ui.click("tailscale-serve-btn");
  expect(ui.container.textContent).toContain("HTTPS link not confirmed");
  expect(ui.container.textContent).not.toContain("HTTPS link is on");
});

it("cancels pending feedback when the provider unmounts", async () => {
  vi.useFakeTimers();
  function Notice() {
    const { pushToast } = useToast();
    useEffect(() => { pushToast("Status checked"); }, [pushToast]);
    return null;
  }
  function Page() {
    const [shown, setShown] = useState(true);
    return shown && <ToastProvider><Notice /><button data-testid="close" onClick={() => setShown(false)}>Close</button></ToastProvider>;
  }
  const ui = await mountAiPage(<Page />, () => Response.error());
  expect(ui.container.textContent).toContain("Status checked");
  const pending = vi.getTimerCount();
  expect(pending).toBeGreaterThan(0);
  await ui.click("close");
  expect(vi.getTimerCount()).toBe(pending - 1);
});
