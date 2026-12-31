import { Bot, Camera, Image, Mic, ScanLine } from "lucide-react";
import type { AiBot } from "../../lib/aiBotsApi";
import { useI18n } from "../../lib/i18n";

export function AllowedToolsSheet({ bots, canAttach, canScan, voiceDisabled, onCamera, onImage, onOcr, onVoice, onBot }: {
  bots: AiBot[];
  canAttach: boolean;
  canScan: boolean;
  voiceDisabled: boolean;
  onCamera: () => void;
  onImage: () => void;
  onOcr: () => void;
  onVoice: () => void;
  onBot: (id: string) => void;
}) {
  const th = useI18n().locale === "th";
  const actions = [
    { key: "camera", icon: Camera, label: th ? "ถ่ายรูป" : "Take photo", run: onCamera, allowed: canAttach },
    { key: "image", icon: Image, label: th ? "แนบไฟล์หรือรูปภาพ" : "Attach files or photos", run: onImage, allowed: canAttach },
    { key: "ocr", icon: ScanLine, label: th ? "สแกนเอกสาร (OCR + เทมเพลต)" : "Scan document (OCR + template)", run: onOcr, allowed: canScan },
    { key: "voice", icon: Mic, label: th ? "บันทึกเสียงเข้าคลังความรู้" : "Record a knowledge base note", run: onVoice, allowed: true },
  ].filter(action => action.allowed);
  return (
    <>
      <style nonce={document.querySelector?.<HTMLScriptElement>("script[nonce]")?.nonce}>{`
        .cl-tools-sheet[role="menu"] {
          background: var(--primary-ink);
          color: var(--primary);
          border: 1px solid var(--border);
          --divider: var(--border);
        }
        .cl-tools-sheet[role="menu"] .cl-grouped-row > :is(svg, small) { color: inherit; }
        .cl-tools-sheet[role="menu"] .cl-grouped-row:disabled { color: inherit; opacity: .6; }
        .cl-tools-sheet[role="menu"] .cl-grouped-row:focus-visible { outline-color: var(--ring); }
        @media (min-width: 1024px) {
          /* The composer sets the mobile anchor and height inline. */
          .cl-tools-sheet[role="menu"] {
            top: 50% !important;
            left: 50% !important;
            transform: translate(-50%, -50%);
            inline-size: min(100vw - 32px, 640px);
            max-block-size: calc(100dvh - 32px) !important;
            overflow-y: auto;
          }
        }
      `}</style>
      {!canAttach && <p className="cl-page-sub" role="status">
        {th ? "บัญชีนี้ไม่มีสิทธิ์แนบไฟล์ในแชท" : "Your account cannot attach files in chat."}
      </p>}
      {actions.map(({ key, icon: Icon, label, run }) => (
        <button key={key} type="button" role="menuitem" className="cl-grouped-row" data-testid={`composer-action-${key}`}
          disabled={key === "voice" && voiceDisabled} onClick={run}>
          <Icon size={20} aria-hidden /><strong>{label}</strong>
        </button>
      ))}
      {bots.map(bot => (
        <button key={bot.id} type="button" role="menuitem" className="cl-grouped-row" data-testid={`composer-bot-${bot.id}`}
          onClick={() => onBot(bot.id)}>
          <Bot size={20} aria-hidden />
          <strong>{th ? `เปิดแชทกับ ${bot.name}` : `Open bot chat with ${bot.name}`}</strong>
          <small>Bot</small>
        </button>
      ))}
    </>
  );
}
