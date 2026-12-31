import { AiTeamPanel } from "../access/AiTeamPanel";
import { ShellPortal } from "../Portal";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Wrench, X } from "lucide-react";
import { useEffect, useState } from "react";
import { useAccess, useAuthSession } from "../AuthGate";
import { useI18n } from "../../lib/i18n";
import { readAiAdminSettings, writeAiAdminSettings, type AiAdminSettings } from "../../lib/aiChat";
import { AiHarnessInspector } from "./AiHarnessInspector";
import { MemoryKnowledgePanel } from "./MemoryKnowledgePanel";
import { fetchAIStatus, selectableChatModels } from "./streamClient";

/**
 * ตั้งค่า AI, opened from the account menu: what the AI remembers about me (assistant users) and,
 * for administrators, the model, RAG, memory and ERP grounding the chat sends, plus the harness
 * inspector. Knowledge search lives on the AI knowledge page. The chat keeps only attach, mic, send and แชทใหม่.
 */
export default function AiSettingsDialog({ onClose }: { onClose: () => void }) {
  const { locale } = useI18n();
  const tx = (th: string, en: string) => (locale === "th" ? th : en);
  const { ready } = useAuthSession();
  const access = useAccess();
  const admin = access.full;
  const navigate = useNavigate();
  const [settings, setSettings] = useState<AiAdminSettings>(readAiAdminSettings);
  const [panel, setPanel] = useState<"harness" | null>(null);

  const aiStatus = useQuery({
    queryKey: ["ai", "status"],
    queryFn: fetchAIStatus,
    enabled: ready && admin,
    staleTime: 20_000,
    retry: false,
  });
  const chatModels = selectableChatModels(aiStatus.data?.models, aiStatus.data?.runtimes?.direct_mlx_only);

  const update = (patch: Partial<AiAdminSettings>) =>
    setSettings((prev) => {
      const next = { ...prev, ...patch };
      writeAiAdminSettings(next);
      return next;
    });

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  return (
    <ShellPortal><div className="cl-modal-backdrop" role="presentation" onClick={onClose}>
      <div
        className="cl-modal cl-ai-settings min-w-0 max-w-[calc(100vw-32px)] overflow-y-auto [overflow-wrap:anywhere]"
        role="dialog"
        aria-modal="true"
        aria-labelledby="ai-settings-title"
        data-testid="ai-settings-dialog"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="cl-row min-w-0 flex-wrap" style={{ justifyContent: "space-between" }}>
          <h2 id="ai-settings-title" className="text-sm font-semibold">
            {tx("ตั้งค่า AI", "AI settings")}
          </h2>
          <button type="button" className="cl-btn min-h-11 min-w-11 px-2" aria-label={tx("ปิด", "Close")} data-testid="ai-settings-close" autoFocus onClick={onClose}>
            <X size={15} aria-hidden />
          </button>
        </div>

        <AiTeamPanel th={locale === "th"} />
        {access.can("assistant") ? <MemoryKnowledgePanel /> : null}

        {admin ? (
          <section className="space-y-2" data-testid="ai-advanced" aria-label={tx("ตั้งค่าขั้นสูง (ผู้ดูแลระบบ)", "Advanced (administrators)")}>
            <strong className="text-xs">{tx("ตั้งค่าขั้นสูง (ผู้ดูแลระบบ)", "Advanced (administrators)")}</strong>
            <div className="cl-row min-w-0 flex-wrap">
              <label className="cl-row min-w-0 max-w-full flex-wrap text-xs">
                <span>{tx("โมเดล", "Model")}</span>
                <select className="cl-input min-h-11 min-w-0 max-w-full text-base" value={settings.model} onChange={(e) => update({ model: e.target.value })} data-testid="ai-model-picker">
                  <option value="">{tx("ค่าเริ่มต้นของระบบ", "Server default")}</option>
                  {chatModels.map((m) => (
                    <option key={m.name} value={m.name}>
                      {m.name}
                    </option>
                  ))}
                </select>
              </label>
              <label className="cl-row min-w-0 max-w-full flex-wrap text-xs">
                <input type="checkbox" checked={settings.rag} onChange={(e) => update({ rag: e.target.checked })} />
                RAG
              </label>
              <label className="cl-row min-w-0 max-w-full flex-wrap text-xs">
                <input type="checkbox" checked={settings.memory} onChange={(e) => update({ memory: e.target.checked })} />
                Memory
              </label>
              {access.harness ? null : (
                <label className="cl-row min-w-0 max-w-full flex-wrap text-xs">
                  <input type="checkbox" checked={settings.scope === "erp"} onChange={(e) => update({ scope: e.target.checked ? "erp" : "general" })} />
                  {tx("อ้างอิงข้อมูล ERP", "Ground on ERP data")}
                </label>
              )}
            </div>
            <div className="cl-row min-w-0 flex-wrap">
              <button
                type="button"
                className={`cl-btn text-xs${panel === "harness" ? " cl-btn-primary" : ""}`}
                aria-expanded={panel === "harness"}
                onClick={() => setPanel((p) => (p === "harness" ? null : "harness"))}
              >
                <Wrench size={13} aria-hidden />
                {tx("ลิ้นชัก Harness", "Harness drawer")}
              </button>
            </div>
            {panel === "harness" ? (
              <AiHarnessInspector
                compact
                onNavigate={(href) => {
                  onClose();
                  void navigate({ to: href as never });
                }}
              />
            ) : null}
          </section>
        ) : null}
      </div>
    </div></ShellPortal>
  );
}
