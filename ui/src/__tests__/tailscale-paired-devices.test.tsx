import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { TailscaleConnectionCard, type TailscaleStatus } from "../components/network/TailscaleConnectionCard";
import { I18nProvider } from "../lib/i18n";

// The paired-device list names phones and the address they reach this Mac on: owner, admin and network roles only.
// The server says who may see it (can_view_devices); everyone else's card shows no list, not an empty one.
const status: TailscaleStatus = { available: true, running: true, serve_ready: true, origin: "https://mac.tailnet.ts.net" };
const phone = { id: "d1", org_id: "o1", name: "Owner iPhone 16", origin: "https://mac.tailnet.ts.net", platform: "ios", paired_at: "", last_seen: "" };

const card = (s: TailscaleStatus) => {
  const client = new QueryClient();
  client.setQueryData(["network", "tailscale"], s);
  client.setQueryData(["network", "tailscale", "devices"], { devices: [phone] });
  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <I18nProvider>
        <TailscaleConnectionCard />
      </I18nProvider>
    </QueryClientProvider>,
  );
};

describe("paired devices on the Tailscale card", () => {
  it("leaves the list out for a plain member, even with one in the cache", () => {
    const html = card({ ...status, can_view_devices: false });
    expect(html).not.toContain("Owner iPhone 16");
    expect(html).not.toContain("อุปกรณ์มือถือที่เชื่อมต่อแล้ว");
    expect(html).not.toContain("ยังไม่มีอุปกรณ์มือถือที่เชื่อมต่อ");
  });

  it("shows it to owner, admin and network roles", () => {
    const html = card({ ...status, can_view_devices: true });
    expect(html).toContain("อุปกรณ์มือถือที่เชื่อมต่อแล้ว");
    expect(html).toContain("Owner iPhone 16");
  });
});
