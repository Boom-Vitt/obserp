import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { RefreshCw, Settings2, ShieldCheck } from "lucide-react";
import { useI18n } from "../../lib/i18n";
import { KB_MAC_PROCESSING_TH } from "../../lib/kbAssistant";
import { aiViaOrgServer, localModelLabel, updateTailscaleAIOrigin, type AIStatusResponse } from "./streamClient";

export function TailscaleAiBar({ status }: { status?: AIStatusResponse }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const queryClient = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [draftOrigin, setDraftOrigin] = useState("");
  const [saveErr, setSaveErr] = useState<string | null>(null);

  const saveMutation = useMutation({
    mutationFn: (origin: string) => updateTailscaleAIOrigin(origin),
    onSuccess: () => {
      setSaveErr(null);
      setEditing(false);
      void queryClient.invalidateQueries({ queryKey: ["ai"] });
    },
    onError: (err) => {
      setSaveErr(err instanceof Error ? err.message : "Invalid Tailscale URL");
    },
  });

  if (!status?.mobile_mode) {
    return null;
  }

  if (aiViaOrgServer(status)) {
    return (
      <span className="cl-badge text-xs" data-testid="ai-org-server-link">
        <ShieldCheck size={12} />
        <span>{th ? KB_MAC_PROCESSING_TH : "Processed on your organisation's Mac · data stays in the organisation"}</span>
      </span>
    );
  }

  const tsOrigin = status.tailscale_origin || status.origin || "";
  const shortHost = tsOrigin.replace(/^https:\/\//i, "");

  const handleOpenEdit = () => {
    setDraftOrigin(tsOrigin);
    setSaveErr(null);
    setEditing((v) => !v);
  };

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    saveMutation.mutate(draftOrigin.trim());
  };

  return (
    <div className="space-y-2">
      <div className="cl-row text-xs" style={{ justifyContent: "space-between" }}>
        <span className="cl-badge">
          <ShieldCheck size={12} />
          <span>
            {status.available && status.privacy === "tailscale_private_mesh"
              ? `Tailscale • ${shortHost}`
              : th
                ? `Tailscale เซิร์ฟเวอร์ • ${shortHost}`
                : `Tailscale Server • ${shortHost}`}
          </span>
        </span>
        <div className="cl-row">
          <button
            type="button"
            className="cl-btn text-xs"
            onClick={() => void queryClient.invalidateQueries({ queryKey: ["ai"] })}
          >
            <RefreshCw size={12} />
            {th ? "เช็คการเชื่อมต่อ" : "Retry"}
          </button>
          <button type="button" className="cl-btn text-xs" onClick={handleOpenEdit}>
            <Settings2 size={12} />
            {th ? "ตั้งค่าโฮสต์" : "Server"}
          </button>
        </div>
      </div>

      {!status.available ? (
        <div className="cl-auth-alert text-xs">
          {th
            ? `ยังเชื่อมต่อ ${localModelLabel(status)} ผ่าน Tailscale (${shortHost}) ไม่ได้ — เปิดสวิตช์แอป Tailscale บนมือถือให้เป็น Connected แล้วกด “เช็คการเชื่อมต่อ”`
            : `Cannot reach ${localModelLabel(status)} over Tailscale (${shortHost}) — connect the Tailscale VPN app on this device and tap Retry.`}
        </div>
      ) : null}

      {editing ? (
        <form onSubmit={handleSubmit} className="cl-row text-xs">
          <input
            className="cl-input flex-1 text-xs"
            value={draftOrigin}
            onChange={(e) => setDraftOrigin(e.target.value)}
            placeholder="https://ai.example.ts.net:3449"
            aria-label="Tailscale HTTPS AI URL"
          />
          <button type="submit" className="cl-btn cl-btn-primary text-xs" disabled={saveMutation.isPending}>
            {th ? "บันทึก" : "Save"}
          </button>
        </form>
      ) : null}

      {saveErr ? (
        <div className="cl-auth-alert text-xs" role="alert">
          {saveErr}
        </div>
      ) : null}
    </div>
  );
}
