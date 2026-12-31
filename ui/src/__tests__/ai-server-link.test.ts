import { describe, expect, it } from "vitest";
import { aiLinkBadge, aiLinkErrorText } from "../components/network/AiServerLinkRow";

const base = { local_only: true, server_origin: "https://org-mac.tail.ts.net" };

describe("ตั้งค่า › AI server link row", () => {
  it("shows เชื่อมต่อแล้ว with the server account only when the kernel reports a live server session", () => {
    expect(aiLinkBadge({ ...base, linked: true, email: "staff@org.th", org_name: "DGH" })).toEqual({
      text: "เชื่อมต่อแล้ว",
      linked: true,
      hint: "staff@org.th · DGH",
    });
    expect(aiLinkBadge({ ...base, linked: false }).text).toBe("ยังไม่เชื่อมต่อ");
    expect(aiLinkBadge({ ...base, linked: false, reachable: false }).hint).toContain("Tailscale");
    expect(aiLinkBadge({ ...base, linked: false, reason: "server_session_expired" }).hint).toContain("ลงชื่อเข้าใช้ใหม่");
  });

  it("turns kernel link errors into Thai hints", () => {
    expect(aiLinkErrorText("ai_link_totp_required (HTTP 400)")).toContain("2FA");
    expect(aiLinkErrorText("ai_link_signin_failed (HTTP 400)")).toContain("รหัสผ่าน");
    expect(aiLinkErrorText("boom (HTTP 500)")).toBe("เชื่อมต่อไม่สำเร็จ (boom (HTTP 500))");
  });
});
