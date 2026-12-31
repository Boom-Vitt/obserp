import { chatKeys, chatScope, chatDraftKey } from "./chatHistory";
import { ChatActions, ChatTime } from "./ChatActions";
import { onlineManager, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import {
  AlertCircle,
  ArrowDown,
  ArrowUp,
  AudioLines,
  Bell,
  BookOpen,
  Check,
  CheckCircle2,
  ChevronRight,
  Copy,
  Database,
  GitBranch,
  History,
  Image as ImageIcon,
  LifeBuoy,
  Link2,
  MessageSquarePlus,
  Mic,
  MoreHorizontal,
  PanelLeftClose,
  Pencil,
  Plus,
  RefreshCw,
  Camera,
  ScanLine,
  Sparkles,
  Square,
  ThumbsDown,
  ThumbsUp,
  Trash2,
  Undo2,
  Waypoints,
  X,
} from "lucide-react";
import {
  Fragment,
  memo,
  useCallback,
  useContext,
  useEffect,
  useId,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
  type FormEvent,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react";
import { ShellPortal } from "../Portal";
import { BotAssignmentEmpty, useAccess, useAuthSession } from "../AuthGate";
import { AllowedToolsSheet } from "./AllowedToolsSheet";
import LiveVoiceOverlay from "./LiveVoiceOverlay";
import { StaffTaskDialog } from "./StaffTaskDialog";
import { canOpenStaffTask, noteDraft, staffTaskFor, staffTaskPath, type StaffTask } from "./staffTask";
import { workScope } from "../../routes/workflow/useMyWork";
import { useI18n } from "../../lib/i18n";
import { HttpError } from "../../lib/api";
import { needsFileCheck } from "../../lib/appCache";
import { BotBadge } from "./BotIcon";
import { OpenBotShellContext, useActiveBotId, setActiveBotId, botsQueryKey, listBots, resolveActiveBot, type AiBot } from "../../lib/aiBotsApi";
import {
  type ChatReceiptHandle,
  OcrResultCard,
  TranscriptCard,
  useComposerFlows,
} from "./AllInOneResultCards";
import { TemplatePicker, templates } from "./OcrTemplates";
import { transcribeDictationClip } from "./VoiceToKbButton";
import "../../styles/openbot-composer.css";
import { aiQueueLine, useAiQueue } from "./aiQueue";
import {
  countTurns,
  dedupeCitations,
  dedupeToolRuns,
  dropLastTurn,
  interleaveTurns,
  chatErrorTH,
  chatErrorEN,
  CHAT_FAILURES,
  readAiAdminSettings,
  readStored,
  rewindTo,
  routeQuestion,
  serverCut,
  trimTurnOrder,
  writeStored,
  type AiMode,
  type AiSource,
} from "../../lib/aiChat";
import {
  askResponseToMessage,
  fetchKbArticle,
  fetchKbSuggestions,
  forkConversation,
  helpdeskTicketSearch,
  kbProcessedOnOrgMac,
  KB_LOCAL_PROCESSING_TH,
  KB_MAC_PROCESSING_TH,
  restoreKbConversation,
  rewindKbConversation,
  sendKbFeedback,
  streamKbAsk,
  pickVoiceMime,
  preferAppleMp4Voice,
  voiceErrorText,
  voiceFailureAction,
  voiceRequested,
  withoutVoiceParam,
  VOICE_CANNOT_ARM_TH,
  VOICE_NEEDS_MAC_EN,
  VOICE_NEEDS_MAC_TH,
  VOICE_MAX_MS,
  VOICE_TOO_SHORT_TH,
  voiceClipTooShort,
  KB_AI_NEEDS_MAC_TH,
  AI_BUSY_TH,
  AI_BUSY_EN,
  isAiBusy,
  askNeedsMac,
  askAvailableNow,
  voiceAvailableNow,
  watchRecovery,
  readsAsReceipt,
  type KbMessage,
  type KbSuggestion,
} from "../../lib/kbAssistant";
import { AiApprovalQueue } from "./ApprovalCard";
import { fileReviewMessage } from "../../lib/storageFilesApi";
import {
  confirmBulkForget,
  formatAgentToolLabel,
  KernelRefusal,
  resolveLiveAgentStatus,
  rewindAIConversation,
  scanChatAttachment,
  scanOCR,
  warmChatModel,
} from "./streamClient";
import { forgetPending, readDraft, readPending, recoverPending, writeDraft } from "./pendingChat";
import { GRAPH_WHY_KEY } from "./dataFactoryGraphModel";
import { MarkdownView } from "./MarkdownView";
import { MetricStrip, type MetricItem, type MetricTone } from "../ui/MetricStrip";
import { MicroCsatBar } from "../feedback/MicroCsatBar";
import { useWorkflowTimer } from "../../lib/useWorkflowTimer";

const KPI_DANGER_RE = /เกินกำหนด|overdue|ขาดทุน|deficit|ต่ำกว่าเกณฑ์|low\s*stock|ใกล้หมดอายุ|expir|ความเสี่ยง|risk|ค้างนาน/i;
const KPI_WARN_RE = /ค้างชำระ|unpaid|รออนุมัติ|pending|รอตรวจ|ค้างจ่าย|ลูกหนี้|receivable|ต้องติดตาม/i;
const KPI_POS_RE = /รายได้|revenue|ยอดขาย|sales|ชำระแล้ว|paid|เงินสด|cash|กำไร|profit|เพิ่มขึ้น|เติบโต|อนุมัติแล้ว/i;
const KPI_LABEL_RE = /ยอด|สุทธิ|รวม|ใบแจ้งหนี้|ค้างชำระ|ชำระแล้ว|เกินกำหนด|รออนุมัติ|รายได้|ค่าใช้จ่าย|เงินสด|ลูกหนี้|เจ้าหนี้|สต็อก|กำไร|ขาดทุน|คงเหลือ|\b(?:total|net|balance|sales|invoices?|overdue|pending|paid|unpaid|revenue|expenses?|profit|cash|stock)\b/i;
const KPI_UNIT_RE = /ต่อ|(?:ชิ้น|หน่วย|รายการ|คน|ใบ|กล่อง)ละ|\b(?:each|per|unit)\b/i;
const KPI_VALUE_RE = /(?:฿|THB)\s*(?:\d{1,3}(?:,\d{3})+|\d+)(?:\.\d{1,2})?|(?<![\d,.])(?:\d{1,3}(?:,\d{3})+|\d+)(?:\.\d{1,2})?\s*(?:บาท|THB|รายการ|ใบแจ้งหนี้|ใบ|ชิ้น|คน|หน่วย|items?|invoices?)/i;

function classifyMetricTone(text: string): { tone: MetricTone; badgeTh: string; badgeEn: string } {
  if (KPI_DANGER_RE.test(text)) return { tone: "danger", badgeTh: "เร่งด่วน", badgeEn: "Alert" };
  if (KPI_WARN_RE.test(text)) return { tone: "warning", badgeTh: "ติดตาม", badgeEn: "Pending" };
  if (KPI_POS_RE.test(text)) return { tone: "positive", badgeTh: "บวก", badgeEn: "Positive" };
  return { tone: "info", badgeTh: "สรุป", badgeEn: "Total" };
}

/** Extracts up to 4 structured currency/KPI figures from an ERP assistant answer for a compact scannable strip. */
export function extractAnswerMetrics(content: string, th: boolean): MetricItem[] {
  const cleaned = content.replace(/```[\s\S]*?```/g, "").trim();
  const items = new Map<string, MetricItem | null>();
  for (const rawLine of cleaned.split(/\r?\n/)) {
    const line = rawLine.replace(/^\s*(?:[-*•#>]+\s+)?/, "").replace(/\*\*/g, "").trim();
    if (!line || line.includes("|") || KPI_UNIT_RE.test(line)) continue;
    const valMatch = line.match(KPI_VALUE_RE);
    if (!valMatch) continue;
    // Only a standalone label and value. Never promote an operand, a range or a stripped sign.
    const rawValue = valMatch[0].replace(/\s+/g, " ");
    const before = line.slice(0, valMatch.index).trim().replace(/[:：]$/, "").trim();
    const after = line.slice((valMatch.index ?? 0) + valMatch[0].length).trim();
    const label = before || after;
    if ((before && after) || !/^[\p{L}\p{M} ]{2,36}$/u.test(label) || !KPI_LABEL_RE.test(label)) continue;
    const key = label.toLowerCase();
    if (items.has(key)) {
      if (items.get(key)?.value !== rawValue) items.set(key, null);
      continue;
    }
    const { tone, badgeTh, badgeEn } = classifyMetricTone(line);
    items.set(key, {
      key: `ans-${items.size}`,
      label,
      value: rawValue,
      badge: th ? badgeTh : badgeEn,
      tone,
    });
  }
  return [...items.values()].filter(item => item !== null).slice(0, 4);
}
import { AttachmentStrip, FILE_ACCEPT, useChatAttachments } from "./ChatAttachments";
import { ATTACH_ACCEPT, type PreparedAttachment, type PreparedPdf } from "./attachments";
import {
  AI_NEW_CHAT_EVENT,
  AI_OPEN_CHAT_EVENT,
  fetchAIConversation,
  findActiveRunByConv,
  setChatView,
  getChatRun,
  getRunFromSnapshot,
  isRunActive,
  preparedForResend,
  pruneSettledRuns,
  rememberChatScan,
  searchResults,
  startChatRun,
  stopChatRun,
  stripAttachmentLabel,
  useChatStreamSnapshot,
  type ActiveChatRun,
  type ChatItem,
  type ErpMessage,
} from "./chatStreamStore";
import { groupBahtInText } from "../../lib/money";
import { valueLabel } from "../../lib/labels";
import { holdReload } from "../../lib/servedBuild";
import { refreshOcrQueue } from "../../lib/aiHome";
import {
  chatSnapshotKey,
  chatThreadCacheKey,
  historyListQuery,
  loadKbConversation,
  matchingSnapshot,
  scopedRunKey,
  upsertHistoryEntry,
  type ChatHistoryEntry,
  type ChatSnapshot,
} from "./chatHistory";
import { isNativeMobileShell, requestNativeMediaPermissions } from "../../lib/platform";

type Tx = (th: string, en: string) => string;

// On a wide /ai page the history rail sits beside the chat; in the drawer and on narrower screens it opens over it.
const RAIL_QUERY = "(min-width: 1121px)";
const railFits = () => typeof window !== "undefined" && typeof window.matchMedia === "function" && window.matchMedia(RAIL_QUERY).matches;

/** A callback whose identity never changes but always calls the latest closure, so memoised bubbles keep their props. */
function useStable<A extends unknown[], R>(fn: (...args: A) => R): (...args: A) => R {
  const ref = useRef(fn);
  useLayoutEffect(() => {
    ref.current = fn;
  });
  return useCallback((...args: A) => ref.current(...args), []);
}

/** True on mobile viewports (<=768px), coarse touch pointers, or native mobile shells. */
export function isMobileOrTouchInput(): boolean {
  if (isNativeMobileShell()) return true;
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return window.matchMedia("(max-width: 768px)").matches || window.matchMedia("(pointer: coarse)").matches;
}

/** Desktop fine-pointer Enter sends; Shift+Enter, IME composition, and mobile/touch Enter insert a newline. */
export function composerEnterSends(
  e: Pick<KeyboardEvent, "key" | "shiftKey"> & { nativeEvent?: { isComposing?: boolean } },
  mobileOrTouch: boolean,
): boolean {
  if (e.key !== "Enter" || e.shiftKey || e.nativeEvent?.isComposing) return false;
  return !mobileOrTouch;
}

function useIsMobileViewport(): boolean {
  const [mobile, setMobile] = useState(() => isNativeMobileShell() ||
    (typeof window !== "undefined" && (window.matchMedia?.("(max-width: 840px), (pointer: coarse)").matches ?? window.innerWidth <= 840)));
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia("(max-width: 840px), (pointer: coarse)");
    const sync = () => setMobile(isNativeMobileShell() || mq.matches);
    sync();
    mq.addEventListener("change", sync);
    return () => mq.removeEventListener("change", sync);
  }, []);
  return mobile;
}

const closeChatMenus = "obserp:close-chat-menus";
const desktopMenu = { position: "fixed", bottom: "auto", right: "auto", maxHeight: "calc(100dvh - 16px)", overflowY: "auto" } as const;

function useChatMenu(mobile: boolean, preferAbove = false, keepFocus = false) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const close = useCallback(() => {
    setOpen(false);
    trigger.current?.focus();
  }, []);
  useEffect(() => {
    if (!open) return;
    if (!keepFocus) menu.current?.querySelector?.<HTMLButtonElement>("button:not(:disabled)")?.focus();
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") close();
      if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
      const items = Array.from(menu.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not(:disabled)') ?? []);
      if (!items.length) return;
      event.preventDefault();
      const index = items.findIndex(item => item === document.activeElement);
      items[(index + (event.key === "ArrowDown" ? 1 : -1) + items.length) % items.length].focus();
    };
    window.addEventListener(closeChatMenus, close);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener(closeChatMenus, close);
      window.removeEventListener("keydown", onKey);
    };
  }, [open, close, keepFocus]);
  useLayoutEffect(() => {
    if (!open || (mobile && !preferAbove)) return;
    const panel = menu.current;
    if (!panel) return;
    const place = () => {
      const anchor = (preferAbove ? trigger.current?.form : trigger.current)?.getBoundingClientRect?.();
      if (!anchor) return;
      if (preferAbove) panel.style.maxHeight = Math.max(44, anchor.top - 16) + "px";
      const { width, height } = panel.getBoundingClientRect();
      const above = anchor.top - height - 6;
      const below = anchor.bottom + 6;
      const top = (preferAbove && above >= 8) || below + height > window.innerHeight - 8 ? above : below;
      panel.style.left = Math.max(8, Math.min(anchor.left, window.innerWidth - width - 8)) + "px";
      panel.style.top = Math.max(8, Math.min(top, window.innerHeight - height - 8)) + "px";
    };
    place();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, { capture: true });
    window.visualViewport?.addEventListener("resize", place);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, { capture: true });
      window.visualViewport?.removeEventListener("resize", place);
      panel.style.removeProperty("top");
      panel.style.removeProperty("left");
    };
  }, [open, mobile, preferAbove]);
  return { open, setOpen, trigger, menu, close };
}

function MessageSheet({ open, mobile, menu, onClose, children }: {
  open: boolean;
  mobile: boolean;
  menu: RefObject<HTMLDivElement | null>;
  onClose: () => void;
  children: ReactNode;
}) {
  // Standalone and server-rendered bubbles retain their collapsed controls.
  if (!open) return typeof document === "undefined" || !document.getElementById?.("cl-portal-root")
    ? <div hidden>{children}</div> : null;
  return (
    <ShellPortal>
      <div className="cl-msg-sheet-backdrop" aria-hidden onClick={onClose} />
      <div ref={menu} className="cl-msg-sheet" role="menu" style={mobile ? {
        position: "fixed", inset: "auto 12px calc(16px + env(safe-area-inset-bottom, 0px))", zIndex: 1201,
        maxWidth: "none", overflowY: "auto",
        maxHeight: "calc(var(--vvh, 100dvh) - 32px - env(safe-area-inset-top, 0px) - env(safe-area-inset-bottom, 0px))",
      } : { ...desktopMenu, zIndex: 1201 }}>
        {children}
      </div>
    </ShellPortal>
  );
}

interface TurnActionsProps {
  bot?: AiBot;
  canEdit?: boolean;
  canRegenerate?: boolean;
  canRewind?: boolean;
  onEdit?: () => void;
  onRegenerate?: () => void;
  onRewind?: (idx: number) => void;
}

interface MessageActionsProps extends TurnActionsProps {
  tx: Tx;
  idx: number;
  content: string;
  role: "user" | "assistant";
  isMobile?: boolean;
  canFork?: boolean;
  onFork?: (idx: number) => void;
  feedback?: {
    id: string;
    helpful?: boolean | null;
    onFeedback: (id: string, helpful: boolean) => void;
  };
}

/**
 * Minimal per-message actions:
 * - Desktop (>840px): muted hover/focus-only micro-bar (Copy, Retry, "..." overflow for Fork / Feedback / Edit / Rewind).
 * - Mobile (<=840px): zero inline buttons by default; a single subtle "..." trigger opens a minimal action sheet.
 */
function MessageActions({
  tx,
  idx,
  content,
  role,
  isMobile = false,
  canEdit,
  canRegenerate,
  canRewind,
  canFork,
  onEdit,
  onRegenerate,
  onRewind,
  onFork,
  feedback,
}: MessageActionsProps) {
  const [copied, setCopied] = useState(false);
  const { open: menuOpen, setOpen: setMenuOpen, trigger, menu, close: closeMenu } = useChatMenu(isMobile);
  if (role === "user" && !canEdit && !canRewind) return null;

  const handleCopy = () => {
    closeMenu();
    if (!content) return;
    void navigator.clipboard
      ?.writeText(content)
      .then(() => {
        setCopied(true);
        window.setTimeout(() => setCopied(false), 1500);
      })
      .catch(() => {});
  };

  const editLabel = tx("แก้ไขคำถามล่าสุด", "Edit the last question");
  const regenLabel = tx("ตอบใหม่", "Regenerate the answer");
  const rewindLabel = tx("ย้อนกลับมาที่ข้อความนี้", "Rewind to this message");
  const copyLabel = copied ? tx("คัดลอกแล้ว", "Copied") : tx("คัดลอก", "Copy");
  const forkLabel = tx("แยกแชทจากข้อความนี้", "Fork chat from this turn");
  const voted = feedback ? feedback.helpful != null : false;

  const hasOverflowItems = Boolean(
    isMobile ||
      (canFork && onFork) ||
      feedback ||
      canEdit ||
      canRewind,
  );

  return (
    <div
      className={`cl-msg-actions cl-turn-actions${role === "user" ? " is-user" : ""}`}
      role="group"
      aria-label={tx("จัดการข้อความนี้", "Message actions")}
    >
      {!isMobile ? (
        <>
          {content ? (
            <button
              type="button"
              className="cl-msg-act-btn"
              aria-label={copyLabel}
              title={copyLabel}
              data-testid="chat-copy"
              onClick={handleCopy}
            >
              {copied ? <Check size={13} aria-hidden /> : <Copy size={13} aria-hidden />}
            </button>
          ) : null}
          {canRegenerate ? (
            <button
              type="button"
              className="cl-msg-act-btn"
              aria-label={regenLabel}
              title={regenLabel}
              data-testid="chat-regenerate"
              onClick={onRegenerate}
            >
              <RefreshCw size={13} aria-hidden />
            </button>
          ) : null}
        </>
      ) : null}

      {hasOverflowItems ? (
        <div className="cl-msg-overflow">
          <button
            type="button"
            ref={trigger}
            aria-haspopup="menu"
            aria-expanded={menuOpen}
            onClick={() => {
              window.dispatchEvent(new Event(closeChatMenus));
              setMenuOpen(!menuOpen);
            }}
            className="cl-msg-act-btn cl-msg-more-btn"
            aria-label={tx("ตัวเลือกเพิ่มเติม", "More actions")}
            title={tx("ตัวเลือกเพิ่มเติม", "More actions")}
            data-testid="msg-actions-trigger"
          >
            <MoreHorizontal size={14} aria-hidden />
          </button>
          <MessageSheet open={menuOpen} mobile={isMobile} menu={menu} onClose={closeMenu}>
            {isMobile && content ? (
              <button type="button" role="menuitem" className="cl-msg-sheet-item" data-testid="chat-copy" onClick={handleCopy}>
                {copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />}
                <span>{copyLabel}</span>
              </button>
            ) : null}
            {isMobile && canRegenerate ? (
              <button
                type="button"
                role="menuitem"
                className="cl-msg-sheet-item"
                aria-label={regenLabel}
                data-testid="chat-regenerate"
                onClick={() => {
                  closeMenu();
                  onRegenerate?.();
                }}
              >
                <RefreshCw size={14} aria-hidden />
                <span>{tx("ถามใหม่", "Retry")}</span>
              </button>
            ) : null}
            {canFork && onFork ? (
              <button
                type="button"
                role="menuitem"
                className="cl-msg-sheet-item"
                aria-label={forkLabel}
                data-testid="ai-fork-turn"
                onClick={() => {
                  closeMenu();
                  onFork(idx);
                }}
              >
                <GitBranch size={14} aria-hidden />
                <span>{tx("แยกแชท", "Fork")}</span>
              </button>
            ) : null}
            {feedback ? (
              <>
                <button
                  type="button"
                  role="menuitem"
                  className="cl-msg-sheet-item"
                  aria-label={tx("คำตอบนี้มีประโยชน์", "Helpful")}
                  aria-pressed={feedback.helpful === true}
                  disabled={voted}
                  data-testid="kb-feedback-up"
                  onClick={() => {
                    closeMenu();
                    feedback.onFeedback(feedback.id, true);
                  }}
                >
                  <ThumbsUp size={14} aria-hidden />
                  <span>{tx("ถูกใจ", "Helpful")}</span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  className="cl-msg-sheet-item"
                  aria-label={tx("คำตอบนี้ไม่มีประโยชน์", "Not helpful")}
                  aria-pressed={feedback.helpful === false}
                  disabled={voted}
                  data-testid="kb-feedback-down"
                  onClick={() => {
                    closeMenu();
                    feedback.onFeedback(feedback.id, false);
                  }}
                >
                  <ThumbsDown size={14} aria-hidden />
                  <span>{tx("ไม่ถูกใจ", "Not helpful")}</span>
                </button>
              </>
            ) : null}
            {canEdit ? (
              <button
                type="button"
                role="menuitem"
                className="cl-msg-sheet-item"
                aria-label={editLabel}
                data-testid="chat-edit"
                onClick={() => {
                  closeMenu();
                  onEdit?.();
                }}
              >
                <Pencil size={14} aria-hidden />
                <span>{tx("แก้ไข", "Edit")}</span>
              </button>
            ) : null}
            {canRewind ? (
              <button
                type="button"
                role="menuitem"
                className="cl-msg-sheet-item"
                aria-label={rewindLabel}
                data-testid="chat-rewind"
                onClick={() => {
                  closeMenu();
                  onRewind?.(idx);
                }}
              >
                <Undo2 size={14} aria-hidden />
                <span>{tx("ย้อนกลับ", "Rewind")}</span>
              </button>
            ) : null}
            <button type="button" role="menuitem" className="cl-msg-sheet-item" onClick={closeMenu}>
              <X size={14} aria-hidden />{tx("ยกเลิก", "Cancel")}
            </button>
          </MessageSheet>
        </div>
      ) : null}

      {voted ? <span className="cl-msg-voted-note">{tx("ขอบคุณสำหรับความคิดเห็น", "Thanks for the feedback")}</span> : null}
    </div>
  );
}

// Every callback is stable and takes the message's id or index, so a finished bubble keeps its props
// (and is skipped) while a later answer streams in.
export const KbMessageBubble = memo(function KbMessageBubble({
  msg,
  idx = 0,
  tx,
  live = false,
  isMobile = false,
  stageLabel,
  queueLine = null,
  canFork = false,
  onFork,
  onOpenArticle,
  onFeedback,
  onOpenTicket,
  onTryErp,
  harness = false,
  ...turn
}: {
  msg: KbMessage;
  idx?: number;
  tx: Tx;
  live?: boolean;
  isMobile?: boolean;
  stageLabel?: string;
  queueLine?: string | null;
  canFork?: boolean;
  onFork?: (idx: number) => void;
  onOpenArticle: (articleId: string) => void;
  onFeedback: (id: string, helpful: boolean) => void;
  /** Absent on the AI-only (harness) server, which has no helpdesk. */
  onOpenTicket?: (idx: number) => void;
  /** Offered on a refusal when the user may ask the ERP data instead. */
  onTryErp?: (idx: number) => void;
  /** AI-only server: the fallback is the AI assistant, not ERP data. */
  harness?: boolean;
} & TurnActionsProps) {
  if (msg.role === "user") {
    return (
      <div className="cl-ai-turn is-user">
        <div className="cl-ai-msg is-user" data-testid="kb-msg-user">
          {msg.voice ? <Mic size={13} className="mr-1 inline" aria-label={tx("ถามด้วยเสียง", "Spoken question")} /> : null}
          {msg.content}
          {msg.attachments?.length ? <AttachmentStrip files={msg.attachments}/> : null}
        </div>
        <MessageActions tx={tx} idx={idx} content={msg.content} role="user" isMobile={isMobile} {...turn} />
      </div>
    );
  }
  const pending = live && !msg.content.trim();
  const sources = dedupeCitations(msg.citations ?? []).filter(c => c.article_id.trim());
  const related = (msg.related ?? []).filter(r => r.article_id.trim());
  const hasDisclosure = sources.length > 0 || related.length > 0;
  const disclosureLabel =
    sources.length > 0 && related.length > 0
      ? tx(`ดูแหล่งอ้างอิง ${sources.length} · เกี่ยวข้อง ${related.length}`, `View sources ${sources.length} · Related ${related.length}`)
      : sources.length > 0
        ? tx(`ดูแหล่งอ้างอิง (${sources.length})`, `View sources (${sources.length})`)
        : tx(`เรื่องที่เกี่ยวข้อง (${related.length})`, `Related topics (${related.length})`);
  const showTryErp = Boolean(msg.refused && onTryErp);
  const showTicket = Boolean((msg.refused || msg.suggest_ticket) && onOpenTicket);
  return (
    <div
      className={`cl-ai-msg is-assistant${msg.refused ? " is-refused" : ""}`}
      data-testid={pending ? "kb-pending" : msg.refused ? "kb-msg-refused" : "kb-msg-answer"}
    >
      {turn.bot && <BotBadge bot={turn.bot} />}
      {msg.content ? (
        <MarkdownView content={groupBahtInText(msg.content)} />
      ) : live ? (
        <div className="cl-ai-stage-pill" data-testid="ai-stage-status" role="status">
          <span className="cl-ai-typing-dots" aria-hidden>
            <span />
            <span />
            <span />
          </span>
          <span>{queueLine || stageLabel || tx("กำลังคิด…", "Thinking…")}</span>
        </div>
      ) : null}
      {!msg.refused && msg.degraded_notice ? (
        <p className="cl-kb-degraded-chip" role="status" title={msg.degraded_notice} data-testid="kb-degraded-notice">
          <AlertCircle size={12} aria-hidden />
          <span>{msg.degraded_notice}</span>
        </p>
      ) : null}
      {!live && !msg.refused && msg.content.trim() && !sources.length ? (
        <p className="cl-page-sub text-xs" data-testid="kb-no-sources">
          {tx("ไม่มีแหล่งอ้างอิงแนบมากับคำตอบนี้", "No sources were attached to this answer.")}
        </p>
      ) : null}
      {hasDisclosure ? (
        <details className="cl-sources" data-testid="kb-sources">
          <summary>
            <ChevronRight size={12} aria-hidden />
            {disclosureLabel}
          </summary>
          {sources.length > 0 ? (
            <div className="cl-citation-list" aria-label={tx("แหล่งอ้างอิง", "Sources")}>
              <span className="cl-page-sub text-xs">{tx("เลือกชื่อเพื่อเปิดบทความในคลังความรู้", "Select a title to open the knowledge base article.")}</span>
              {sources.map((c) => (
                <button
                  key={c.article_id}
                  type="button"
                  className="cl-citation-chip"
                  data-testid="kb-citation"
                  aria-label={`${tx("เปิดบทความ", "Open article")} [${c.marks.join(",")}] ${c.title || c.article_id}`}
                  title={c.snippet}
                  onClick={() => onOpenArticle(c.article_id)}
                >
                  <BookOpen size={11} aria-hidden />
                  <span>
                    [{c.marks.join(",")}] {c.title || c.article_id}
                  </span>
                </button>
              ))}
            </div>
          ) : null}
          {related.length > 0 ? (
            <div className="cl-citation-list" aria-label={tx("เรื่องที่เกี่ยวข้อง", "Related topics")}>
              {sources.length > 0 ? <span className="cl-page-sub text-xs">{tx("เรื่องที่เกี่ยวข้อง", "Related topics")}</span> : null}
              {related.map((r) => (
                <button
                  key={r.article_id}
                  type="button"
                  className="cl-citation-chip"
                  data-testid="kb-related"
                  aria-label={`${tx("เปิดบทความที่เกี่ยวข้อง", "Open related article")} ${r.title || r.article_id}`}
                  title={r.relation}
                  onClick={() => onOpenArticle(r.article_id)}
                >
                  <Link2 size={11} aria-hidden />
                  <span>{r.title || r.article_id}</span>
                </button>
              ))}
            </div>
          ) : null}
        </details>
      ) : null}
      {showTryErp || showTicket ? (
        <div className="cl-kb-refusal-strip" role="group" aria-label={tx("ตัวเลือกเพิ่มเติม", "Next actions")}>
          {showTryErp ? (
            <button type="button" className="cl-kb-ghost-action" data-testid="kb-try-erp" onClick={() => onTryErp?.(idx)}>
              <Database size={12} aria-hidden />
              <span>{harness ? tx("ถามผู้ช่วย AI แทน", "Ask AI assistant") : tx("ค้นใน ERP", "Search ERP")}</span>
            </button>
          ) : null}
          {showTryErp && showTicket ? (
            <span className="cl-kb-strip-sep" aria-hidden>
              |
            </span>
          ) : null}
          {showTicket ? (
            <button type="button" className="cl-kb-ghost-action" data-testid="kb-open-ticket" onClick={() => onOpenTicket?.(idx)}>
              <LifeBuoy size={12} aria-hidden />
              <span>{tx("แจ้งฝ่ายช่วยเหลือ", "Contact helpdesk")}</span>
            </button>
          ) : null}
        </div>
      ) : null}
      {!live ? (
        <MessageActions
          tx={tx}
          idx={idx}
          content={msg.content}
          role="assistant"
          isMobile={isMobile}
          canFork={canFork}
          onFork={onFork}
          feedback={{ id: msg.id, helpful: msg.helpful, onFeedback }}
          {...turn}
        />
      ) : null}
    </div>
  );
});

export function KbSuggestions({ items, tx, onPick, mode = "kb", bot, harness }: {
  items: KbSuggestion[];
  tx: Tx;
  onPick: (q: string) => void;
  mode?: AiMode | "bot";
  bot?: AiBot;
  harness?: boolean;
}) {
  const heading = bot ? tx(`ถาม ${bot.name}`, `Ask ${bot.name}`) : mode === "kb"
    ? tx("ถามเรื่องนโยบาย คู่มือ และคำถามที่พบบ่อยของบริษัท", "Ask about company policies, manuals and FAQs")
    : tx("ถามผู้ช่วย AI", "Ask the AI assistant");
  let intro = tx("คำตอบขึ้นอยู่กับแหล่งข้อมูลและสิทธิ์ของคุณ", "Answers depend on the available sources and your permissions.");
  if (mode === "kb") {
    intro = tx("ค้นในคลังความรู้และดูแหล่งอ้างอิงเมื่อมี", "Search the knowledge base and view sources when available.");
  } else if (mode === "bot") {
    const sources = [
      bot?.rag_scope?.include_kb && tx("คลังความรู้", "the knowledge base"),
      !harness && bot?.rag_scope?.include_erp && "ERP",
    ].filter(Boolean).join(tx(" และ ", " and "));
    if (sources) intro = tx(
      `บอทนี้ตั้งค่าให้ค้นใน${sources} ผลลัพธ์ขึ้นอยู่กับสิทธิ์ของคุณ`,
      `This bot is configured to search ${sources}. Results depend on your permissions.`,
    );
  } else if (!harness) {
    intro = mode === "auto"
      ? tx("ระบบเลือกค้นในคลังความรู้หรือ ERP ตามคำถามและสิทธิ์ของคุณ", "The assistant selects the knowledge base or ERP based on your question and permissions.")
      : tx("ถามเกี่ยวกับข้อมูล ERP ตามสิทธิ์ของคุณ", "Ask about ERP data subject to your permissions.");
  }
  return (
    <div className="space-y-3 p-2" data-testid="kb-empty">
      <div className="cl-brand-mark text-sm font-bold">
        <BookOpen size={15} aria-hidden />
        <span>{heading}</span>
      </div>
      <p className="cl-page-sub">{intro}</p>
      {items.length > 0 ? (
        <ul className="cl-grid cl-kb-suggestions">
          {items.map((s) => (
            <li key={s.question}>
              <button
                type="button"
                className="cl-card text-left text-xs hover:border-[var(--ring)]"
                data-testid="kb-suggestion"
                data-wrap-ok
                onClick={() => onPick(s.question)}
              >
                {s.question}
              </button>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

// The PDF an earlier answer already scanned, to attach again on edit or regenerate without a second scan.
const scannedDoc = (m: ErpMessage): PreparedPdf | null => (m.ocr_id ? { kind: "pdf", name: m.doc ?? "PDF", pages: [], ocr_id: m.ocr_id } : null);
const preparedScanId = (file?: PreparedAttachment) => file?.kind === "pdf" ? file.ocr_id : undefined;

function chatDocument(user?: ChatItem) {
  if (user?.source !== "erp" || user.role !== "user" || user.ocr_unavailable || user.attachments?.length !== 1) return;
  const [file] = user.attachments;
  if (!file.content_type.startsWith("image/") && file.content_type !== "application/pdf") return;
  return { file, id: user.ocr_context_id ?? preparedScanId(preparedForResend(user.attachments)) };
}

// Only document turns acquire a display label. A typed line starting with 📎 is part of the question.
function questionText(user: ChatItem, reply?: ChatItem) {
  const scan = user.source === "erp" && !user.unsaved && reply?.role === "assistant"
    && reply.source === "erp" && (reply.image || reply.ocr_id);
  return scan ? stripAttachmentLabel(user.content) : user.content;
}

/**
 * The one AI chat (/ai page, top-bar side panel, phone tab). Knowledge questions are answered only
 * from published KB articles (cited, or refused with a helpdesk ticket); ERP data questions and
 * commands go to the harness chat under the user's own RBAC. Text, voice and a document image share
 * one composer and one thread. The only controls are attach, mic, send and แชทใหม่: the question
 * routes itself, memory and the administrator settings live under ตั้งค่า AI in the account menu,
 * and drafts to approve open from the home page's to-do list (/ai?approvals=1).
 */
type VoiceTarget = "chat" | "note";
type InterruptedQuestion = {
  id: string;
  text: string;
  source?: AiSource;
  files?: ChatItem["attachments"];
  image?: string;
  pdf?: PreparedPdf | null;
};
const voiceOffline = () => navigator.onLine === false || !onlineManager.isOnline();

interface AiComposerHandle {
  previewNote: (text: string) => void;
  setText: (text: string) => void;
  focus: () => void;
  hasDraft: () => boolean;
  isFocused: () => boolean;
}

const AiHistorySidebar = memo(function AiHistorySidebar({
  id,
  open,
  label,
  entries,
  activeKey,
  streamingKeys,
  tx,
  onOpen,
  botId,
  canErp,
}: {
  botId: string | null;
  canErp: boolean;
  id: string;
  open: boolean;
  label: string;
  entries: ChatHistoryEntry[];
  activeKey: string | null;
  streamingKeys: ReadonlySet<string>;
  tx: Tx;
  onOpen: (entry: ChatHistoryEntry) => void;
}) {
  return (
    <aside
      id={id}
      className={`cl-ai-sidebar cl-kb-history${open ? " is-open" : ""}`}
      aria-label={label}
      data-testid="ai-history-sidebar"
    >
      <p className="cl-kb-history-head">{tx("แชทล่าสุด", "Recent chats")}</p>
      {entries.length === 0 ? (
        <p className="cl-page-sub text-xs" data-testid="ai-history-empty">
          {tx("ยังไม่มีประวัติแชท", "No chat history yet")}
        </p>
      ) : (
        <ul className="cl-kb-history-list" data-testid="ai-history-list">
          {entries.map((entry) => {
            const active = entry.key === activeKey;
            const streaming = streamingKeys.has(entry.key);
            const itemLabel = entry.title || tx("แชทไม่มีชื่อ", "Untitled chat");
            return (
              <li key={entry.key} className="cl-kb-history-row">
                <button
                  type="button"
                  className={`cl-kb-history-btn${active ? " is-active" : ""}`}
                  aria-current={active ? "true" : undefined}
                  title={itemLabel}
                  data-testid="ai-history-item"
                  onClick={() => onOpen(entry)}
                >
                  {streaming ? (
                    <span
                      className="cl-ai-live-dot"
                      data-testid="chat-history-streaming-dot"
                      role="status"
                      aria-label={tx("กำลังตอบ", "Responding")}
                    />
                  ) : null}
                  <span className="cl-kb-history-title">{itemLabel}</span>
                </button>
                <ChatTime value={entry.updated_at} />
                <ChatActions entry={entry} botId={botId} canErp={canErp} streaming={streaming} />
              </li>
            );
          })}
        </ul>
      )}
    </aside>
  );
});

/** Whole seconds since recording started; 0 while idle. */
function useRecordingSeconds(recording: boolean) {
  const [seconds, setSeconds] = useState(0);
  useEffect(() => {
    if (!recording) return setSeconds(0);
    const startedAt = performance.now();
    const tick = setInterval(() => setSeconds(Math.floor((performance.now() - startedAt) / 1000)), 250);
    return () => clearInterval(tick);
  }, [recording]);
  return seconds;
}

const AiComposer = memo(function AiComposer({
  bots,
  canAttach,
  canScan,
  composerRef,
  correctionRef,
  resetKey,
  draftKey,
  erpDraftKey,
  canErp,
  image,
  pdf,
  placeholder,
  openingMic,
  recording,
  voiceReady,
  voiceNeedsMac,
  micDisabled,
  stopping,
  busy,
  aiNeedsMac,
  mode,
  tx,
  attachments,
  onRemoveAttachment,
  onToggleVoice,
  onCancelVoice,
  onOpenLive,
  onStop,
  onSubmit,
  onEmpty,
  onLeave,
}: {
  bots: AiBot[];
  canAttach: boolean;
  canScan: boolean;
  composerRef: RefObject<AiComposerHandle | null>;
  correctionRef: RefObject<ChatReceiptHandle | null>;
  resetKey: string;
  /** Unsent text is kept per chat, so leaving the page and coming back finds it again. */
  draftKey: string;
  erpDraftKey: string | null;
  canErp: boolean;
  image: string | null;
  pdf: PreparedPdf | null;
  placeholder: string;
  openingMic: boolean;
  recording: VoiceTarget | null;
  voiceReady: boolean;
  voiceNeedsMac: boolean;
  micDisabled: boolean;
  stopping: boolean;
  busy: boolean;
  aiNeedsMac: boolean;
  mode: AiMode;
  tx: Tx;
  attachments: ReturnType<typeof useChatAttachments>;
  onRemoveAttachment: () => void;
  onToggleVoice: (target?: VoiceTarget) => void;
  onCancelVoice: () => void;
  onOpenLive: () => void;
  onStop: () => void;
  onSubmit: (q: string) => void;
  onEmpty: () => void;
  onLeave?: () => void;
}) {
  const [question, setQuestion] = useState(() => readDraft(draftKey));
  const questionRef = useRef(question);
  questionRef.current = question;
  const draftKeyRef = useRef(draftKey);
  const put = (next: string) => {
    questionRef.current = next;
    setQuestion(next);
    writeDraft(draftKeyRef.current, next);
  };
  // A first KB answer can give the same ERP thread a new draft key while the user is still typing.
  useLayoutEffect(() => {
    const old = draftKeyRef.current;
    if (old === draftKey) return;
    draftKeyRef.current = draftKey;
    if ((old.endsWith("|new") || old === erpDraftKey) && !readDraft(draftKey)) {
      writeDraft(old, "");
      writeDraft(draftKey, questionRef.current);
    } else {
      questionRef.current = readDraft(draftKey);
      setQuestion(questionRef.current);
    }
  }, [draftKey, erpDraftKey]);
  const recSeconds = useRecordingSeconds(!!recording);
  const micLabel = openingMic ? tx("ยกเลิกการเปิดไมค์", "Cancel microphone access")
    : recording === "note" ? tx("หยุดและตรวจบันทึกเสียง", "Stop and review the voice note")
    : recording ? tx("หยุดและส่งให้ AI", "Stop and send to AI") : tx("พูดแล้วส่งให้ AI", "Speak and send to AI");
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const cameraInputRef = useRef<HTMLInputElement>(null);
  const imageInputRef = useRef<HTMLInputElement>(null);
  const flowInputRef = useRef<HTMLInputElement>(null);
  const flowCameraRef = useRef<HTMLInputElement>(null);
  const [template, setTemplate] = useState(templates[0]);
  const mobile = useIsMobileViewport();
  const [mention, setMention] = useState<number | null>(null);
  const { open: plusOpen, setOpen: setPlusOpen, trigger: plusRef, menu: plusMenu, close: closePlus } = useChatMenu(mobile, true, mention !== null);
  const choose = () => {
    setPlusOpen(false);
    if (mention !== null) put(question.slice(0, mention) + question.slice(mention + 1));
    setMention(null);
  };
  const [scanning, setScanning] = useState(false);
  const flows = useComposerFlows();
  useLayoutEffect(() => {
    if (!canScan) {
      flows.dismiss();
      setScanning(false);
    }
  }, [canScan, flows.dismiss]);
  const [transcript, setTranscript] = useState("");
  const hasDraft = question.trim().length > 0;
  const showSend = hasDraft || !!image || !!pdf || attachments.slots.length > 0;
  useEffect(() => (hasDraft ? holdReload() : undefined), [hasDraft]);
  const prevResetKey = useRef(resetKey);
  useEffect(() => {
    if (prevResetKey.current === resetKey) return;
    prevResetKey.current = resetKey;
    flows.dismiss();
    setTranscript("");
    setPlusOpen(false);
    setScanning(false);
  }, [resetKey, flows.dismiss]);
  // Grows the box with its text up to the CSS max-height; browsers with field-sizing do it without this.
  useLayoutEffect(() => {
    const el = inputRef.current;
    if (!el?.style) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, [question]);
  useImperativeHandle(
    composerRef,
    () => ({
      previewNote: setTranscript,
      setText: (text: string) => {
        setTranscript("");
        put(text);
      },
      focus: () => inputRef.current?.focus(),
      hasDraft: () => questionRef.current.trim().length > 0,
      isFocused: () => inputRef.current === document.activeElement,
    }),
    [],
  );
  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    onSubmit(questionRef.current);
  };
  const handleKeyDown = (e: ReactKeyboardEvent<HTMLTextAreaElement>) => {
    if (!composerEnterSends(e, isMobileOrTouchInput())) return;
    e.preventDefault();
    e.currentTarget.form?.requestSubmit();
  };
  const onAttachment = (e: ChangeEvent<HTMLInputElement>) => {
    if (e.target.files) attachments.add(e.target.files);
    e.target.value = "";
  };
  const onFlowFile = (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (file) {
      setScanning(false);
      void flows.runFile(file, template);
    }
  };
  const card = flows.card;
  return (
    <>
      {scanning && <section className="cl-aio-card">
        <TemplatePicker value={template} onChange={setTemplate}/>
        <div className="ob-actions">
          <button className="cl-btn" type="button" onClick={() => setScanning(false)}>{tx("ยกเลิก", "Cancel")}</button>
          <button className="cl-btn" type="button" onClick={() => flowCameraRef.current?.click()}>
            <Camera size={16} aria-hidden />{tx("ถ่ายรูป", "Take photo")}
          </button>
          <button className="cl-btn cl-btn-primary" type="button" onClick={() => flowInputRef.current?.click()}>
            <ScanLine size={16}/>{tx("เลือกเอกสาร", "Choose document")}
          </button>
        </div>
      </section>}
      {card?.kind === "pending" ? (
        <p className="cl-aio-note" role="status" data-testid="composer-flow-pending">
          {tx("กำลังสแกนเอกสาร...", "Scanning the document...")}
          <button type="button" className="cl-btn" onClick={flows.dismiss}>{tx("ยกเลิก", "Cancel")}</button>
        </p>
      ) : card?.kind === "error" ? (
        <div className="cl-auth-alert text-xs" role="alert" data-testid="composer-flow-error">
          {card.text}
          <button type="button" className="cl-btn" aria-label={tx("ปิด", "Dismiss")} onClick={flows.dismiss}><X size={15} /></button>
        </div>
      ) : card?.kind === "ocr" ? (
        <OcrResultCard result={card.result} preview={card.preview} template={card.template} onDismiss={flows.dismiss} onLeave={onLeave} correctionRef={correctionRef}
          onChat={text => {
            put(questionRef.current ? questionRef.current + "\n" + text : text);
            flows.dismiss();
            inputRef.current?.focus();
          }}/>
      ) : null}
      {transcript && <>
        <p className="cl-aio-note max-h-32 overflow-auto whitespace-pre-wrap" data-testid="composer-note-preview">{transcript}</p>
        <TranscriptCard key={transcript} text={transcript} onDismiss={() => setTranscript("")} />
      </>}
      {(openingMic || recording) && <div className="cl-chat-note" role="status">
        {openingMic ? tx("กำลังเปิดไมค์…", "Opening microphone…")
          : recording === "note" ? tx("กำลังฟัง… หยุดเพื่อตรวจบันทึกก่อนเก็บเข้าคลัง", "Listening… Stop to review the note before saving.")
          : tx(`กำลังฟัง… หยุดเพื่อส่งคำพูดให้ AI โดยไม่แนบไฟล์ ส่งอัตโนมัติเมื่อครบ ${VOICE_MAX_MS / 1000} วินาที`, `Listening… Stop to send to AI without files. Sends automatically after ${VOICE_MAX_MS / 1000} seconds.`)}
        <button type="button" className="cl-btn" data-testid="composer-cancel-voice" onClick={onCancelVoice}>{tx("ยกเลิก", "Cancel")}</button>
      </div>}
      <div className="cl-composer-files">
        <AttachmentStrip key={resetKey} draft={attachments}/>
      </div>
      {!attachments.slots.length && (image || pdf) ? (
        <div className="cl-row text-xs" data-testid="ai-image-attached">
          <ImageIcon size={14} aria-hidden />
          <span className="min-w-0 wrap-anywhere">
            {pdf
              ? `${tx("แนบ PDF แล้ว", "PDF attached")}: ${pdf.name}${pdf.pages.length ? ` · ${pdf.pages.length} ${tx("หน้า", pdf.pages.length === 1 ? "page" : "pages")}` : ""}`
              : tx("แนบรูปเอกสารแล้ว · ตรวจสอบก่อนบันทึก", "Document image attached · review before saving")}
          </span>
          <button
            type="button"
            className="cl-btn px-2"
            aria-label={tx("เอาไฟล์ออก", "Remove the file")}
            onClick={onRemoveAttachment}
          >
            <X size={13} aria-hidden />
          </button>
        </div>
      ) : null}
      <form onSubmit={handleSubmit} className="cl-row cl-ai-composer cl-ai-composer-shell"
        onDragOver={e => e.preventDefault()}
        onDrop={e => { e.preventDefault(); attachments.add(e.dataTransfer.files); }}
        onPaste={e => {
          if (e.clipboardData.files.length) {
            e.preventDefault();
            attachments.add(e.clipboardData.files);
          }
        }}>
          <div className="cl-composer-plus-wrap">
            {canAttach && <>
              <input ref={imageInputRef} type="file" accept={FILE_ACCEPT} multiple hidden data-testid="ai-image-input" onChange={onAttachment} />
              <input ref={cameraInputRef} type="file" accept="image/*" capture="environment" hidden data-testid="ai-camera-input" onChange={onAttachment} />
            </>}
            {canScan && <>
              <input ref={flowCameraRef} type="file" accept="image/*" capture="environment" hidden onChange={onFlowFile} data-testid="composer-camera-input" />
              <input ref={flowInputRef} type="file" accept={ATTACH_ACCEPT} hidden onChange={onFlowFile} data-testid="composer-flow-input" />
            </>}
            <button
              ref={plusRef}
              type="button"
              className="cl-btn cl-composer-round"
              aria-label={tx("ไฟล์แนบและตัวเลือกแชท", "Attachments and chat options")}
              aria-haspopup="menu"
              aria-expanded={plusOpen}
              data-testid="composer-plus"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => {
                if (plusOpen) return closePlus();
                window.dispatchEvent(new Event(closeChatMenus));
                setMention(null);
                setPlusOpen(true);
                (document.activeElement as HTMLElement | null)?.blur?.();
              }}
            >
              <Plus size={18} aria-hidden />
            </button>
            {plusOpen ? (
              <ShellPortal>
                <div className="cl-composer-backdrop" aria-hidden onClick={closePlus} />
                <div
                  ref={plusMenu}
                  className="cl-tools-sheet"
                  role="menu"
                  aria-label={tx("ไฟล์แนบและตัวเลือกแชท", "Attachments and chat options")}
                  data-testid="composer-plus-menu"
                >
                  <AllowedToolsSheet bots={bots} canAttach={canAttach} canScan={canScan} voiceDisabled={!voiceReady || micDisabled || openingMic || !!recording}
                    onCamera={() => { choose(); cameraInputRef.current?.click(); }}
                    onImage={() => { choose(); imageInputRef.current?.click(); }}
                    onOcr={() => { choose(); flows.dismiss(); setScanning(true); }}
                    onVoice={() => { choose(); onToggleVoice("note"); }}
                    onBot={id => { choose(); setActiveBotId(id); }} />
                </div>
              </ShellPortal>
            ) : null}
          </div>
        <textarea
          name="kb_question"
          className="cl-input flex-1 cl-composer-text"
          aria-label={tx("คำถาม", "Question")}
          placeholder={placeholder}
          ref={inputRef}
          rows={1}
          value={question}
          onChange={(e) => {
            const { value, selectionStart } = e.target;
            put(value);
            const caret = selectionStart ?? value.length;
            if (/(?:^|\s)@$/.test(value.slice(0, caret))) {
              if (!plusOpen) window.dispatchEvent(new Event(closeChatMenus));
              setMention(caret - 1);
              setPlusOpen(true);
            } else if (plusOpen) {
              setPlusOpen(false);
              setMention(null);
            }
            if (!value.trim()) {
              setTranscript("");
              onEmpty();
            }
          }}
          onKeyDown={handleKeyDown}
          maxLength={2000}
          data-testid="kb-input"
        />
        <button type="button" className={`cl-btn cl-composer-round${recording ? " is-recording" : ""}`}
          aria-label={micLabel}
          aria-pressed={!!recording} disabled={(!voiceReady || micDisabled) && !recording}
          title={voiceNeedsMac ? tx(VOICE_NEEDS_MAC_TH, VOICE_NEEDS_MAC_EN) : micLabel}
          data-testid="composer-mic" onMouseDown={(e) => e.preventDefault()}
          onClick={() => { onToggleVoice(); inputRef.current?.blur?.(); }}>
          {openingMic ? <X size={15} aria-hidden /> : recording ? <Square size={15} aria-hidden /> : <Mic size={17} aria-hidden />}
        </button>
        {recording ? (
          <span className="cl-row text-xs" role="timer" aria-label={tx("เวลาอัดเสียง", "Recording time")} data-testid="composer-rec-timer">
            <span className="inline-block size-2 rounded-full bg-red-600 animate-pulse motion-reduce:animate-none" aria-hidden />
            {`${String(Math.floor(recSeconds / 60)).padStart(2, "0")}:${String(recSeconds % 60).padStart(2, "0")}`}
          </span>
        ) : null}
        {stopping ? (
          <button
            type="button"
            className="cl-btn cl-ai-stop-btn cl-composer-round"
            aria-label={tx("หยุด", "Stop")}
            title={tx("หยุด", "Stop")}
            onClick={onStop}
            data-testid="ai-stop"
          >
            <Square size={14} aria-hidden />
          </button>
        ) : showSend ? (
          <button
            type="submit"
            onMouseDown={(e) => e.preventDefault()}
            className="cl-btn cl-btn-primary cl-ai-send-btn cl-composer-round"
            aria-label={tx("ส่งคำถาม", "Send question")}
            title={tx("ส่งคำถาม", "Send question")}
            disabled={attachments.uploading || (!question.trim() && !image && !pdf && !attachments.files.length) || busy || (aiNeedsMac && card?.kind !== "ocr" && (attachments.source ?? routeQuestion(question, mode, canErp)) === "kb" && !image && !pdf && !staffTaskFor(question))}
            data-testid="kb-send"
          >
            <ArrowUp size={16} aria-hidden />
          </button>
        ) : (
          <button type="button" className="cl-btn cl-composer-round cl-composer-live" data-testid="composer-live-voice"
            aria-label={tx("สนทนาด้วยเสียง", "Live voice")} disabled={!voiceReady || micDisabled || busy}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => { onOpenLive(); inputRef.current?.blur?.(); }}>
            <AudioLines size={18} aria-hidden />
          </button>
        )}
      </form>
    </>
  );
});

interface AiChatProps {
  variant?: "page" | "panel";
  onClose?: () => void;
  seedPrompt?: string | null;
  /** Prompts handed over from an ERP page ask about that page's data; the home box lets the chat route. */
  seedMode?: AiMode;
  /** The home ask box: send the prompt at once, as a new conversation, instead of filling the box. */
  seedSend?: boolean;
  onSeedConsumed?: () => void;
  contextHint?: string;
}

export default function AiChat(props: AiChatProps) {
  const selectedId = useActiveBotId();
  const { ready, session } = useAuthSession();
  const access = useAccess();
  const { locale } = useI18n();
  const canListBots = ready && (session?.bot_only_mode || !!access.customTabs || access.can("assistant"));
  const bots = useQuery({
    queryKey: botsQueryKey, queryFn: listBots, staleTime: 30_000, retry: false,
    enabled: canListBots,
  });
  const items = bots.data?.items ?? [];
  let botId = selectedId;
  if (session?.bot_only_mode) {
    if (bots.isError) return <button className="cl-btn min-h-11" onClick={() => void bots.refetch()}>{locale === "th" ? "โหลดบอทอีกครั้ง" : "Retry loading bots"}</button>;
    if (!bots.isSuccess) return <p role="status">{locale === "th" ? "กำลังโหลด…" : "Loading…"}</p>;
    const assigned = resolveActiveBot(items, selectedId);
    if (!assigned) return <BotAssignmentEmpty />;
    botId = assigned.id;
  }
  // A disabled or failed list query can still hold the last successful response.
  const currentBots = canListBots && session?.authenticated === true
    && bots.isSuccess && (!selectedId || selectedId === botId)
    && (!session.org_id || bots.data.org_id === session.org_id);
  const showPanelIdentity = props.variant === "panel" && currentBots && bots.fetchStatus === "idle";
  return <BotChat key={JSON.stringify([botId, chatScope(session), session?.session_id])} activeBotId={botId} bots={items} currentBots={currentBots} showPanelIdentity={showPanelIdentity} {...props} />;
}

function BotChat({
  variant = "page",
  onClose,
  seedPrompt,
  seedMode,
  seedSend,
  onSeedConsumed,
  contextHint,
  activeBotId,
  bots,
  currentBots,
  showPanelIdentity,
}: AiChatProps & { activeBotId: string | null; bots: AiBot[]; currentBots: boolean; showPanelIdentity: boolean }) {
  const { locale, routeTitle } = useI18n();
  const tx = useCallback<Tx>((th, en) => (locale === "th" ? th : en), [locale]);
  const { ready, session } = useAuthSession();
  const scope = chatScope(session);
  const access = useAccess();
  const canErp = access.can("assistant");
  // Storage checks the actual module grants, including for admins. OCR preparation need not store a file.
  const signedIn = ready && session?.authenticated === true;
  const grants = session?.permissions;
  const canAttach = signedIn && !access.auditor && (Array.isArray(grants)
    ? grants.includes("assistant:access") && grants.includes("assistant:create") : access.full);
  const canScan = signedIn && !session.bot_only_mode && access.customTabs?.length !== 0
    && (canAttach || (Array.isArray(grants) && (grants.includes("documents:access") || grants.includes("ocr:access"))));
  const harness = access.harness;
  const admin = access.full;
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const page = variant === "page";
  const search = useSearch({ strict: false }) as { article?: unknown; voice?: unknown; approvals?: unknown };

  const activeBot = resolveActiveBot(bots, activeBotId);
  // The resolver's fallback may be unrelated to the conversation's actual bot ID.
  const panelBot = showPanelIdentity && activeBotId && activeBot?.id === activeBotId && !activeBot.archived_at
    && (!session?.org_id || !activeBot.org_id || activeBot.org_id === session.org_id) ? activeBot : null;
  const { kbKey, erpKey, orderKey } = chatKeys(activeBotId, scope);
  const snapshotKey = chatSnapshotKey(activeBotId);
  const streamSnap = useChatStreamSnapshot();
  const [conversationId, setConversationId] = useState<string | null>(() => (seedPrompt && seedSend ? null : readStored(kbKey)));
  const [erpConversationId, setErpConversationId] = useState<string | null>(() => (seedPrompt && seedSend ? null : readStored(erpKey)));
  const [viewedRunKey, setViewedRunKey] = useState<string | null>(() =>
    seedPrompt && seedSend ? null : (findActiveRunByConv(conversationId, erpConversationId, activeBotId, scope)?.runKey ?? null),
  );
  const viewedRunKeyRef = useRef<string | null>(viewedRunKey);
  viewedRunKeyRef.current = viewedRunKey;
  const viewRun = (key: string | null) => {
    viewedRunKeyRef.current = key;
    setViewedRunKey(key);
    setChatView(activeBotId, scope, key);
  };
  const orderRef = useRef(seedPrompt && seedSend ? "" : (readStored(orderKey) ?? ""));
  // The drawer and /ai hand the thread on screen to each other through the query cache (see ChatSnapshot).
  const [snapshot] = useState(() => {
    const cached = matchingSnapshot(queryClient.getQueryData<ChatSnapshot<ChatItem>>(snapshotKey), conversationId, erpConversationId, orderRef.current);
    return needsFileCheck(cached?.messages) ? null : cached;
  });
  const [hydrated, setHydrated] = useState(viewedRunKey !== null || !!snapshot);
  const [loadingThread, setLoadingThread] = useState(false);
  const [messages, setMessages] = useState<ChatItem[]>(() => snapshot?.messages ?? []);
  // A cancelled route or an edit already cut on the server must never enter history or the next request.
  const [interrupted, setInterrupted] = useState<InterruptedQuestion[]>([]);
  const activeRun = viewedRunKey ? getRunFromSnapshot(streamSnap, viewedRunKey) : null;
  const activeRunRunning = isRunActive(activeRun);
  const displayedMessages = activeRun ? activeRun.messages : messages;
  const source = activeRun?.source ?? displayedMessages.at(-1)?.source;
  const timer = useWorkflowTimer({
    workflow_key: source === "erp" ? "erp_report_lookup" : "kb_policy_lookup",
    mode: "obserp_ai", bot_id: activeBot?.id ?? activeBotId ?? undefined,
  });
  const activeKbId = activeRun?.kbConversationId ?? conversationId;
  const activeErpId = activeRun?.erpConversationId ?? erpConversationId;
  const erpDraftKey = activeErpId && chatDraftKey(scope, activeBotId, `erp:${activeErpId}`);
  const draftKey = activeKbId ? chatDraftKey(scope, activeBotId, `kb:${activeKbId}`) : erpDraftKey || chatDraftKey(scope, activeBotId, "new");
  const draftKeyRef = useRef(draftKey);
  draftKeyRef.current = draftKey;
  const messagesRef = useRef(displayedMessages);
  messagesRef.current = displayedMessages;
  const conversationIdRef = useRef(activeKbId);
  conversationIdRef.current = activeKbId;
  const erpConversationIdRef = useRef(activeErpId);
  erpConversationIdRef.current = activeErpId;
  const composerRef = useRef<AiComposerHandle | null>(null);
  const correctionRef = useRef<ChatReceiptHandle | null>(null);
  const threadLoadRef = useRef(0);
  const openingHistoryKey = useRef("");
  const [mode, setMode] = useState<AiMode>("auto");
  const [staffTask, setStaffTask] = useState<{ key: StaffTask; draft?: string } | null>(null);
  const erpBot = currentBots && activeBot?.id && !activeBot.archived_at && activeBot.org_id === session?.org_id
    && (activeBotId ? activeBot.id === activeBotId : activeBot.is_system_default) && activeBot.rag_scope?.include_erp === true;
  const staffChat = !!(erpBot && ready && canErp && mode !== "kb" && session?.surface_mode === "full"
    && !session.bot_only_mode && session.org_id?.trim() && session.user_id?.trim() && session.session_id?.trim()
    && Array.isArray(session.permissions) && (!admin || readAiAdminSettings().scope === "erp"));
  const staffScope = useMemo(() => JSON.stringify([session && workScope(session), session?.effective_tabs,
    staffChat, activeBot?.id, activeBot?.revision, mode, contextHint]),
  [session, staffChat, activeBot?.id, activeBot?.revision, mode, contextHint]);
  const attachments = useChatAttachments(activeBotId, activeErpId, activeKbId, canErp);
  const [legacyImage, setImage] = useState<string | null>(null);
  const [legacyPdf, setPdf] = useState<PreparedPdf | null>(null);
  const image = attachments.prepared?.kind === "image" ? attachments.prepared.original ?? attachments.prepared.dataUrl : attachments.slots.length ? null : legacyImage;
  const pdf = attachments.prepared?.kind === "pdf" ? attachments.prepared : attachments.slots.length ? null : legacyPdf;
  const canKeepFile = canAttach || (signedIn && canErp && !!preparedScanId(attachments.prepared));
  const articleId = page && (typeof search.article === "string" || typeof search.article === "number")
    ? String(search.article).trim() || null : null;
  const showApprovals = page && String(search.approvals ?? "") === "1";
  const [stagedInChat, setStagedInChat] = useState(false);
  const [runError, setRunError] = useState<ActiveChatRun["error"]>(null);
  const [erpError, setErpError] = useState<string | null>(null);
  // A refused file: only its sentence is shown, with no error prefix, code or status.
  const [erpRefusal, setErpRefusal] = useState<string | null>(null);
  const [cutting, setCutting] = useState("");
  const cuttingSession = useRef<object | null>(null);
  const [forking, setForking] = useState(false);
  const [historyOpen, setHistoryOpen] = useState(() => page && railFits());
  // Picking a chat or starting one closes the history only where it covers the chat.
  const closeHistoryOverlay = () => {
    if (!(page && railFits())) setHistoryOpen(false);
  };
  const historyId = useId();
  const busyRef = useRef(false);
  const kbAbortRef = useRef<AbortController | null>(null);
  const handoffAbort = useRef<AbortController | null>(null);
  const voiceAbortRef = useRef<AbortController | null>(null); // a voice answer must not land in the next chat
  const [showScrollDown, setShowScrollDown] = useState(false);
  const streamRef = useRef<HTMLDivElement>(null);
  const nearBottomRef = useRef(true);
  const dragStart = useRef<number | null>(null);
  const [voiceReady, setVoiceReady] = useState(false);
  const [voiceNeedsMac, setVoiceNeedsMac] = useState(false);
  const [aiNeedsMac, setAiNeedsMac] = useState(false);
  const [openingMic, setOpeningMic] = useState(false);
  const [recording, setRecording] = useState<VoiceTarget | null>(null);
  const [voiceNote, setVoiceNote] = useState<string | null>(null);
  const attachmentDenied = canScan
    ? tx("บัญชีนี้แนบไฟล์ไม่ได้ หากต้องการอ่านเอกสาร เลือก + แล้วกดสแกนเอกสาร", "You cannot attach files. To read a document, choose + and Scan document.")
    : tx("บัญชีนี้แนบไฟล์ไม่ได้ กรุณาพิมพ์คำถามหรือติดต่อผู้ดูแลระบบ", "You cannot attach files. Type your question or contact your administrator.");
  const addFiles = useStable((files: FileList) => {
    if (!files.length) return;
    if (!canAttach) return setVoiceNote(attachmentDenied);
    attachments.add(files);
  });
  useLayoutEffect(() => {
    if (!canKeepFile && attachments.slots.length) {
      attachments.clear();
      setVoiceNote(attachmentDenied);
    }
  }, [canKeepFile, attachments, attachmentDenied]);
  const recorderRef = useRef<MediaRecorder | null>(null);
  // A link can suggest voice, but cannot authorize recording and sending.
  const voiceAskedRef = useRef(page && voiceRequested(search));
  const cannotArm = tx(VOICE_CANNOT_ARM_TH, "Check your microphone and access in Settings, then retry.");
  const giveUpVoice = () => {
    if (!voiceAskedRef.current) return;
    voiceAskedRef.current = false;
    setVoiceNote(cannotArm);
  };

  useEffect(() => {
    void warmChatModel();
  }, []);

  useEffect(() => {
    // Drop the parameter so a reload or Back does not re-arm the mic.
    if (page && voiceRequested(search)) void navigate({ to: "/ai", search: withoutVoiceParam(search) as never, replace: true });
  }, []);

  const [pendingSend, setPendingSend] = useState<string | null>(null);
  useEffect(() => {
    if (!seedPrompt) return;
    if (seedSend) {
      newChat();
      setMode("auto");
      setPendingSend(seedPrompt);
    } else {
      composerRef.current?.setText(seedPrompt);
      setMode(canErp ? (seedMode ?? "erp") : "auto");
    }
    onSeedConsumed?.();
  }, [seedPrompt, seedMode, seedSend, onSeedConsumed, canErp]); // newChat is recreated every render

  // The chat on screen (item 271): every send, route, scan, picked file and paused question carries the session it
  // started in and acts only while that session is live. New Chat, a closed panel and sign-out (AuthGate unmounts the
  // panel) end it whole: its paused questions and clips are dropped, its requests aborted.
  const sessionRef = useRef<object>({});
  const chatNow = () => sessionRef.current;
  const inChat = (chat?: object) => chat === sessionRef.current;
  const endSession = () => {
    const old = sessionRef.current;
    sessionRef.current = {};
    handoffAbort.current?.abort();
    handoffAbort.current = null;
    if (openRef.current) {
      setInterrupted([]);
      ocrHandoff.reset();
    }
    const paused = queryClient.getMutationCache();
    paused.findAll({ predicate: (m) => m.state.isPaused && (m.state.context as { chat?: object } | undefined)?.chat === old }).forEach((m) => paused.remove(m));
  };

  const openRef = useRef(false); // false once the panel has closed: a closed panel starts no recording
  useLayoutEffect(() => {
    openRef.current = true;
    return () => {
      openRef.current = false;
      // Background ChatStreamStore runs survive unmount so closing the drawer or switching pages never aborts an answer.
      endSession();
      kbAbortRef.current?.abort();
      voiceAbortRef.current?.abort();
    };
  }, []);

  const appendOrder = (source: AiSource) => {
    orderRef.current = (orderRef.current + (source === "kb" ? "k" : "e")).slice(-400);
    writeStored(orderKey, orderRef.current);
  };

  const discardFileThread = (source: AiSource, id: string) => {
    queryClient.removeQueries({ queryKey: chatThreadCacheKey(source, id, activeBotId), exact: true });
    // A generated title may quote the same attachment.
    const queryKey = historyListQuery(canErp, activeBotId).queryKey;
    queryClient.setQueryData<ChatHistoryEntry[]>(queryKey, rows => rows?.filter(row => row.key !== `${source}:${id}`));
    void queryClient.invalidateQueries({ queryKey });
  };
  useLayoutEffect(() => {
    if (hydrated) return;
    const cached = queryClient.getQueryData<ChatSnapshot<ChatItem>>(snapshotKey);
    const files = needsFileCheck(cached?.messages);
    if (files) queryClient.removeQueries({ queryKey: snapshotKey, exact: true });
    for (const [source, id] of [["kb", conversationId], ["erp", erpConversationId]] as const) {
      if (id && ((files && cached?.[source] === id) || needsFileCheck(queryClient.getQueryData(chatThreadCacheKey(source, id, activeBotId)))))
        discardFileThread(source, id);
    }
  }, [hydrated, conversationId, erpConversationId, activeBotId, queryClient]);
  const history = useQuery({
    queryKey: ["ai-chat", "restore", canErp, activeBotId],
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const kbId = readStored(kbKey);
      const read = { kb: kbId, erp: readStored(erpKey) };
      let erpId = read.erp;
      // A stored ERP chat without a KB id is a chat with no KB turns yet: the server's newest KB conversation is
      // another chat's. Only an empty store (a new iOS origin) asks the server for it.
      const draft = !kbId && !erpId ? readPending(activeBotId, null, scope) : null;
      const kbPending = kbId && readPending(activeBotId, kbId, scope);
      const kb = kbPending
        ? { id: kbId, messages: await loadKbConversation(kbId, activeBotId).catch(() => []) }
        : kbId || (!erpId && !draft) ? await restoreKbConversation(kbId, activeBotId) : null;
      let erp: ChatItem[] = [];
      if (canErp && erpId) {
        const conv = await fetchAIConversation(erpId, activeBotId).catch(() => null);
        if (conv) erp = (conv.messages ?? []).map((m, i) => ({ ...m, source: "erp", id: `${conv.id}-${i}`, saved: true }));
        else if (!readPending(activeBotId, erpId, scope)) erpId = null;
      }
      signal.throwIfAborted();
      const kbMessages = (kb?.messages ?? []).map(m => ({ ...m, source: "kb" as const }));
      return {
        kbId: kb?.id ?? null, erpId, read,
        kb: kb || draft?.source === "kb" ? recoverPending(kbMessages, activeBotId, kb?.id ?? null, scope, "kb") : [],
        erp: canErp && (erpId || draft?.source === "erp") ? recoverPending(erp, activeBotId, erpId, scope, "erp") : [],
      };
    },
    // Only a text snapshot can bypass the server on reopen.
    enabled: ready && !hydrated,
    refetchOnMount: "always",
    retry: false,
  });

  useEffect(() => {
    // Paused and failed reads may still carry the last successful response.
    if (hydrated || !history.isFetchedAfterMount || !history.isSuccess || history.fetchStatus !== "idle") return;
    const { kb, kbId, erpId, erp, read } = history.data;
    // A restore read before New Chat (here or in a closed instance) describes a chat the store no longer holds.
    if (read.kb !== readStored(kbKey) || read.erp !== readStored(erpKey)) {
      void history.refetch();
      return;
    }
    writeStored(kbKey, kbId);
    setConversationId(kbId);
    writeStored(erpKey, erpId);
    setErpConversationId(erpId);
    const merged = interleaveTurns<ChatItem>(kb, erp, orderRef.current);
    if (kbId && kb.length) queryClient.setQueryData(chatThreadCacheKey("kb", kbId, activeBotId), kb);
    if (erpId && erp.length) queryClient.setQueryData(chatThreadCacheKey("erp", erpId, activeBotId), erp);
    setMessages(merged);
    setHydrated(true);
  }, [history.data, history.isFetchedAfterMount, history.isSuccess, history.fetchStatus, hydrated, queryClient]);

  // The drawer asks for the list only when its history opens; /ai shows the rail (or its toggle count) at once.
  const historyList = useQuery({ ...historyListQuery(canErp, activeBotId), enabled: ready && (page || historyOpen) });

  const refreshHistoryList = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: historyListQuery(canErp, activeBotId).queryKey });
  }, [queryClient, canErp, activeBotId]);

  const upsertHistoryCache = useCallback(
    (entry: ChatHistoryEntry, bump = true) => {
      const key = historyListQuery(canErp, activeBotId).queryKey;
      const updatedAt = queryClient.getQueryState(key)?.dataUpdatedAt ?? 0;
      queryClient.setQueryData<ChatHistoryEntry[]>(
        key,
        (prev) => upsertHistoryEntry(prev, entry, bump),
        { updatedAt },
      );
    },
    [canErp, queryClient, activeBotId],
  );

  const suggestions = useQuery({
    queryKey: ["kb", "suggestions"],
    queryFn: fetchKbSuggestions,
    enabled: ready,
    staleTime: 60_000,
    retry: false,
  });

  const article = useQuery({
    queryKey: ["kb", "article", articleId, scope, session?.session_id],
    queryFn: async ({ signal }) => {
      const result = await fetchKbArticle(articleId!);
      signal.throwIfAborted();
      if (result.id !== articleId || !result.body.trim()) throw new Error("Invalid article response");
      return result;
    },
    enabled: ready && articleId !== null,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
  const articleSettled = ready && article.fetchStatus === "idle";
  const articleData = articleSettled && article.isSuccess ? article.data : null;
  const retryArticle = !(article.error instanceof HttpError) || article.error.status >= 500 ||
    article.error.status === 408 || article.error.status === 429;

  const unansweredRef = useRef<{ id: string; chat: object } | null>(null);
  // Offline-queued KB sends stay on React Query mutation so TanStack pauses while offline and drops on session switch.
  const ask = useMutation({
    retry: false,
    mutationFn: ({ q, files, signal }: { q: string; files?: ChatItem["attachments"]; signal: AbortSignal }) => {
      signal.throwIfAborted();
      return streamKbAsk(q, conversationIdRef.current, {}, signal, activeBotId, files);
    },
    onMutate: ({ q, files, signal }) => {
      if (signal.aborted) return;
      nearBottomRef.current = true;
      appendOrder("kb");
      const id = `local-${Date.now()}`;
      setMessages((prev) => [...prev, { id, role: "user", content: q, source: "kb", attachments: files, voice: false }]);
      composerRef.current?.setText("");
      return { chat: chatNow(), id };
    },
    onSuccess: (res, { q, signal }, ctx) => {
      if (signal.aborted || !inChat(ctx?.chat)) return;
      setConversationId(res.conversation_id);
      writeStored(kbKey, res.conversation_id);
      const reply: ChatItem = { ...askResponseToMessage(res), source: "kb" };
      setMessages((prev) => {
        const next = [...prev.map(m => m.id === ctx?.id ? { ...m, created_at: res.user_created_at } : m), reply];
        const kbOnly = next.filter((m): m is KbMessage & { source: "kb" } => m.source === "kb");
        queryClient.setQueryData(chatThreadCacheKey("kb", res.conversation_id, activeBotId), kbOnly);
        return next;
      });
      upsertHistoryCache({
        key: `kb:${res.conversation_id}`,
        source: "kb",
        id: res.conversation_id,
        title: q.slice(0, 60),
        updated_at: res.created_at,
      });
      refreshHistoryList();
    },
    onError: (err, { signal }, ctx) => {
      if (signal.aborted || !ctx || !inChat(ctx.chat)) return;
      const needsMac = askNeedsMac(err);
      if (isAiBusy(err) || needsMac) {
        setMessages(prev => prev.map(m => m.id === ctx.id ? { ...m, unsaved: true } : m));
      }
      if (!needsMac) return;
      unansweredRef.current = ctx;
      setAiNeedsMac(true);
    },
  });

  // Sync the currently viewed background run into local state and localStorage pointers (never for detached runs).
  useEffect(() => {
    if (!activeRun || !viewedRunKeyRef.current) return;
    if (activeRun.runKey !== viewedRunKey) {
      viewRun(activeRun.runKey);
    }
    if (activeRun.kbConversationId && activeRun.kbConversationId !== conversationId) {
      setConversationId(activeRun.kbConversationId);
      writeStored(kbKey, activeRun.kbConversationId);
    }
    if (activeRun.erpConversationId && activeRun.erpConversationId !== erpConversationId) {
      setErpConversationId(activeRun.erpConversationId);
      writeStored(erpKey, activeRun.erpConversationId);
    }
    if (activeRun.turnOrder && activeRun.turnOrder !== orderRef.current) {
      orderRef.current = activeRun.turnOrder;
      writeStored(orderKey, activeRun.turnOrder);
    }
    if (activeRun.stagedInChat && !stagedInChat) setStagedInChat(true);
    if (!isRunActive(activeRun) && !activeRun.checkingSave) {
      // A failed turn can lose its paired reply. Use the exact prompt instead of guessing which lines were labels.
      const user = activeRun.messages.find(m => m.id === activeRun.pendingUserMsgId);
      setMessages(user?.unsaved && user.content !== activeRun.originalQuestion
        ? activeRun.messages.map(m => m === user ? { ...m, content: activeRun.originalQuestion } : m)
        : activeRun.messages);
      if (activeRun.erpRefusal) setErpRefusal(activeRun.erpRefusal);
      if (activeRun.aiNeedsMac && activeRun.unansweredQuestion) {
        unansweredRef.current = user?.voice === false && !activeRun.replay ? { id: user.id, chat: chatNow() } : null;
        setAiNeedsMac(true);
      } else if (activeRun.error) {
        setRunError(activeRun.error);
      }
      viewRun(null);
      pruneSettledRuns(null);
    }
  }, [activeRun, viewedRunKey, conversationId, erpConversationId, stagedInChat]);

  const feedback = useMutation({
    mutationFn: ({ id, helpful }: { id: string; helpful: boolean }) => sendKbFeedback(id, helpful),
    onMutate: ({ id, helpful }) => setMessages((prev) => prev.map((m) => (m.id === id && m.source === "kb" ? { ...m, helpful } : m))),
    onError: (_err, { id }) => setMessages((prev) => prev.map((m) => (m.id === id && m.source === "kb" ? { ...m, helpful: null } : m))),
  });
  const [dismissedHistoryError, setDismissedHistoryError] = useState<Error | null>(null);
  const requestError = runError ?? ask.error ?? (history.error !== dismissedHistoryError ? history.error : null) ?? feedback.error;
  const chatError = requestError ?? erpError;
  const aiBusy = isAiBusy(requestError);
  useEffect(() => {
    if (chatError && !aiBusy) console.warn("[ai-chat]", chatError);
  }, [chatError, aiBusy]);

  const [liveVoice, setLiveVoice] = useState(false);
  const voiceReceipt = useRef<string | undefined>(undefined);
  const openLive = useStable(() => {
    if (voiceAbortRef.current) cancelVoice();
    voiceReceipt.current = correctionRef.current?.receiptKey;
    setLiveVoice(true);
  });
  const [composerResetSeq, setComposerResetSeq] = useState(0);
  const launchRun = (
    text: string,
    opts?: { img?: string | null; doc?: PreparedPdf | null; base?: ChatItem[]; replayFrom?: AiSource; files?: ChatItem["attachments"]; voice?: boolean; preserveDraft?: boolean },
  ) => {
    const img = opts?.img !== undefined ? opts.img : image;
    const doc = opts?.doc !== undefined ? opts.doc : pdf;
    const base = opts?.base ?? displayedMessages;
    setVoiceNote(null);
    threadLoadRef.current += 1;
    if (ask.error) ask.reset();
    setRunError(null);
    setErpError(null);
    setErpRefusal(null);
    if (!opts?.preserveDraft && !opts?.voice && !opts?.replayFrom) {
      composerRef.current?.setText("");
      attachments.clear();
      setImage(null);
      setPdf(null);
    }
    nearBottomRef.current = true;
    setHydrated(true);
    const key = startChatRun({
      queryClient,
      canErp,
      admin,
      locale,
      tx,
      mode,
      question: text,
      voice: opts?.voice,
      attachments: opts?.files,
      baseMessages: base,
      kbConversationId: activeKbId,
      erpConversationId: activeErpId,
      turnOrder: orderRef.current,
      image: img,
      pdf: doc,
      aiNeedsMac,
      contextHint,
      botId: activeBotId,
      scope,
      forceSource: opts?.replayFrom ?? (opts?.files?.length ? attachments.source : undefined),
      replay: !!opts?.replayFrom,
    });
    viewRun(key);
    return key;
  };

  // Permissions can change in Settings while this page stays mounted. Request access on tap.
  useEffect(() => {
    if (!ready) return;
    const supported =
      typeof MediaRecorder !== "undefined" &&
      typeof navigator.mediaDevices?.getUserMedia === "function" &&
      pickVoiceMime((t) => MediaRecorder.isTypeSupported(t)) !== null;
    if (!supported) return giveUpVoice();
    setVoiceReady(true);
  }, [ready]);

  // A new photo is scanned only on request. A saved scan always goes back through the file access check.
  const canReadDocument = useStable((id: string | null) => signedIn && canErp && !!id && activeErpId === id);
  const ocrHandoff = useMutation({
    retry: false,
    networkMode: "always",
    gcTime: 0,
    mutationFn: async ({ message, doc, conversation, signal }: {
      message: ErpMessage; doc: ReturnType<typeof chatDocument>; conversation: string | null; signal: AbortSignal;
    }) => {
      signal.throwIfAborted();
      if (doc) {
        if (!conversation || !canReadDocument(conversation)) throw new Error("attachment_unavailable");
        return scanChatAttachment(doc.file, conversation, activeBotId, doc.id, signal);
      }
      if (message.ocr_id) return { id: message.ocr_id };
      const scan = await scanOCR({ image_base64: message.image, filename: "chat-receipt", mode: "accounting", save_history: true }, signal);
      if (!scan.id) throw new KernelRefusal("", scan.raw_text?.trim() === "" ? "attachment_unreadable" : "scan_failed");
      return scan;
    },
    onMutate: () => ({ chat: chatNow() }),
    onSuccess: (res, { message, doc, conversation, signal }, ctx) => {
      if (signal.aborted || !inChat(ctx?.chat) || (doc && !canReadDocument(conversation))) return;
      if (res.id && !doc?.id && !message.ocr_id) void refreshOcrQueue(queryClient);
      if (doc) rememberChatScan(doc.file, res.id);
      onClose?.(); // the side panel would cover the review form
      if (res.id) window.dispatchEvent(new CustomEvent("obserp:open-chat-scan", { detail: res.id }));
      void navigate({ to: "/ocr", search: { scan: res.id } as never });
    },
    onSettled: (_result, _error, { signal }) => {
      if (handoffAbort.current?.signal === signal) handoffAbort.current = null;
    },
  });

  const offlineNote = tx("ออฟไลน์ ไม่ได้ส่งข้อความ กรุณาเชื่อมต่อแล้วลองอีกครั้ง", "Offline. Nothing sent. Reconnect and try again.");
  const voice = useMutation({
    retry: false,
    networkMode: "always", // Never queue a recording for a later connection.
    gcTime: 0,
    mutationFn: ({ clip, signal }: { clip: Blob; signal: AbortSignal; target: VoiceTarget; draft: string }) =>
      transcribeDictationClip(clip, signal, "dictate"),
    onMutate: () => {
      nearBottomRef.current = true;
      setVoiceNote(null);
      return { chat: chatNow() };
    },
    onSuccess: (res, { signal, target, draft }, ctx) => {
      if (!inChat(ctx?.chat) || signal.aborted || draft !== draftKeyRef.current) return;
      if (!res.transcript.trim()) return setVoiceNote(tx("ไม่ได้ยินเสียงพูด ลองอัดอีกครั้ง", "No speech detected. Try again."));
      if (target === "note") composerRef.current?.previewNote(res.transcript);
      else submit(res.transcript, "voice");
    },
    onError: (err, { signal }) => {
      if (signal.aborted) return;
      if (voiceFailureAction(err) === "stop") setVoiceNeedsMac(true);
    },
    onSettled: (_, __, { signal }) => {
      if (voiceAbortRef.current?.signal === signal) voiceAbortRef.current = null;
    },
  });

  // Linking the phone to the Mac happens outside this page, so look again instead of waiting for a reload.
  const voiceBusy = isAiBusy(voice.error);
  const resetVoice = voice.reset;
  useEffect(() => {
    if (!voiceNeedsMac) return;
    return watchRecovery(voiceAvailableNow, () => {
      setVoiceNeedsMac(false);
      resetVoice();
    });
  }, [voiceNeedsMac, resetVoice]);

  const resetAsk = ask.reset;
  const hasNewDraft = useStable(() => Boolean(composerRef.current?.hasDraft() || attachments.slots.length || image || pdf));
  const protectDraft = () => {
    if (!hasNewDraft()) return false;
    setVoiceNote(tx("เก็บร่างใหม่และไฟล์แนบไว้ก่อน แล้วล้างช่องพิมพ์เพื่อนำคำถามเดิมกลับมา", "Save your draft first. Clear the current draft and attachments before restoring the question."));
    composerRef.current?.focus();
    return true;
  };
  const restoreOrKeep = useStable((question: InterruptedQuestion, recovered = false) => {
    if (hasNewDraft()) {
      setInterrupted(prev => [...prev, question]);
      return;
    }
    setVoiceNote(recovered ? tx("คำถามก่อนหน้ายังไม่ได้คำตอบ ส่งอีกครั้งได้เลย", "Your last question got no answer. It is back in the box: send it again.") : null);
    composerRef.current?.setText(question.text);
    if (question.files?.length || question.image || question.pdf) {
      const saved = question.files && preparedForResend(question.files);
      if (!canAttach && !(signedIn && canErp && preparedScanId(saved))) setVoiceNote(attachmentDenied);
      else if (question.files?.length) attachments.clear(question.files, question.source);
      else {
        setImage(question.image ?? null);
        setPdf(question.pdf ?? null);
      }
    }
    if (!recovered) composerRef.current?.focus();
  });
  const restoreUnanswered = useStable((question: ChatItem, recovered = false) => {
    const index = displayedMessages.indexOf(question);
    if (index < 0) return;
    const id = question.source === "erp" ? activeErpId : activeKbId;
    forgetPending(activeBotId, id, scope, question.id);
    const kept = displayedMessages.filter((m, i) => i !== index && !(i === index + 1 && m.role === "assistant" && m.source === question.source));
    setMessages(kept);
    if (id) queryClient.setQueryData(chatThreadCacheKey(question.source, id, activeBotId), kept.filter(m => m.source === question.source));
    const offset = orderRef.current.length - countTurns(displayedMessages.slice(index));
    if (offset >= 0) {
      orderRef.current = orderRef.current.slice(0, offset) + orderRef.current.slice(offset + 1);
      writeStored(orderKey, orderRef.current);
    }
    restoreOrKeep({ id: question.id, text: question.content, source: question.source, files: question.attachments }, recovered);
  });
  useEffect(() => {
    if (!aiNeedsMac) return;
    return watchRecovery(askAvailableNow, () => {
      setAiNeedsMac(false);
      resetAsk();
      // The user can keep typing or attach a new file while waiting for the host.
      const u = unansweredRef.current;
      unansweredRef.current = null;
      const question = u && inChat(u.chat) && messagesRef.current.find(m => m.id === u.id);
      // A newer run still owns its copy of the chat. Leave the unanswered turn available for manual recovery.
      if (question && !hasNewDraft() && !busyRef.current && !viewedRunKeyRef.current) {
        restoreUnanswered(question, true);
      } else if (question && !question.unsaved) {
        setMessages(prev => prev.map(m => m.id === question.id ? { ...m, unsaved: true } : m));
      }
    });
  }, [aiNeedsMac, resetAsk, hasNewDraft, restoreUnanswered]);

  useEffect(() => {
    if (!voiceReady || !voiceAskedRef.current) return;
    voiceAskedRef.current = false;
    setVoiceNote(tx("แตะไมค์เพื่อพูด แตะหยุดเพื่อส่งให้ AI", "Tap the mic to speak. Tap stop to send to AI."));
  }, [voiceReady, tx]);

  const startVoice = async (target: VoiceTarget) => {
    if (voiceAbortRef.current || busyRef.current || !ready || document.hidden) return;
    if (voiceOffline()) return setVoiceNote(offlineNote);
    const mime = pickVoiceMime((t) => MediaRecorder.isTypeSupported(t), preferAppleMp4Voice());
    if (!mime) return setVoiceNote(cannotArm);
    setVoiceNeedsMac(false);
    resetVoice();
    composerRef.current?.previewNote("");
    const chat = chatNow();
    voiceReceipt.current = correctionRef.current?.receiptKey;
    const controller = new AbortController();
    voiceAbortRef.current = controller;
    setOpeningMic(true);
    setVoiceNote(null);
    const { signal } = controller;
    const current = () => !signal.aborted && openRef.current && inChat(chat) && draftKeyRef.current === draftKey;
    const fail = (message: string) => {
      if (voiceAbortRef.current === controller) {
        voiceAbortRef.current = null;
        if (openRef.current) setOpeningMic(false);
      }
      if (current()) setVoiceNote(message);
    };
    let stream: MediaStream;
    try {
      const nativePerm = await requestNativeMediaPermissions(["microphone"], { openSettingsIfDenied: true });
      if (!current() || busyRef.current || (nativePerm && nativePerm.microphone !== "authorized")) return fail(cannotArm);
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    } catch {
      return fail(cannotArm);
    }
    if (!current() || busyRef.current) {
      stream.getTracks().forEach(t => t.stop());
      return fail(cannotArm);
    }
    let rec: MediaRecorder;
    try {
      rec = new MediaRecorder(stream, { mimeType: mime });
    } catch {
      stream.getTracks().forEach(t => t.stop());
      return fail(cannotArm);
    }
    const chunks: Blob[] = [];
    const startedAt = performance.now();
    const limit = setTimeout(stopVoice, VOICE_MAX_MS);
    const release = () => {
      clearTimeout(limit);
      recorderRef.current = null;
      stream.getTracks().forEach(t => {
        t.removeEventListener?.("ended", failRecording);
        t.stop();
      });
      signal.removeEventListener("abort", release);
      if (rec.state === "recording") {
        try { rec.stop(); } catch { /* Tracks already released. */ }
      }
      if (openRef.current) setRecording(null);
    };
    signal.addEventListener("abort", release, { once: true });
    rec.ondataavailable = (e) => {
      if (e.data.size > 0) chunks.push(e.data);
    };
    rec.onstop = () => {
      if (recorderRef.current !== rec) return;
      release();
      if (!current() || voiceOffline()) return fail(offlineNote);
      const clip = new Blob(chunks, { type: rec.mimeType || mime });
      if (voiceClipTooShort(performance.now() - startedAt, clip.size)) {
        return fail(tx(VOICE_TOO_SHORT_TH, "Too short. Tap the mic, speak, then tap stop."));
      }
      voice.mutate({ clip, signal, target, draft: draftKey });
    };
    const failRecording = () => {
      if (recorderRef.current !== rec) return;
      release();
      fail(cannotArm);
    };
    rec.onerror = failRecording;
    recorderRef.current = rec;
    stream.getTracks().forEach(t => t.addEventListener?.("ended", failRecording));
    try {
      rec.start();
    } catch {
      return failRecording();
    }
    setOpeningMic(false);
    setRecording(target);
  };

  const cancelVoice = useStable(() => {
    voiceAbortRef.current?.abort();
    voiceAbortRef.current = null;
    setOpeningMic(false);
    resetVoice();
  });
  useLayoutEffect(() => {
    if (staffTask) {
      setStaffTask(null);
      setVoiceNote(tx("ปิดหน้าต่างงานแล้ว เนื่องจากแชทหรือสิทธิ์เปลี่ยนไป หากกดส่งไปแล้ว กรุณาตรวจผลก่อนส่งซ้ำ",
        "Task closed because chat or access changed. If you submitted it, check the result before retrying."));
    }
    if (voiceAbortRef.current) cancelVoice();
    setLiveVoice(false);
  }, [staffScope, cancelVoice]);
  useEffect(() => {
    const leave = () => {
      if (!voiceAbortRef.current) return;
      cancelVoice();
      setVoiceNote(tx("หยุดรับเสียงแล้ว ยังไม่ได้ส่งคำถาม", "Voice input stopped. No question sent."));
    };
    const visibility = () => { if (document.hidden) leave(); };
    window.addEventListener("pagehide", leave);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      window.removeEventListener("pagehide", leave);
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [cancelVoice, tx]);
  useEffect(() => onlineManager.subscribe(online => {
    if (!online && voiceAbortRef.current) {
      cancelVoice();
      setVoiceNote(offlineNote);
    }
  }), [cancelVoice, offlineNote]);

  const stopVoice = () => {
    const rec = recorderRef.current;
    if (rec?.state === "recording") {
      try {
        rec.stop();
      } catch {
        cancelVoice();
        setVoiceNote(cannotArm);
      }
    }
  };

  // Follow the bottom only while the reader is already near the end. Messages change once per frame while
  // streaming, so this runs once per frame, not once per token.
  useLayoutEffect(() => {
    const el = streamRef.current;
    // The empty-state intro reads from the top; jumping to its end clipped the first line.
    if (el && nearBottomRef.current && (displayedMessages.length || interrupted.length)) el.scrollTo({ top: el.scrollHeight });
  }, [displayedMessages, interrupted, ask.isPending, voice.isPending]);

  const handleScroll = () => {
    const el = streamRef.current;
    if (!el) return;
    const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 72;
    nearBottomRef.current = nearBottom;
    setShowScrollDown(!nearBottom && el.scrollHeight > el.clientHeight + 48);
  };

  const scrollToBottom = () => {
    nearBottomRef.current = true;
    setShowScrollDown(false);
    streamRef.current?.scrollTo({ top: streamRef.current.scrollHeight, behavior: "smooth" });
  };

  const loadingHistory = (!hydrated && history.isFetching) || loadingThread;
  const chatBusy = loadingThread || (loadingHistory && !!(activeKbId || activeErpId)) || ask.isPending || ocrHandoff.isPending || activeRunRunning || !!cutting || forking;
  const busy = chatBusy || voice.isPending || !!recording;
  busyRef.current = busy;
  // A reply has finished when the chat stops being busy.
  const wasBusy = useRef(false);
  useEffect(() => {
    if (wasBusy.current && !busy) timer.answered();
    wasBusy.current = busy;
  }, [busy, timer]);
  useEffect(() => {
    if (!hydrated || busy || activeRun) return;
    const snap: ChatSnapshot<ChatItem> = { kb: conversationId, erp: erpConversationId, order: orderRef.current, messages };
    queryClient.setQueryData(snapshotKey, snap);
    if (erpConversationId) {
      const erpOnly = messages.filter((m): m is ErpMessage & { source: "erp" } => m.source === "erp");
      if (erpOnly.length > 0) queryClient.setQueryData(chatThreadCacheKey("erp", erpConversationId, activeBotId), erpOnly);
    }
    if (conversationId) {
      const kbOnly = messages.filter((m): m is KbMessage & { source: "kb" } => m.source === "kb");
      if (kbOnly.length > 0) queryClient.setQueryData(chatThreadCacheKey("kb", conversationId, activeBotId), kbOnly);
    }
  }, [hydrated, busy, activeRun, conversationId, erpConversationId, messages, queryClient]);
  // While a reply is out, the server's queue place or busy line replaces the generic wait words.
  const queueLine = aiQueueLine(useAiQueue(ask.isPending || voice.isPending || activeRunRunning), locale === "th");
  // A recording, a voice clip, a question on its way or an attached file holds a reload to a new build
  // (AiComposer holds its own reload lock while a text draft is present).
  const holding = busy || openingMic || liveVoice || Boolean(staffTask || image || pdf || attachments.slots.length || interrupted.length);
  useEffect(() => (holding ? holdReload() : undefined), [holding]);

  const submit = useStable((q: string, input: "typed" | "voice" | "preset" = "typed") => {
    setVoiceNote(null);
    const spoken = input === "voice";
    if (spoken) {
      if (!openRef.current || voiceOffline() || !ready || chatBusy || voiceReceipt.current !== correctionRef.current?.receiptKey) {
        setVoiceNote(voiceOffline() ? offlineNote : tx("แชตหรือเอกสารเปลี่ยน ยังไม่ได้ส่ง กรุณาลองอีกครั้ง", "Chat or document changed. Nothing sent. Please retry."));
        return;
      }
    } else {
      if (attachments.uploading || busy) return;
      if (voiceAbortRef.current) cancelVoice(); // Microphone permission is still pending.
    }
    const files = !spoken && attachments.files.length ? attachments.files : undefined;
    const img = spoken ? null : image;
    const doc = spoken ? null : pdf;
    const trimmed = q.trim() || (img || doc || files ? tx("อ่านเอกสารนี้และสรุปข้อมูลสำคัญ", "Read this document and summarise the key fields") : "");
    if (!trimmed) return;
    if (input !== "preset" && !img && !doc && !files) {
      if (correctionRef.current?.applyCorrection(trimmed)) {
        if (input === "typed") composerRef.current?.setText("");
        return;
      }
      const task = staffTaskFor(trimmed);
      if (task) {
        if (loadingHistory || (currentBots && queryClient.getQueryState(botsQueryKey)?.fetchStatus !== "idle")) {
          setVoiceNote(tx("กำลังตรวจสอบแชทและสิทธิ์ กรุณาลองอีกครั้ง", "Checking chat access. Please try again."));
        } else if (!staffChat || !canOpenStaffTask(access, task)) {
          setVoiceNote(tx("เปิดงานนี้ไม่ได้ กรุณาตรวจสิทธิ์และเลือกผู้ช่วยงาน ERP", "Check your access and select an ERP assistant to open this task."));
        } else if (voiceOffline()) {
          setVoiceNote(offlineNote);
        } else if (!page && contextHint === staffTaskPath(task)) {
          setVoiceNote(tx("หน้านี้เปิดอยู่แล้ว ปิดแชทเพื่อทำงานต่อ", "This page is already open. Close chat to continue."));
        } else {
          setStaffTask({ key: task, draft: task === "note" ? noteDraft(trimmed) : undefined });
        }
        return;
      }
    }
    const to = (files && attachments.source) ?? (img || doc ? "erp" : routeQuestion(trimmed, mode, canErp));
    if (to === "kb" && aiNeedsMac) return;
    timer.begin();
    if (!onlineManager.isOnline() && to === "kb" && !img && !doc) {
      // Stop must cancel the turn even before React Query starts its network request.
      const controller = new AbortController();
      kbAbortRef.current = controller;
      ask.mutate({ q: trimmed, files, signal: controller.signal });
      attachments.clear();
      return;
    }
    return launchRun(trimmed, { img, doc, files, voice: spoken || undefined, preserveDraft: spoken });
  });

  // The home box's question goes out once the new conversation has rendered, so it cannot join the old one, and
  // once nothing is running. A question that cannot go yet (the AI host is down) waits in the box.
  useEffect(() => {
    if (pendingSend === null || !hydrated || busy || activeKbId || activeErpId) return;
    setPendingSend(null);
    composerRef.current?.setText(pendingSend);
    submit(pendingSend, "preset");
  }, [pendingSend, hydrated, busy, activeKbId, activeErpId, submit]);

  // Stop aborts ONLY the currently viewed thread; background runs in other chats keep streaming untouched.
  const stop = () => {
    if (viewedRunKey) {
      const { restoreDraft } = stopChatRun(viewedRunKey);
      if (restoreDraft && activeRun) {
        const id = activeRun.pendingUserMsgId;
        restoreOrKeep({ id, text: restoreDraft, files: activeRun.messages.find(m => m.id === id)?.attachments });
      }
    }
    if (ask.isPending) {
      kbAbortRef.current?.abort();
      if (ask.isPaused && ask.context && inChat(ask.context.chat)) {
        const cache = queryClient.getMutationCache();
        const queued = cache.find({ predicate: m => m.state.context === ask.context });
        if (queued) cache.remove(queued);
        const question = displayedMessages.find(m => m.id === ask.context?.id);
        if (question) restoreUnanswered(question);
      }
      ask.reset();
    }
  };

  // Edit, regenerate and rewind cut the thread here, in the history sent with the next question and on the
  // server, which marks the dropped turns superseded (kept for audit, no longer loaded) so a reload matches.
  // If the server refuses, the thread stays as it was. KB goes first: it is anchored, so a retry repeats it
  // safely, while the ERP drop counts from the end and must run only once.
  const cutThread = async (kept: ChatItem[], label: string, user?: ChatItem): Promise<boolean> => {
    const { erpDrop, kbAfter } = serverCut(messages, kept.length);
    const chat = chatNow();
    // Two taps can arrive before the disabled controls render. A second PATCH would cut an older turn.
    if (cuttingSession.current === chat || handoffAbort.current) return false;
    // History omits attachments on text turns and returns [] when no original file is readable.
    if (user?.source === "erp" && (user.ocr_unavailable || user.attachments?.length === 0)) {
      setErpError(tx("ไม่พบไฟล์แนบที่อ่านได้ แชทยังเหมือนเดิม", "The original file is unavailable. The chat is unchanged."));
      return false;
    }
    const doc = chatDocument(user);
    let checking = !!doc?.id;
    cuttingSession.current = chat;
    setCutting(label);
    try {
      if (doc?.id) {
        if (!erpConversationId || !canReadDocument(erpConversationId)) throw new Error("attachment_unavailable");
        await scanChatAttachment(doc.file, erpConversationId, activeBotId, doc.id);
        if (!inChat(chat)) return false;
        if (!canReadDocument(erpConversationId)) throw new Error("attachment_unavailable");
        rememberChatScan(doc.file, doc.id);
        checking = false;
      }
      if (kbAfter !== null && conversationId) await rewindKbConversation(conversationId, kbAfter);
      if (erpDrop > 0 && erpConversationId) await rewindAIConversation(erpConversationId, erpDrop);
    } catch (error) {
      if (!inChat(chat)) return false;
      ask.reset();
      const review = error instanceof KernelRefusal && fileReviewMessage(error.code, locale === "th");
      setErpError(review || (checking
        ? tx("ตรวจไฟล์หรือสิทธิ์อ่านผลสแกนเดิมไม่ได้ แชทยังเหมือนเดิม", "Could not verify the file or access to its scan. The chat is unchanged.")
        : tx("ย้อนกลับไม่สำเร็จ แชทยังเหมือนเดิม ลองใหม่อีกครั้ง", "Could not undo those turns. The chat is unchanged; try again.")));
      return false;
    } finally {
      if (inChat(chat)) {
        cuttingSession.current = null;
        setCutting("");
      }
    }
    if (!inChat(chat)) return false;
    threadLoadRef.current += 1;
    orderRef.current = trimTurnOrder(orderRef.current, countTurns(messages) - countTurns(kept));
    writeStored(orderKey, orderRef.current);
    if (conversationId) {
      const kbOnly = kept.filter((m): m is KbMessage & { source: "kb" } => m.source === "kb");
      queryClient.setQueryData(chatThreadCacheKey("kb", conversationId, activeBotId), kbOnly);
    }
    if (erpConversationId) {
      const erpOnly = kept.filter((m): m is ErpMessage & { source: "erp" } => m.source === "erp");
      queryClient.setQueryData(chatThreadCacheKey("erp", erpConversationId, activeBotId), erpOnly);
    }
    setMessages(kept);
    ask.reset();
    if (doc?.id && !canReadDocument(erpConversationId)) {
      // PATCH already succeeded. Keep only a typed question, in this mounted chat, until access returns.
      if (user?.voice === false) {
        const text = questionText(user, messages[kept.length + 1]);
        setInterrupted(prev => [...prev, { id: user.id, text, files: user.attachments }]);
      }
      setErpError(tx("สิทธิ์อ่านไฟล์เปลี่ยน จึงไม่ได้ส่งซ้ำ", "File access changed. Nothing was resent."));
      return false;
    }
    setErpError(null);
    return true;
  };

  const editLast = async () => {
    const cut = dropLastTurn(displayedMessages);
    if (!cut || busy || protectDraft()) return;
    if (cut.user.voice !== false) {
      // A legacy document can still be reused without copying its unknown-origin prompt or cutting the turn.
      if (cut.user.voice === undefined && cut.answer?.source === "erp") {
        setImage(cut.answer.image ?? null);
        setPdf(scannedDoc(cut.answer));
        composerRef.current?.focus();
      }
      return;
    }
    if (cut.user.attachments?.length && !canAttach && !chatDocument(cut.user)?.id) return setVoiceNote(attachmentDenied);
    if (!(await cutThread(cut.kept, tx("กำลังเปิดคำถามเพื่อแก้ไข…", "Opening question for editing…"), cut.user))) return;
    timer.rework();
    const doc = !cut.user.attachments?.length && cut.answer?.source === "erp" ? cut.answer : null;
    restoreOrKeep({
      id: cut.user.id, text: questionText(cut.user, cut.answer), source: cut.user.source, files: cut.user.attachments,
      image: doc?.image, pdf: doc && scannedDoc(doc),
    });
  };

  const regenerateLast = async () => {
    const cut = dropLastTurn(displayedMessages);
    if (!cut || busy) return;
    // A replay of an unmarked older turn is never a typed confirmation.
    const voice = cut.user.voice !== false;
    if (voiceOffline()) return setVoiceNote(offlineNote);
    if (!(await cutThread(cut.kept, tx("กำลังขอคำตอบใหม่…", "Retrying…"), cut.user))) return;
    if (voiceOffline()) return setVoiceNote(offlineNote);
    timer.rework();
    timer.begin();
    const text = questionText(cut.user, cut.answer);
    if (cut.user.source === "erp") {
      const prepared = preparedForResend(cut.user.attachments ?? []);
      const legacy = !cut.user.attachments?.length && cut.answer?.source === "erp" ? cut.answer : null;
      const doc = prepared?.kind === "pdf" ? prepared : legacy && scannedDoc(legacy);
      const img = prepared?.kind === "image" ? prepared.original ?? prepared.dataUrl : legacy?.image ?? null;
      launchRun(text, { img, doc, base: cut.kept, files: cut.user.attachments, voice, replayFrom: "erp" });
    } else {
      launchRun(text, { img: null, doc: null, base: cut.kept, files: cut.user.attachments, voice, replayFrom: "kb" });
    }
  };

  const rewind = async (idx: number) => {
    if (busy || !(await cutThread(rewindTo(displayedMessages, idx), tx("กำลังย้อนกลับ…", "Rewinding…")))) return;
    composerRef.current?.focus();
  };

  const forkTurn = async (idx: number) => {
    if (busy || forking) return;
    const target = displayedMessages[idx];
    if (!target) return;
    const source = target.source;
    const convId = source === "kb" ? activeKbId : activeErpId;
    if (!convId) return;
    const sourceUpTo = displayedMessages.slice(0, idx + 1).filter((m) => m.source === source);
    const throughIndex = sourceUpTo.length - 1;
    if (throughIndex < 0) return;
    const chat = chatNow();
    setForking(true);
    setErpError(null);
    setRunError(null);
    try {
      const forked = await forkConversation(source, convId, throughIndex);
      if (!inChat(chat) || !forked.id) return;
      const forkedItems: ChatItem[] =
        source === "kb"
          ? (forked.kbMessages?.length ? forked.kbMessages.map((m) => ({ ...m, source: "kb" as const })) : sourceUpTo)
          : (forked.erpMessages?.length
              ? forked.erpMessages.map((m, i) => ({ ...m, id: `${forked.id}-${i}`, saved: true, source: "erp" as const }))
              : sourceUpTo);
      const fallbackTitle = (sourceUpTo.find((m) => m.role === "user")?.content ?? "").slice(0, 60);
      const entry: ChatHistoryEntry = {
        key: `${source}:${forked.id}`,
        source,
        id: forked.id,
        title: forked.title || fallbackTitle,
        updated_at: forked.updated_at || new Date().toISOString(),
      };
      // Older fork responses can omit file references. Reopen under the new room's permissions.
      if (needsFileCheck(sourceUpTo) || needsFileCheck(forkedItems)) {
        refreshHistoryList();
        await openHistoryEntry(entry);
        return;
      }
      queryClient.setQueryData(chatThreadCacheKey(source, forked.id, activeBotId), forkedItems);
      upsertHistoryCache(entry);
      threadLoadRef.current += 1;
      viewRun(null);
      writeStored(kbKey, source === "kb" ? forked.id : null);
      writeStored(erpKey, source === "erp" ? forked.id : null);
      writeStored(orderKey, null);
      orderRef.current = "";
      setConversationId(source === "kb" ? forked.id : null);
      setErpConversationId(source === "erp" ? forked.id : null);
      setMessages(forkedItems);
      setInterrupted([]);
      setHydrated(true);
      queryClient.setQueryData<ChatSnapshot<ChatItem>>(snapshotKey, {
        kb: source === "kb" ? forked.id : null,
        erp: source === "erp" ? forked.id : null,
        order: "",
        messages: forkedItems,
      });
      refreshHistoryList();
    } catch (err) {
      if (inChat(chat)) setErpError(tx(chatErrorTH(err), chatErrorEN(err)));
    } finally {
      if (inChat(chat)) setForking(false);
    }
  };

  const cacheLeavingThread = () => {
    const current = messagesRef.current;
    if (current.length === 0 || needsFileCheck(current)) return;
    const now = current.at(-1)?.created_at;
    const erpId = erpConversationIdRef.current;
    if (erpId) {
      const erpOnly = current.filter((m): m is ErpMessage & { source: "erp" } => m.source === "erp");
      if (erpOnly.length > 0) {
        queryClient.setQueryData(chatThreadCacheKey("erp", erpId, activeBotId), erpOnly);
        const firstUser = erpOnly.find((m) => m.role === "user")?.content ?? "";
        upsertHistoryCache(
          { key: `erp:${erpId}`, source: "erp", id: erpId, title: firstUser.slice(0, 60), updated_at: now },
          false,
        );
      }
    }
    const kbId = conversationIdRef.current;
    if (kbId) {
      const kbOnly = current.filter((m): m is KbMessage & { source: "kb" } => m.source === "kb");
      if (kbOnly.length > 0) {
        queryClient.setQueryData(chatThreadCacheKey("kb", kbId, activeBotId), kbOnly);
        const firstUser = kbOnly.find((m) => m.role === "user")?.content ?? "";
        upsertHistoryCache(
          { key: `kb:${kbId}`, source: "kb", id: kbId, title: firstUser.slice(0, 60), updated_at: now },
          false,
        );
      }
    }
  };

  const resetThreadScroll = () => {
    nearBottomRef.current = true;
    setShowScrollDown(false);
    if (streamRef.current) streamRef.current.scrollTop = 0;
  };

  // Detached background execution: New Chat switches view to a blank thread without aborting in-flight streams.
  const newChat = () => {
    timer.flush();
    cacheLeavingThread();
    threadLoadRef.current += 1;
    endSession();
    resetThreadScroll();
    setStaffTask(null);
    cancelVoice();
    kbAbortRef.current?.abort();
    viewRun(null);
    setLoadingThread(false);
    setCutting("");
    setForking(false);
    writeStored(kbKey, null);
    writeStored(erpKey, null);
    writeStored(orderKey, null);
    orderRef.current = "";
    setConversationId(null);
    setErpConversationId(null);
    setMessages([]);
    setImage(null); // a picked file belongs to the chat it was picked in
    setPdf(null);
    composerRef.current?.setText("");
    attachments.clear();
    setLiveVoice(false);
    setComposerResetSeq((s) => s + 1);
    setHydrated(true);
    ask.reset();
    setRunError(null);
    setVoiceNote(null);
    setErpError(null);
    setStagedInChat(false);
    setErpRefusal(null);
    closeHistoryOverlay();
  };

  // Switching history threads never aborts background runs and immediately re-attaches live when a run is active.
  const openHistoryEntry = async (entry: ChatHistoryEntry) => {
    cacheLeavingThread();
    const loadGen = ++threadLoadRef.current;
    openingHistoryKey.current = entry.key;
    endSession();
    resetThreadScroll();
    setStaffTask(null);
    cancelVoice();
    kbAbortRef.current?.abort();
    setCutting("");
    setForking(false);
    ask.reset();
    setRunError(null);
    setVoiceNote(null);
    setErpError(null);
    setErpRefusal(null);
    setStagedInChat(false);
    setImage(null);
    setPdf(null);
    if (!activeKbId && !activeErpId) composerRef.current?.setText("");
    attachments.clear();
    setLiveVoice(false);
    setComposerResetSeq((s) => s + 1);
    closeHistoryOverlay();

    const candidate = getChatRun(scopedRunKey(entry.key, activeBotId));
    const liveRun = candidate?.botId === activeBotId && candidate.scope === scope ? candidate : null;
    if (liveRun && isRunActive(liveRun)) {
      viewRun(liveRun.runKey);
      writeStored(kbKey, liveRun.kbConversationId);
      writeStored(erpKey, liveRun.erpConversationId);
      writeStored(orderKey, liveRun.turnOrder || null);
      orderRef.current = liveRun.turnOrder;
      setConversationId(liveRun.kbConversationId);
      setErpConversationId(liveRun.erpConversationId);
      setMessages(liveRun.messages);
      setHydrated(true);
      setLoadingThread(false);
      return;
    }

    viewRun(null);
    const chat = chatNow();
    const { source, id } = entry;
    const key = chatThreadCacheKey(source, id, activeBotId);
    const cached = queryClient.getQueryData<ChatItem[]>(key);
    const live = liveRun?.messages.filter(m => m.source === source);
    const fallback = (entry.erpMessages ?? []).map((m, i) => ({ ...m, id: `${id}-${i}`, saved: true, source: "erp" as const }));
    const protectedThread = needsFileCheck(cached) || needsFileCheck(live) || needsFileCheck(fallback);
    const initial = protectedThread ? [] : cached?.length && cached.length >= fallback.length ? cached
      : live && live.length >= fallback.length ? live : fallback;
    if (protectedThread) discardFileThread(source, id);
    const kb = source === "kb" ? id : null;
    const erp = source === "erp" ? id : null;
    writeStored(kbKey, kb);
    writeStored(erpKey, erp);
    writeStored(orderKey, null);
    orderRef.current = "";
    setConversationId(kb);
    setErpConversationId(erp);
    const show = (messages: ChatItem[]) => {
      setMessages(messages);
      queryClient.setQueryData<ChatSnapshot<ChatItem>>(snapshotKey, { kb, erp, order: "", messages });
    };
    if (initial.length) show(initial);
    else {
      setMessages([]);
      queryClient.removeQueries({ queryKey: snapshotKey, exact: true });
    }
    setHydrated(true);
    const pending = entry.key.startsWith("pending:");
    setLoadingThread(!pending && initial.length === 0);
    if (pending) return;
    const current = () => inChat(chat) && loadGen === threadLoadRef.current;
    try {
      const messages: ChatItem[] = source === "kb"
        ? (await loadKbConversation(id, activeBotId)).map(m => ({ ...m, source: "kb" }))
        : ((await fetchAIConversation(id, activeBotId))?.messages ?? []).map((m, i) => ({ ...m, id: `${id}-${i}`, saved: true, source: "erp" }));
      if (!current()) return;
      const fresh = recoverPending(messages, activeBotId, id, scope, source);
      queryClient.setQueryData(key, fresh);
      show(fresh);
    } catch (err) {
      if (!current()) return;
      const denied = err instanceof HttpError && (err.status === 403 || err.status === 404);
      if (denied) {
        if (!protectedThread) discardFileThread(source, id);
        show([]);
      }
      if (denied && err.code === "room_other_site") {
        newChat();
        setErpError(tx("ห้องเดิมอยู่คนละสาขา เปิดแชทใหม่ในสาขาปัจจุบันแล้ว", "The previous chat belongs to another branch. A new chat opened here."));
        return;
      }
      if (denied || initial.length === 0) setErpError(tx(chatErrorTH(err), chatErrorEN(err)));
    } finally {
      if (current()) setLoadingThread(false);
    }
  };

  const clearDeleted = useStable((event: Event) => {
    const { entry, botId } = (event as CustomEvent<{ entry: ChatHistoryEntry; botId: string | null }>).detail;
    if (botId !== activeBotId) return;
    if (loadingThread && openingHistoryKey.current === entry.key) {
      threadLoadRef.current += 1;
      setLoadingThread(false);
    }
    if (viewedRunKey === scopedRunKey(entry.key, botId) ||
      (entry.source === "kb" ? activeKbId : activeErpId) === entry.id) {
      conversationIdRef.current = null;
      erpConversationIdRef.current = null;
      newChat();
    }
  });
  useEffect(() => {
    window.addEventListener("obserp:chat-deleted", clearDeleted);
    return () => window.removeEventListener("obserp:chat-deleted", clearDeleted);
  }, [clearDeleted]);

  const questionBefore = (idx: number) => displayedMessages.slice(0, idx).reverse().find(m => m.role === "user");

  const openTicket = (idx: number) => {
    onClose?.();
    void navigate({ to: "/erp-suite", search: helpdeskTicketSearch(questionBefore(idx)?.content ?? "") as never });
  };

  // A narrow side panel has no room for the article column: open it on the full page instead.
  const openArticle = (id: string) => {
    if (!page) onClose?.();
    void navigate({ to: "/ai", search: { ...(page ? search : {}), article: id } as never, replace: page });
  };
  const closeArticle = () => {
    const { article: _article, ...rest } = search;
    void navigate({ to: "/ai", search: rest as never, replace: true });
  };

  const onFeedback = useStable((id: string, helpful: boolean) => feedback.mutate({ id, helpful }));
  const onOpenArticle = useStable(openArticle);
  const onOpenScan = useStable((id: string) => {
    if (!access.canPath("/ocr")) return;
    if (!page) onClose?.();
    window.dispatchEvent(new CustomEvent("obserp:open-chat-scan", { detail: id }));
    void navigate({ to: "/ocr", search: { scan: id } as never });
  });
  const onOpenNote = useStable((noteId: string) => {
    if (!page) onClose?.();
    void navigate({ to: "/notes/$noteId", params: { noteId } });
  });
  const onOpenTicket = useStable(openTicket);
  const onTryErp = useStable((idx: number) => {
    const question = questionBefore(idx);
    if (!question || busy) return;
    const voice = question.voice !== false;
    if (voiceOffline()) return setVoiceNote(offlineNote);
    launchRun(question.content, { img: null, doc: null, voice, replayFrom: "erp" });
  });
  const onEdit = useStable(editLast);
  const onRegenerate = useStable(regenerateLast);
  // Thumbs-up closes the task; thumbs-down means the answer needs rework.
  const onRated = useStable((helpful: boolean) => (helpful ? timer.flush() : timer.rework()));
  const onRewind = useStable(rewind);
  const onFork = useStable((idx: number) => void forkTurn(idx));
  const onOpenReminders = useStable(() => void navigate({ to: "/reminders" as never }));
  const onOpenHistory = useStable((entry: ChatHistoryEntry) => void openHistoryEntry(entry));
  const dismissVoiceNote = useStable(() => setVoiceNote(null));
  const onPickSuggestion = useStable((q: string) => submit(q, "preset"));
  const onRemoveAttachment = useStable(() => {
    setImage(null);
    setPdf(null);
  });
  const onToggleVoice = useStable((target: VoiceTarget = "chat") => {
    if (openingMic) cancelVoice();
    else if (recording) stopVoice();
    else void startVoice(target);
  });
  const onStop = useStable(stop);
  const onNewChat = useStable(newChat);

  // Event bridge for the 2D chat-first sidebar (Slice 332-C): detach to New Chat or open a thread without aborting streams.
  useEffect(() => {
    const handleNew = (ev: Event) => {
      ev.preventDefault();
      onNewChat();
    };
    const handleOpen = (ev: Event) => {
      const detail = (ev as CustomEvent<{ id?: string; source?: "kb" | "erp"; entry?: ChatHistoryEntry }>).detail;
      if (!detail) return;
      const entry: ChatHistoryEntry | null =
        detail.entry ??
        (detail.id && (detail.source === "kb" || detail.source === "erp")
          ? { key: `${detail.source}:${detail.id}`, source: detail.source, id: detail.id, title: "", updated_at: "" }
          : null);
      if (entry) {
        ev.preventDefault();
        onOpenHistory(entry);
      }
    };
    const toggleHistory = () => {
      window.dispatchEvent(new Event(closeChatMenus));
      setHistoryOpen(open => !open);
    };
    const prefill = (ev: Event) => {
      const prompt = (ev as CustomEvent<{ prompt?: string }>).detail?.prompt;
      if (typeof prompt !== "string" || !prompt.trim()) return;
      window.dispatchEvent(new Event(closeChatMenus));
      if (!railFits()) setHistoryOpen(false);
      setVoiceNote(null);
      composerRef.current?.setText(prompt);
      composerRef.current?.focus();
    };
    window.addEventListener("obserp:toggle-history", toggleHistory);
    window.addEventListener("obserp:ai-prefill", prefill);
    window.addEventListener(AI_NEW_CHAT_EVENT, handleNew);
    window.addEventListener(AI_OPEN_CHAT_EVENT, handleOpen);
    return () => {
      window.removeEventListener("obserp:toggle-history", toggleHistory);
      window.removeEventListener("obserp:ai-prefill", prefill);
      window.removeEventListener(AI_NEW_CHAT_EVENT, handleNew);
      window.removeEventListener(AI_OPEN_CHAT_EVENT, handleOpen);
    };
  }, [onNewChat, onOpenHistory]);
  const sendOcr = useStable((message: ErpMessage) => {
    const index = displayedMessages.findIndex(m => m === message);
    if (index < 1 || handoffAbort.current || cuttingSession.current === chatNow() || busy) return;
    const doc = chatDocument(displayedMessages[index - 1]);
    handoffAbort.current = new AbortController();
    ocrHandoff.mutate({ message, doc, conversation: activeErpId, signal: handoffAbort.current.signal });
  });
  const dismissOcr = useStable(() => {
    handoffAbort.current?.abort();
    handoffAbort.current = null;
    ocrHandoff.reset();
  });
  const ocr = useMemo(() => ({ send: sendOcr, pending: ocrHandoff.isPending, error: ocrHandoff.error, dismiss: dismissOcr }),
    [sendOcr, ocrHandoff.isPending, ocrHandoff.error, dismissOcr]);
  const onShowWhy = useStable((m: ErpMessage) => {
    try {
      window.sessionStorage.setItem(GRAPH_WHY_KEY, JSON.stringify({ hits: m.graph_vector_hits ?? [], edges: m.graph_vector_edges ?? [] }));
    } catch {
      return; // without storage the graph cannot receive the path
    }
    void navigate({ to: "/data-factory" });
  });
  // Controls sit on the last question (edit), the last answer (regenerate) and earlier questions (rewind); none while a reply is running.
  let lastUser = -1;
  displayedMessages.forEach((m, i) => {
    if (m.role === "user") lastUser = i;
  });
  const lastIdx = displayedMessages.length - 1;
  const lastReply = displayedMessages[lastUser + 1];
  const legacyDoc = lastReply?.source === "erp" && !!(lastReply.image || lastReply.ocr_id);

  const unsaved = !loadingHistory && !activeRun && (aiBusy ? displayedMessages[lastUser]?.unsaved && displayedMessages[lastUser] : displayedMessages.find(m => m.unsaved));
  const liveAssistantId = activeRunRunning ? activeRun?.pendingAssistantMsgId ?? null : null;
  const activeModelLoading = activeRunRunning ? Boolean(activeRun?.modelLoading) : false;
  const activeStageLabel = activeRunRunning ? activeRun?.stageLabel ?? "" : "";
  // Short enough for the phone composer; the suggestions above it carry the examples.
  const placeholder = recording
    ? tx("กำลังฟัง… แตะ ■", "Listening… tap ■")
    : mode === "erp"
      ? harness
        ? tx("ถามผู้ช่วย AI…", "Ask the AI assistant…")
        : tx("ถามข้อมูล ERP…", "Ask about ERP data…")
      : tx("พิมพ์คำถาม…", "Ask a question…");

  const historyEntries = useMemo(() => {
    const base = historyList.data ?? [];
    const seen = new Set(base.map((e) => e.key));
    const liveExtras: ChatHistoryEntry[] = [];
    for (const run of streamSnap.runs.values()) {
      if (run.scope !== scope || run.botId !== activeBotId || !isRunActive(run)) continue;
      const key = run.conversationId ? `${run.source}:${run.conversationId}` : run.runKey;
      if (seen.has(key)) continue;
      seen.add(key);
      liveExtras.push({
        key,
        source: run.source === "erp" ? "erp" : "kb",
        id: run.conversationId ?? run.runKey,
        title: run.title,
        updated_at: run.messages.at(-1)?.created_at,
      });
    }
    if (liveExtras.length === 0) return base;
    liveExtras.sort((a, b) => (b.updated_at || "").localeCompare(a.updated_at || ""));
    return [...liveExtras, ...base];
  }, [historyList.data, streamSnap.runs]);
  const activeHistoryKey = activeRun
    ? activeRun.conversationId ? `${activeRun.source}:${activeRun.conversationId}` : activeRun.runKey
    : activeKbId ? `kb:${activeKbId}` : activeErpId ? `erp:${activeErpId}` : null;
  const activeEntry = historyEntries.find(e => e.key === activeHistoryKey);
  const isMobileViewport = useIsMobileViewport();
  useEffect(() => {
    const onFocus = () => {
      if (composerRef.current?.isFocused() && nearBottomRef.current && streamRef.current) {
        streamRef.current.scrollTop = streamRef.current.scrollHeight;
      }
    };
    window.addEventListener("focusin", onFocus);
    return () => window.removeEventListener("focusin", onFocus);
  }, []);
  const mobileShell = isNativeMobileShell();
  const onMac = kbProcessedOnOrgMac(window.location?.hostname ?? "", mobileShell);
  const where = locale === "th"
    ? onMac ? KB_MAC_PROCESSING_TH : KB_LOCAL_PROCESSING_TH
    : onMac ? "Processed on your organisation's Mac · data stays in the organisation" : "Processed on this device";
  const historyLabel = tx("ประวัติแชท", "Chat history");
  const configuredModel = panelBot
    ? panelBot.model_id?.trim() || tx("ค่าเริ่มต้นของระบบ", "System default")
    : tx("ไม่ระบุ", "Not reported");
  const titleContent = (
    <>
      <Sparkles size={16} aria-hidden />
      <span>{routeTitle("ai")}</span>
    </>
  );

  const inOpenBotShell = useContext(OpenBotShellContext);
  const suppressHeader = page && inOpenBotShell;
  const composerResetKey = `${activeBotId ?? ""}|${activeHistoryKey ?? ""}|${composerResetSeq}`;

  // One chat UI for the drawer and the /ai page: the same header, history, bubbles and composer.
  // Inside the OpenBot shell, the shell topbar and left bot/thread sidebar own navigation and New Chat.
  return (
    <div
      className={`cl-kb-layout ${page ? "is-page" : "is-panel"}${historyOpen ? " history-open" : ""}${articleId ? " has-article" : ""}`}
      data-testid="ai-chat"
    >
      {suppressHeader ? (
        <h1 id="title-ai" className="sr-only" data-testid="page-title">
          {routeTitle("ai")}
        </h1>
      ) : (
        <header className="cl-ai-head" data-testid="ai-chat-head" style={page ? undefined : { flexWrap: "wrap" }}>
          <button
            type="button"
            className={`cl-btn cl-ai-head-history${historyOpen ? " is-on" : ""}`}
            aria-expanded={historyOpen}
            aria-controls={historyId}
            title={historyLabel}
            data-testid="ai-history-toggle"
            onClick={() => setHistoryOpen((o) => !o)}
          >
            {historyOpen ? <PanelLeftClose size={15} aria-hidden /> : <History size={15} aria-hidden />}
            <span>{historyLabel}</span>
            {historyEntries.length > 0 ? <span className="cl-ai-head-count tabular-nums">{historyEntries.length}</span> : null}
          </button>
          {page && activeBot && <BotBadge bot={activeBot} />}
          <div className={page ? "cl-ai-head-title" : "min-w-0 grow basis-48 wrap-anywhere max-sm:order-first max-sm:basis-full"}>
            {page ? (
              <h1 id="title-ai" className="cl-ai-head-name" data-testid="page-title">
                {titleContent}
              </h1>
            ) : (
              <>
                <h2 className="cl-ai-head-name">
                  {panelBot ? (
                    <>
                      <span aria-hidden><BotBadge bot={panelBot} /></span>
                      <bdi>{panelBot.name}</bdi>
                    </>
                  ) : titleContent}
                </h2>
                <p className="cl-page-sub text-xs">
                  {tx("โมเดลที่ตั้งค่าไว้", "Configured model")} · <bdi>{configuredModel}</bdi>
                </p>
              </>
            )}
            <p className={page ? "cl-ai-head-sub" : "cl-page-sub text-xs"} data-testid="kb-processing-place">
              {where}
            </p>
          </div>
          <div className="cl-ai-head-actions" style={page ? undefined : { marginInlineStart: "auto" }}>
            <button type="button" className="cl-btn" onClick={onNewChat} data-testid="kb-new-chat">
              <MessageSquarePlus size={15} aria-hidden />
              {tx("แชทใหม่", "New chat")}
            </button>
            {onClose ? (
              <button type="button" className="cl-btn cl-ai-head-close" aria-label={tx("ปิดแชท AI", "Close AI chat")} data-testid="ai-panel-close" onClick={onClose}>
                <X size={15} aria-hidden />
              </button>
            ) : null}
          </div>
        </header>
      )}

      {activeEntry && !activeEntry.key.startsWith("pending:") && (
        <div className="cl-current-chat" role="group" aria-label={tx("แชทปัจจุบัน", "Current chat")}>
          <strong title={activeEntry.title}><bdi>{activeEntry.title || tx("แชทไม่มีชื่อ", "Untitled chat")}</bdi></strong>
          <ChatActions key={scopedRunKey(activeEntry.key, activeBotId)} current entry={activeEntry}
            botId={activeBotId} canErp={canErp} streaming={busy || streamSnap.activeKeys.has(scopedRunKey(activeEntry.key, activeBotId))} />
        </div>
      )}

      <div className="cl-ai-body">
      {historyOpen ? <div className="cl-ai-scrim" role="presentation" onClick={() => setHistoryOpen(false)} /> : null}
      {(page && !suppressHeader) || historyOpen ? (
        <AiHistorySidebar
          id={historyId}
          open={historyOpen}
          label={historyLabel}
          entries={historyEntries}
          activeKey={activeHistoryKey}
          streamingKeys={new Set(historyEntries.filter(e => streamSnap.activeKeys.has(scopedRunKey(e.key, activeBotId))).map(e => e.key))}
          tx={tx}
          onOpen={onOpenHistory}
          botId={activeBotId}
          canErp={canErp}
        />
      ) : null}

      <div className="cl-ai-panel cl-kb-panel">
        {canErp ? null : <span className="cl-badge cl-ai-scope">{tx("คลังความรู้", "Knowledge base")}</span>}

        {(showApprovals || stagedInChat) && canErp && !harness ? (
          <div className="cl-ai-inspector" data-testid="ai-approvals">
            <AiApprovalQueue card />
          </div>
        ) : null}

        <div className="cl-ai-messages" ref={streamRef} onScroll={handleScroll} aria-live="polite" data-testid="kb-messages"
          onTouchStart={e => { dragStart.current = e.touches.length === 1 ? e.touches[0].clientY : null; }}
          onTouchMove={e => {
            if (dragStart.current === null || e.touches.length !== 1 || Math.abs(e.touches[0].clientY - dragStart.current) <= 24) return;
            dragStart.current = null;
            if (composerRef.current?.isFocused()) (document.activeElement as HTMLElement | null)?.blur?.();
          }}>
          {loadingHistory ? (
            <p className="cl-page-sub p-2">{tx("กำลังโหลดประวัติการสนทนา…", "Loading conversation…")}</p>
          ) : displayedMessages.length === 0 && !interrupted.length ? (
            <KbSuggestions items={suggestions.data ?? []} tx={tx} onPick={onPickSuggestion}
              mode={!canErp ? "kb" : activeBotId ? "bot" : mode}
              bot={activeBot?.id === activeBotId ? activeBot : undefined} harness={harness} />
          ) : (
            displayedMessages.map((msg, idx) => {
              const isUser = msg.role === "user";
              const isLiveBubble = liveAssistantId !== null && msg.id === liveAssistantId;
              const canFork =
                !isUser &&
                !isLiveBubble &&
                !busy &&
                (msg.source === "kb" ? Boolean(activeKbId) : Boolean(activeErpId));
              const lastQuestion = displayedMessages[lastUser];
              const blocked = lastQuestion?.source === "erp" && lastQuestion.ocr_unavailable;
              const turn = {
                bot: activeBot ?? undefined,
                idx,
                canEdit: !blocked && !busy && isUser && idx === lastUser && (msg.voice === false || (msg.voice === undefined && legacyDoc)),
                canRegenerate: !blocked && !busy && idx === lastIdx,
                canRewind: !busy && isUser && idx < lastUser,
                onEdit,
                onRegenerate,
                onRewind,
              };
              const savedScan = !isUser && msg.source === "erp" && !!chatDocument(displayedMessages[idx - 1])?.id;
              const bubble = msg.source === "kb" ? (
                <KbMessageBubble
                  msg={msg}
                  tx={tx}
                  live={isLiveBubble}
                  isMobile={isMobileViewport}
                  stageLabel={isLiveBubble ? activeStageLabel : undefined}
                  queueLine={isLiveBubble ? queueLine : null}
                  canFork={canFork}
                  onFork={canFork ? onFork : undefined}
                  onOpenArticle={onOpenArticle}
                  onFeedback={onFeedback}
                  onOpenTicket={harness ? undefined : onOpenTicket}
                  onTryErp={canErp ? onTryErp : undefined}
                  harness={harness}
                  {...turn}
                />
              ) : (
                <ErpMessageBubble
                  msg={msg}
                  tx={tx}
                  th={locale === "th"}
                  live={isLiveBubble}
                  isMobile={isMobileViewport}
                  stageLabel={isLiveBubble ? activeStageLabel : undefined}
                  modelLoading={isLiveBubble ? activeModelLoading : false}
                  queueLine={isLiveBubble ? queueLine : null}
                  canFork={canFork}
                  onFork={canFork ? onFork : undefined}
                  savedScan={savedScan}
                  ocr={canErp && !(blocked && idx === lastIdx) && (msg.image || msg.ocr_id || savedScan) ? ocr : undefined}
                  onOpenReminders={onOpenReminders}
                  onOpenArticle={onOpenArticle}
                  onOpenNote={access.canPath("/notes") ? onOpenNote : undefined}
                  onOpenScan={access.canPath("/ocr") ? onOpenScan : undefined}
                  onShowWhy={onShowWhy}
                  harness={harness}
                  {...turn}
                />
              );
              return (
                <Fragment key={msg.id}>
                  {bubble}
                  {isUser && msg.source === "erp" && msg.ocr_unavailable && <p role="status" className="cl-page-sub text-xs">
                    {tx("เปิดผลสแกนเดิมไม่ได้ กรุณาตรวจสอบสิทธิ์และไฟล์แนบก่อนแก้ไขหรือถามซ้ำ", "The saved scan is unavailable. Check your access and the file before editing or retrying.")}
                  </p>}
                  <ChatTime value={msg.created_at} user={isUser} />
                  {!isUser && !isLiveBubble && msg.content.trim() ? (
                    <MicroCsatBar
                      messageId={msg.source === "erp" ? msg.server_message_id ?? msg.id : msg.id}
                      botId={activeBot?.id ?? activeBotId ?? undefined}
                      isMobile={isMobileViewport}
                      onRated={onRated}
                    />
                  ) : null}
                </Fragment>
              );
            })
          )}
          {interrupted.filter(q => canErp || !q.files || !preparedScanId(preparedForResend(q.files))).map(question => (
            <div key={question.id} className="cl-ai-msg is-user" data-testid="chat-stopped-question">
              <p>{question.text}</p>
              <p className="text-xs">{tx("ยังไม่ได้ส่ง · กู้ได้ก่อนปิดหรือเปลี่ยนแชท", "Not sent. Restore before closing or switching chats.")}</p>
              <div className="cl-row">
                <button type="button" className="cl-btn" data-testid="chat-restore-stopped" disabled={busy} onClick={() => {
                  if (protectDraft()) return;
                  restoreOrKeep(question);
                  setInterrupted(prev => prev.filter(q => q !== question));
                }}>{tx("นำคำถามกลับมาแก้ไข", "Restore question")}</button>
                <button type="button" className="cl-btn" data-testid="chat-discard-stopped" aria-label={tx("ลบคำถามที่ยังไม่ได้ส่ง", "Discard unsent question")}
                  onClick={() => setInterrupted(prev => prev.filter(q => q !== question))}><X size={15} aria-hidden /></button>
              </div>
            </div>
          ))}
          {voice.isPending ? (
            <div className="cl-ai-msg is-user cl-page-sub" role="status" data-testid="kb-voice-pending">
              <Mic size={13} className="mr-1 inline" aria-hidden />
              {queueLine ?? tx("กำลังถอดเสียง…", "Transcribing…")}
              <button type="button" className="cl-btn" data-testid="cancel-transcription" onClick={cancelVoice}>
                {tx("ยกเลิก", "Cancel")}
              </button>
            </div>
          ) : null}
          {ask.isPending ? (
            <div className="cl-ai-msg is-assistant cl-page-sub" data-testid="kb-pending">
              <div className="cl-ai-stage-pill" data-testid="ai-stage-status" role="status">
                <span className="cl-ai-typing-dots" aria-hidden>
                  <span />
                  <span />
                  <span />
                </span>
                <span>{queueLine ?? tx("กำลังค้นหาในคลังความรู้…", "Searching the knowledge base…")}</span>
              </div>
            </div>
          ) : null}
        </div>

        {(cutting || forking) && <p role="status" className="cl-page-sub text-xs">
          {cutting || tx("กำลังแยกแชท…", "Forking chat…")}
        </p>}
        {showScrollDown ? (
          <button type="button" className="cl-kb-scroll-pill" aria-label={tx("เลื่อนลงล่างสุด", "Scroll to latest")} onClick={scrollToBottom}>
            <ArrowDown size={16} aria-hidden />
          </button>
        ) : null}

        {voiceNeedsMac ? (
          <p className="cl-page-sub text-xs" role="status" data-testid="kb-voice-needs-mac">
            {tx(VOICE_NEEDS_MAC_TH, VOICE_NEEDS_MAC_EN)}
          </p>
        ) : voice.error ? (
          <div className={voiceBusy ? "cl-chat-note" : "cl-auth-alert text-xs"} role={voiceBusy ? "status" : "alert"} data-testid="kb-voice-error">
            {voiceBusy ? tx(AI_BUSY_TH, AI_BUSY_EN) : tx(voiceErrorText(voice.error), "Could not transcribe the recording. Try again or type your question.")}
            <button type="button" className="cl-btn" aria-label={tx("ปิด", "Dismiss")} onClick={resetVoice}><X size={15} /></button>
          </div>
        ) : null}
        {voiceNote ? (
          <div className="cl-chat-note" role="status" data-testid="kb-voice-note">
            {voiceNote}
            <button type="button" className="cl-btn cl-composer-round" data-testid="kb-voice-dismiss" aria-label={tx("ปิด", "Dismiss")} onClick={dismissVoiceNote}>
              <X size={15} aria-hidden />
            </button>
          </div>
        ) : null}

        {unsaved && !busy ? (
          <div className="cl-chat-note" role="status" data-testid={aiBusy ? "chat-busy-status" : "chat-save-status"}>
            {aiBusy ? tx(AI_BUSY_TH, AI_BUSY_EN) : tx("ยังยืนยันการบันทึกไม่ได้", "Save not confirmed.")}
            {unsaved.voice !== false ? tx(" ลองพูดอีกครั้งหรือพิมพ์คำถาม", " Try speaking again or type a question.") :
            <button type="button" className="cl-btn" data-testid="chat-restore-question" onClick={() => {
              if (protectDraft()) return;
              if (aiBusy) {
                if (ask.error) ask.reset();
                setRunError(null);
              }
              restoreUnanswered(unsaved);
            }}>
              {tx("นำคำถามกลับมาแก้ไข", "Restore question")}
            </button>}
          </div>
        ) : null}
        {aiNeedsMac ? (
          <p className="cl-page-sub text-xs" role="status" data-testid="kb-ai-needs-mac">
            {tx(KB_AI_NEEDS_MAC_TH, "Ask AI works when this device is linked to your organisation's Mac.")}
          </p>
        ) : aiBusy && unsaved ? null : chatError ? (
          <div className={aiBusy ? "cl-chat-note" : "cl-auth-alert text-xs"} role={aiBusy ? "status" : "alert"}>
            {aiBusy ? tx(AI_BUSY_TH, AI_BUSY_EN) : tx("เกิดข้อผิดพลาด: ", "Error: ") + (requestError ? tx(chatErrorTH(requestError), chatErrorEN(requestError)) : erpError)}
            <button type="button" className="cl-btn" aria-label={tx("ปิด", "Dismiss")} onClick={() => {
              if (ask.error) ask.reset();
              if (feedback.error) feedback.reset();
              setDismissedHistoryError(history.error);
              setRunError(null);
              setErpError(null);
            }}><X size={15} /></button>
          </div>
        ) : erpRefusal ? (
          <div className="cl-auth-alert text-xs" role="alert">
            {erpRefusal}
            <button type="button" className="cl-btn" aria-label={tx("ปิด", "Dismiss")} onClick={() => setErpRefusal(null)}><X size={15} /></button>
          </div>
        ) : null}

        <AiComposer
          bots={bots}
          canAttach={canAttach}
          canScan={canScan}
          composerRef={composerRef}
          correctionRef={correctionRef}
          resetKey={composerResetKey}
          draftKey={draftKey}
          erpDraftKey={erpDraftKey}
          canErp={canErp}
          image={image}
          pdf={pdf}
          placeholder={placeholder}
          openingMic={openingMic}
          recording={recording}
          voiceReady={voiceReady}
          voiceNeedsMac={voiceNeedsMac}
          micDisabled={!ready || loadingHistory || voice.isPending || chatBusy || liveVoice}
          stopping={activeRunRunning || ask.isPending}
          busy={busy}
          aiNeedsMac={aiNeedsMac}
          mode={mode}
          tx={tx}
          attachments={{ ...attachments, add: addFiles }}
          onRemoveAttachment={onRemoveAttachment}
          onToggleVoice={onToggleVoice}
          onCancelVoice={cancelVoice}
          onOpenLive={openLive}
          onStop={onStop}
          onSubmit={submit}
          onEmpty={dismissVoiceNote}
          onLeave={onClose}
        />
      </div>

      {staffTask && staffChat && canOpenStaffTask(access, staffTask.key) && (
        <StaffTaskDialog key={staffTask.key} task={staffTask.key} draft={staffTask.draft} onClose={() => setStaffTask(null)} />
      )}
      {liveVoice && <LiveVoiceOverlay bot={activeBot} tx={tx} onClose={() => setLiveVoice(false)}
          onSend={text => {
            const key = submit(text, "voice");
            if (!key) setLiveVoice(false);
            return key;
          }} />}
      {articleId ? (
        <aside className="cl-ai-sidebar cl-kb-article" aria-label={tx("บทความอ้างอิง", "Cited article")} data-testid="kb-article">
          <div className="cl-row" style={{ justifyContent: "space-between" }}>
            <strong className="text-sm">{articleData?.title || tx("บทความ", "Article")}</strong>
            <button type="button" className="cl-btn px-2" aria-label={tx("ปิดบทความ", "Close article")} onClick={closeArticle}>
              <X size={14} aria-hidden />
            </button>
          </div>
          {articleData ? (
            <>
              {articleData.category ? <span className="cl-badge">{articleData.category}</span> : null}
              <MarkdownView content={articleData.body} />
            </>
          ) : articleSettled && article.error ? (
            <>
              <p className="cl-auth-alert text-xs" role="alert">
                {retryArticle ? tx(chatErrorTH(article.error, "article"), CHAT_FAILURES.article[1])
                  : tx("เปิดบทความไม่ได้ โปรดติดต่อผู้ดูแลระบบ", "Unable to open this article. Contact your administrator.")}
              </p>
              {retryArticle ? (
                <button type="button" className="cl-btn min-h-11" data-testid="kb-article-retry" onClick={() => void article.refetch()}>
                  {tx("ลองเปิดบทความอีกครั้ง", "Retry opening article")}
                </button>
              ) : null}
            </>
          ) : <p className="cl-page-sub" role="status">{tx("กำลังโหลด…", "Loading…")}</p>}
        </aside>
      ) : null}
      </div>
    </div>
  );
}

// The tools that read ERP records; thinking, knowledge, memory and the other searches do not.
const ERP_READERS = new Set([
  "get_finance_overview",
  "list_invoices",
  "list_expenses",
  "observe_sales_team",
  "observe_crm_inbox",
  "list_team_activity",
  "list_inventory_products",
  "get_erp_suite_overview",
  "get_dynamic_orm_overview",
  "get_hospital_overview",
]);

// A model copies internal terms from a tool result: a status code in brackets after its word goes, a bare
// known code reads as its word, and Maker-Checker reads as a two-step check.
function plainAnswer(text: string, th: boolean): string {
  return text
    .replace(/\s*\(\s*(?:[a-z][a-z0-9]*(?:_[a-z0-9]+)+|maker[\s–-]*checker)\s*\)/gi, "")
    .replace(/\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b/gi, (code) => (valueLabel(code, "th") === code ? code : valueLabel(code, th ? "th" : "en")))
    .replace(/\s*maker[\s–-]*checker/gi, th ? "สองชั้น" : " two-step check");
}

/** An answer from the ERP harness: plain-language tool steps, then the reply. No model or tool ids. */
// The fields a chat expense refusal can flag, named as on the scan screen.
const REVIEW_FIELD_LABELS: Record<string, [th: string, en: string]> = {
  document: ["เอกสาร", "Document"],
  date: ["วันที่", "Date"],
  subtotalSatang: ["ยอดก่อนภาษี", "Subtotal"],
  vatSatang: ["ภาษีมูลค่าเพิ่ม", "VAT"],
  totalSatang: ["ยอดรวม", "Total"],
};

// The one confirm of a bulk forget list. The server deletes exactly the listed memories, once; a newer message, a
// cancel or another user's click deletes none, and a used or voided button says so.
export function BulkForgetCard({ forget, tx }: { forget: NonNullable<ErpMessage["forget"]>; tx: Tx }) {
  const queryClient = useQueryClient();
  const [state, setState] = useState<{ busy?: boolean; done?: string }>({});
  const answer = async (confirm: boolean) => {
    setState({ busy: true });
    try {
      const res = await confirmBulkForget(forget.token, forget.conversation_id, confirm);
      setState({ done: res.reply ?? (confirm ? tx(`ลบความจำแล้ว ${res.deleted} รายการ`, `Deleted ${res.deleted} memories.`) : tx("ยกเลิกแล้ว", "Cancelled.")) });
      if (confirm) void queryClient.invalidateQueries({ queryKey: ["ai", "memories"] });
    } catch (err) {
      // Only a 404 proves nothing was deleted; any other failure may have come after the delete.
      const expired = err instanceof HttpError && err.status === 404;
      setState({ done: expired ? tx("ปุ่มนี้ใช้ไม่ได้แล้ว ไม่ได้ลบความจำใด", "This button has expired. Nothing was deleted.")
        : tx("ไม่ทราบผล ลองเปิดรายการความจำเพื่อตรวจดู", "Unknown result. Check your memory list.") });
      if (!expired) void queryClient.invalidateQueries({ queryKey: ["ai", "memories"] });
    }
  };
  if (state.done)
    return (
      <p className="cl-page-sub text-xs" role="status" data-testid="erp-forget-result">
        {state.done}
      </p>
    );
  return (
    <div data-testid="erp-forget-confirm">
      <ul className="my-1 list-disc space-y-0.5 pl-5 text-sm" data-testid="erp-forget-list">
        {forget.items.map((item, i) => (
          <li key={i}>"{item}"</li>
        ))}
      </ul>
      <div className="cl-row">
        <button type="button" className="cl-btn cl-btn-primary" disabled={state.busy} onClick={() => void answer(true)} data-testid="erp-forget-yes">
          <Trash2 size={14} aria-hidden /> {tx(`ยืนยันลบ ${forget.items.length} รายการ`, `Delete all ${forget.items.length}`)}
        </button>
        <button type="button" className="cl-btn" disabled={state.busy} onClick={() => void answer(false)} data-testid="erp-forget-no">
          {tx("ยกเลิก", "Cancel")}
        </button>
      </div>
    </div>
  );
}

export const ErpMessageBubble = memo(function ErpMessageBubble({
  msg,
  idx = 0,
  tx,
  th,
  live,
  isMobile = false,
  stageLabel,
  modelLoading = false,
  queueLine = null,
  canFork = false,
  onFork,
  ocr,
  savedScan,
  onOpenReminders,
  onOpenArticle,
  onOpenNote,
  onOpenScan,
  onShowWhy,
  harness = false,
  ...turn
}: {
  msg: ErpMessage;
  idx?: number;
  tx: Tx;
  th: boolean;
  live: boolean;
  isMobile?: boolean;
  stageLabel?: string;
  modelLoading?: boolean;
  /** The server's queue place or busy line, shown until the answer starts. */
  queueLine?: string | null;
  canFork?: boolean;
  onFork?: (idx: number) => void;
  onOpenReminders?: () => void;
  onOpenArticle?: (id: string) => void;
  onOpenNote?: (id: string) => void;
  onOpenScan?: (id: string) => void;
  /** One shared object for the whole thread (so a finished bubble is skipped); it sends this message's image. */
  ocr?: { send: (m: ErpMessage) => void; pending: boolean; error: Error | null; dismiss?: () => void };
  savedScan?: boolean;
  /** Opens the knowledge graph with this answer's nodes and links lit. */
  onShowWhy?: (msg: ErpMessage) => void;
  /** AI-only server: the badge names the AI assistant, not ERP data. */
  harness?: boolean;
} & TurnActionsProps) {
  if (msg.role === "user") {
    return (
      <div className="cl-ai-turn is-user">
        <div className="cl-ai-msg is-user" data-testid="erp-msg-user">
          {msg.voice && <Mic size={13} className="mr-1 inline" aria-label={tx("ถามด้วยเสียง", "Spoken question")} />}
          {msg.content}
          {msg.attachments?.length ? <AttachmentStrip files={msg.attachments}/> : null}
        </div>
        <MessageActions tx={tx} idx={idx} content={msg.content} role="user" isMobile={isMobile} {...turn} />
      </div>
    );
  }
  const tools = msg.tool_events ?? [];
  const scanIssue = ocr?.error instanceof KernelRefusal && fileReviewMessage(ocr.error.code, th);
  const lastStatus = new Map(tools.map((t) => [t.name, t.status])); // a retried step shows its last result
  const status = live ? (!msg.content.trim() && queueLine) || resolveLiveAgentStatus([msg], true, th, modelLoading) || stageLabel : null;
  const formattedContent = msg.content ? (msg.verbatim ? msg.content : groupBahtInText(plainAnswer(msg.content, th))) : "";
  const knowledgeAnswer = msg.rag_hits?.length || msg.graph_vector_hits?.length || lastStatus.has("search_knowledge_rag");
  // Retrieved passages are search results, not proof that the answer cited them.
  const results = new Map<string, ReactNode>();
  if (!live && msg.content.trim() && msg.rag_hits?.length) {
    for (const hit of searchResults(msg.rag_hits)) {
      const { source_id: id, title } = hit;
      const article = hit.source_kind === "kb_article";
      const scan = hit.source_kind === "ocr";
      const open = article ? onOpenArticle : scan ? onOpenScan : onOpenNote;
      if (!open) continue;
      results.set(hit.href, (
        <button key={hit.href} type="button" className="cl-citation-chip max-w-full [overflow-wrap:anywhere]" onClick={() => open(id)}
          data-testid={article ? "erp-open-article" : scan ? "erp-open-scan" : "erp-open-note"}>
          {article ? tx("เปิดบทความ", "Open article") : scan ? tx("เปิดใบสแกน", "Open scan") : tx("เปิดบันทึก", "Open note")} · {title}
        </button>
      ));
    }
  }
  const erpMetrics = !live && !msg.partial && !msg.truncated && !msg.verbatim && !knowledgeAnswer && formattedContent
    ? extractAnswerMetrics(formattedContent, th) : [];
  return (
    <div className="cl-ai-msg is-assistant" data-testid="erp-msg-answer">
      {turn.bot && <BotBadge bot={turn.bot} />}
      {erpMetrics.length > 0 ? <MetricStrip items={erpMetrics} compact testId="ai-answer-metrics" /> : null}
      {formattedContent ? (
        <MarkdownView content={formattedContent} />
      ) : status ? (
        <div className="cl-ai-stage-pill" data-testid="ai-stage-status" role="status">
          <span className="cl-ai-typing-dots" aria-hidden>
            <span />
            <span />
            <span />
          </span>
          <span>{status}</span>
        </div>
      ) : null}
      <div className="cl-row mt-1">
        {msg.image ? (
          <span className="cl-badge text-xs" data-testid="erp-msg-source">
            <ImageIcon size={11} aria-hidden /> {tx("จากรูปที่แนบมา", "From the attached image")}
          </span>
        ) : null}
        {harness ? (
          <span className="cl-badge text-xs" data-testid="erp-msg-source">
            <Database size={11} aria-hidden /> {tx("จากผู้ช่วย AI", "From the AI assistant")}
          </span>
        ) : tools.some((t) => t.status === "done" && ERP_READERS.has(t.name)) ? (
          <span className="cl-badge text-xs" data-testid="erp-msg-source">
            <Database size={11} aria-hidden /> {tx("จากข้อมูล ERP ตามสิทธิ์ของคุณ", "From ERP data you may see")}
          </span>
        ) : null}
      </div>
      {results.size > 0 ? (
        <details className="cl-sources" data-testid="erp-search-results">
          <summary><ChevronRight size={12} aria-hidden />{tx("ผลการค้นหา", "Search results")} ({results.size})</summary>
          <div className="cl-citation-list">{Array.from(results.values())}</div>
        </details>
      ) : null}
      {tools.length > 0 ? (
        <details className="cl-sources" data-testid="erp-tools">
          <summary>
            <ChevronRight size={12} aria-hidden />
            {tx(`ใช้เครื่องมือ ${tools.length} ครั้ง`, `Used tools ${tools.length} times`)}
          </summary>
          <div className="cl-citation-list">
            {dedupeToolRuns(tools).map((r) => ({ ...r, status: lastStatus.get(r.name) ?? r.status })).map((t) => (
              <span key={t.name} className="cl-citation-chip" data-status={t.status}>
                {t.status === "done" ? <CheckCircle2 size={11} aria-hidden /> : t.status === "error" ? <AlertCircle size={11} aria-hidden /> : null}
                {formatAgentToolLabel(t.name, th)}
                {t.count > 1 ? ` ×${t.count}` : ""}
              </span>
            ))}
          </div>
        </details>
      ) : null}
      {ocr && !live && (savedScan || readsAsReceipt(msg.content)) ? (
        <div className="cl-row">
          <button type="button" className="cl-btn" onClick={() => ocr.send(msg)} disabled={ocr.pending} data-testid="erp-ocr-handoff">
            <ScanLine size={14} aria-hidden /> {savedScan ? tx("เปิดผลสแกนเดิม", "Open saved scan") : tx("ส่งเข้าคิวตรวจใบเสร็จ", "Send to the receipt review queue")}
          </button>
          {ocr.pending && <button type="button" className="cl-btn" onClick={ocr.dismiss}>{tx("ยกเลิก", "Cancel")}</button>}
          {ocr.error ? <span role="alert" className="cl-page-sub text-xs">{scanIssue || (savedScan
            ? tx("เปิดผลสแกนเดิมไม่ได้ กรุณาตรวจสิทธิ์และไฟล์แนบ", "Cannot open this scan. Check your access and the original file.")
            : tx("ส่งไม่สำเร็จ ลองใหม่อีกครั้ง", "Could not send it. Try again."))}
            <button type="button" className="cl-btn" aria-label={tx("ปิด", "Dismiss")} onClick={ocr.dismiss}><X size={15} /></button></span> : null}
        </div>
      ) : null}
      {/* Only the thread's latest word, with nothing in flight, keeps its button: any newer message (ERP or KB) voids it. */}
      {msg.forget && !live && turn.canRegenerate ? <BulkForgetCard forget={msg.forget} tx={tx} /> : null}
      {msg.reminder ? (
        <div className="cl-row" data-testid="erp-reminder-proposal">
          {onOpenReminders ? (
            <button type="button" className="cl-btn" onClick={onOpenReminders} data-testid="erp-reminder-list">
              <Bell size={14} aria-hidden />
              {tx("ดูการเตือนทั้งหมด", "All reminders")}
            </button>
          ) : null}
        </div>
      ) : null}
      {msg.review ? (
        <div className="cl-page-sub text-xs" role="alert" data-testid="erp-msg-review">
          <p>
            <AlertCircle size={11} aria-hidden /> {msg.review.message}
          </p>
          <ul className="pl-4">
            {Object.entries(msg.review.fields).map(([field, reason]) => (
              <li key={field}>
                {REVIEW_FIELD_LABELS[field]?.[th ? 0 : 1] ?? field}: {reason}
              </li>
            ))}
          </ul>
          <Link to={"/ocr" as never} className="cl-btn text-xs" data-testid="erp-msg-review-ocr">
            <ScanLine size={14} aria-hidden /> {tx("เปิดหน้าสแกนเอกสาร", "Open the scan screen")}
          </Link>
        </div>
      ) : null}
      {msg.context_trimmed ? (
        <p className="cl-page-sub text-xs" role="note" data-testid="erp-msg-context-trimmed">
          {tx("บทสนทนาช่วงแรกถูกสรุปย่อไว้แล้ว", "Earlier turns were summarised.")}
        </p>
      ) : null}
      {onShowWhy && !live && (msg.graph_vector_hits ?? []).length > 0 ? (
        <div className="cl-row">
          <button type="button" className="cl-btn" onClick={() => onShowWhy(msg)} data-testid="erp-show-why">
            <Waypoints size={14} aria-hidden /> {tx("เปิดกราฟที่มาของคำตอบ", "Open source graph")}
          </button>
        </div>
      ) : null}
      {msg.partial && !live ? <p className="cl-page-sub" role="note">{tx("คำตอบยังไม่จบ พิมพ์ “ตอบต่อ” เพื่ออ่านต่อ", "Reply “Continue” to finish this answer.")}</p> : null}
      {msg.truncated ? (
        <p className="cl-page-sub text-xs" role="note" data-testid="erp-msg-truncated">
          <AlertCircle size={11} aria-hidden /> {tx("คำตอบยาวเกินขีดจำกัด จึงหยุดก่อนจบ ลองถามให้แคบลง", "The answer hit the length limit and stops early. Try a narrower question.")}
        </p>
      ) : null}
      {!live ? (
        <MessageActions
          tx={tx}
          idx={idx}
          content={msg.content}
          role="assistant"
          isMobile={isMobile}
          canFork={canFork}
          onFork={onFork}
          {...turn}
        />
      ) : null}
    </div>
  );
});
