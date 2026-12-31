import { ShellPortal } from "../Portal";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { X } from "lucide-react";
import { useEffect, useState, type FormEvent } from "react";
import {
  botErrorText,
  botsQueryKey,
  createBot,
  fetchBotCatalog,
  type AiBot,
  type BotVisibility,
} from "../../lib/aiBotsApi";
import { useI18n } from "../../lib/i18n";
import { BotAppearance } from "./BotAppearance";
import { BotSourceHint, BotToolDetails } from "./BotInspectorDrawer";
import { AUDIENCE_HINTS, buildBotDraft, STARTER_SOUL_MD, toggleItem, validBotName, VISIBILITY_LABELS, visibilityOptions } from "./botBuilderForm";
import "../../styles/bot-builder.css";

export default function BotCreateModal({ onClose, onCreated }: { onClose: () => void; onCreated: (bot: AiBot) => void }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (a: string, b: string) => (th ? a : b);
  const queryClient = useQueryClient();
  const catalogQuery = useQuery({ queryKey: ["ai-bots", "catalog"], queryFn: fetchBotCatalog });
  const catalog = catalogQuery.data;

  const [name, setName] = useState("");
  const [nameTouched, setNameTouched] = useState(false);
  const nameValid = validBotName(name);
  const nameError = nameTouched && !nameValid;
  const [description, setDescription] = useState("");
  const [avatar, setAvatar] = useState("orbi-eye");
  const [model, setModel] = useState("");
  const [visibility, setVisibility] = useState<BotVisibility>("private");
  const [soul, setSoul] = useState(STARTER_SOUL_MD);
  const [tools, setTools] = useState<string[]>([]);
  const [includeKb, setIncludeKb] = useState(true);
  const [includeErp, setIncludeErp] = useState(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const createMut = useMutation({
    mutationFn: () =>
      createBot(
        buildBotDraft({
          name,
          description,
          icon_key: "bot",
          avatar_key: avatar,
          model_id: model,
          soul_md: soul,
          visibility,
          tools,
          rag_scope: { include_kb: includeKb, include_erp: includeErp },
        }),
      ),
    onSuccess: (bot) => {
      void queryClient.invalidateQueries({ queryKey: botsQueryKey });
      onCreated(bot);
    },
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!createMut.isPending && nameValid) createMut.mutate();
  };

  return (
    <ShellPortal><div className="cl-modal-backdrop" onClick={(e) => e.target === e.currentTarget && onClose()}>
      <form
        className="cl-modal bb-modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="bot-create-title"
        data-testid="bot-create-modal"
        onSubmit={submit}
      >
        <div className="bb-head">
          <strong id="bot-create-title">{tx("สร้างบอทใหม่", "New bot")}</strong>
          <button type="button" className="cl-btn" autoFocus onClick={onClose} aria-label={tx("ปิด", "Close")}>
            <X size={14} aria-hidden />
          </button>
        </div>

        <div className="bb-body" role="region" aria-labelledby="bot-create-title" tabIndex={0}>
          <label className="bb-field">
            <span>{tx("ชื่อบอท", "Name")} *</span>
            <input
              className="cl-input"
              value={name}
              onChange={(e) => { setName(e.target.value); setNameTouched(true); }}
              onBlur={() => setNameTouched(true)}
              maxLength={80}
              required
              aria-describedby="bot-create-name-hint"
              aria-invalid={nameError}
            />
          </label>
          <p id="bot-create-name-hint" className={nameError ? "bb-error" : "bb-muted"} aria-live="polite">
            {nameError
              ? tx("กรอกชื่อบอท 1–80 ตัวอักษร ห้ามเว้นว่างหรือใช้เฉพาะช่องว่าง", "Enter a name (1–80 characters). It cannot be blank or contain only spaces.")
              : tx("ต้องระบุชื่อบอท 1–80 ตัวอักษรก่อนสร้างบอท", "A name (1–80 characters) is required to create a bot.")}
          </p>
          <label className="bb-field">
            <span>{tx("คำอธิบาย", "Description")}</span>
            <input className="cl-input" value={description} onChange={(e) => setDescription(e.target.value)} maxLength={500} />
          </label>

          <BotAppearance avatar={avatar} setAvatar={setAvatar} model={model} setModel={setModel} catalog={catalog} tx={tx} />

          <label className="bb-field">
            <span>{tx("การมองเห็น", "Visibility")}</span>
            <select className="cl-input" aria-describedby="bot-create-audience" value={visibility} onChange={(e) => setVisibility(e.target.value as BotVisibility)}>
              {visibilityOptions(!!catalog?.can_publish).map((v) => (
                <option key={v} value={v}>
                  {th ? VISIBILITY_LABELS[v][0] : VISIBILITY_LABELS[v][1]}
                </option>
              ))}
            </select>
          </label>
          <p id="bot-create-audience" className="bb-muted" aria-live="polite">
            {tx(...AUDIENCE_HINTS[visibility])}{" "}
            {tx("หน้านี้ยังยืนยันไม่ได้ว่าใครเข้าถึงบอทได้", "This form cannot confirm who has access.")}
            {catalog?.can_publish && visibility !== "private" ? tx(
              " หากมีสิทธิ์จัดการบอท ให้ตรวจสอบที่ ตั้งค่าบอท → สิทธิ์เข้าถึง หลังสร้างบอท",
              " If you can manage the bot, review Bot settings → Access after creation.",
            ) : null}
          </p>

          <label className="bb-field">
            <span>{tx("บุคลิกบอท (SOUL.md)", "Persona (SOUL.md)")}</span>
            <textarea className="cl-input bb-textarea" rows={8} value={soul} onChange={(e) => setSoul(e.target.value)} maxLength={16000} />
          </label>

          <fieldset className="bb-field">
            <legend>{tx("เครื่องมือ", "Tools")}</legend>
            {catalogQuery.isLoading ? <p className="bb-muted">{tx("กำลังโหลด…", "Loading…")}</p> : null}
            {catalog?.tools.map((tool) => (
              <label key={tool.name} className="bb-check">
                <input type="checkbox" checked={tools.includes(tool.name)} onChange={() => setTools((t) => toggleItem(t, tool.name))} />
                <BotToolDetails tool={tool} th={th} />
              </label>
            ))}
          </fieldset>

          <fieldset className="bb-field">
            <legend>{tx("แหล่งข้อมูลที่ใช้ค้นหา", "Search sources")}</legend>
            <BotSourceHint tx={tx} />
            <label className="bb-check">
              <input type="checkbox" checked={includeKb} onChange={(e) => setIncludeKb(e.target.checked)} />
              <span>{tx("ใช้คลังความรู้ (KB)", "Use knowledge base")}</span>
            </label>
            <label className="bb-check">
              <input type="checkbox" checked={includeErp} onChange={(e) => setIncludeErp(e.target.checked)} />
              <span>{tx("ใช้ข้อมูล ERP", "Use ERP data")}</span>
            </label>
          </fieldset>

          {createMut.isError ? (
            <p className="bb-error" role="alert">
              {botErrorText(createMut.error, th)}
            </p>
          ) : null}
        </div>

        <div className="bb-foot">
          <button type="button" className="cl-btn" onClick={onClose}>
            {tx("ยกเลิก", "Cancel")}
          </button>
          <button
            type="submit"
            onMouseDown={(e) => e.preventDefault()}
            className="cl-btn cl-btn-primary"
            disabled={!nameValid || createMut.isPending}
            aria-describedby={!nameValid ? "bot-create-name-hint" : undefined}
            data-testid="bot-create-submit"
          >
            {createMut.isPending ? tx("กำลังสร้าง…", "Creating…") : tx("สร้างบอท", "Create bot")}
          </button>
        </div>
      </form>
    </div></ShellPortal>
  );
}
