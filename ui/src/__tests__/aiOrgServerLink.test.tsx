import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { TailscaleAiBar } from "../components/ai/TailscaleAiBar";
import { aiReady, aiViaOrgServer, type AIStatusResponse } from "../components/ai/streamClient";
import { I18nProvider } from "../lib/i18n";

// #915: a phone kernel never calls a model; /api/v2/ai/status answers available=false with
// privacy org_server_link, and AI goes through the linked organisation Mac. That is the healthy state.
const phone: AIStatusResponse = {
  available: false,
  origin: "",
  privacy: "org_server_link",
  reason: "ai_via_org_server",
  mobile_mode: true,
  default_model: "",
  models: [],
};

const bar = (status: AIStatusResponse) =>
  renderToStaticMarkup(
    <QueryClientProvider client={new QueryClient()}>
      <I18nProvider>
        <TailscaleAiBar status={status} />
      </I18nProvider>
    </QueryClientProvider>,
  );

describe("phone AI through the organisation server link", () => {
  it("counts org_server_link as ready even though the phone has no model of its own", () => {
    expect(aiViaOrgServer(phone)).toBe(true);
    expect(aiReady(phone)).toBe(true);
    expect(aiReady({ ...phone, privacy: "local_loopback", reason: "loopback_unreachable" })).toBe(false);
    expect(aiReady({ ...phone, available: true, privacy: "local_loopback" })).toBe(true);
    expect(aiReady(undefined)).toBe(false);
  });

  it("shows the org-Mac label on the phone bar, with no offline alert or Tailscale host editor", () => {
    const html = bar(phone);
    expect(html).toContain("ประมวลผลบนเครื่อง Mac ขององค์กร");
    expect(html).not.toContain("cl-auth-alert");
    expect(html).not.toContain("Tailscale");
  });

  it("still warns when a phone really cannot reach AI", () => {
    const html = bar({ ...phone, privacy: "tailscale_private_mesh", reason: "tailscale_unreachable", tailscale_origin: "https://mac.ts.net" });
    expect(html).toContain("cl-auth-alert");
  });
});
