import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AuthContext } from "../components/AuthGate";
import RemoteServerDeck from "../components/remote/RemoteServerDeck";
import type { RemoteHostStatus } from "../components/remote/remoteClient";
import { ToastProvider } from "../components/ToastProvider";
import { I18nProvider, useI18n } from "../lib/i18n";

function RemoteDesktopTitle() {
  const { routeTitle } = useI18n();
  return (
    <div className="cl-page-head">
      <div>
        <h1 id="title-remote" className="cl-page-title" data-testid="page-title">
          {routeTitle("remote")}
        </h1>
      </div>
    </div>
  );
}

function renderRemoteDeck(status: RemoteHostStatus): string {
  const qc = new QueryClient();
  qc.setQueryData(["remote", "status"], status);
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <I18nProvider>
        <AuthContext.Provider
          value={{
            status: "authenticated",
            ready: true,
            session: { authenticated: true, role: "owner", email: "owner@example.test" },
            signOut: async () => {},
            landing: false,
            clearLanding: () => {},
          }}
        >
          <ToastProvider>
            <RemoteDesktopTitle />
            <RemoteServerDeck />
          </ToastProvider>
        </AuthContext.Provider>
      </I18nProvider>
    </QueryClientProvider>,
  );
}

describe("remote control page (/remote)", () => {
  it("shows a visible Thai heading and plain Thai TCC guidance without English jargon or raw error codes", () => {
    const html = renderRemoteDeck({
      supported: true,
      simulated: false,
      platform: "darwin",
      arch: "arm64",
      hostname: "obserp-mac",
      display_width: 1440,
      display_height: 900,
      screen_recording_granted: false,
      accessibility_granted: false,
      quick_actions: ["wake_display", "open_obserp"],
    });
    expect(html).toContain('class="cl-page-title"');
    expect(html).toContain(">ควบคุมเซิร์ฟเวอร์<");
    expect(html).not.toContain("Server Control");
    expect(html).toContain('data-testid="remote-permission-note"');
    expect(html).toContain("ต้องเปิดสิทธิ์บันทึกหน้าจอและการช่วยการเข้าถึงในตั้งค่าระบบของ Mac ก่อนควบคุมหน้าจอ");
    expect(html).toContain("รอเปิดสิทธิ์บันทึกหน้าจอบนเครื่อง Mac");
    expect(html).not.toContain("Screen Recording");
    expect(html).not.toContain("Accessibility");
    expect(html).not.toContain("remote_host_unsupported_platform");
  });

  it("renders a plain Thai unsupported message with no error code when supported is false", () => {
    const html = renderRemoteDeck({
      supported: false,
      simulated: false,
      platform: "linux",
      arch: "amd64",
      hostname: "obserp-linux",
      display_width: 0,
      display_height: 0,
      screen_recording_granted: false,
      accessibility_granted: false,
      quick_actions: [],
    });
    expect(html).toContain('data-testid="remote-unsupported"');
    expect(html).toContain("เครื่องนี้ยังเปิดให้ควบคุมหน้าจอจากระยะไกลไม่ได้");
    expect(html).toContain("เครื่องนี้ไม่รองรับการแชร์หน้าจอ");
    expect(html).not.toContain("remote_host_unsupported_platform");
    expect(html).not.toContain("501");
  });
});
