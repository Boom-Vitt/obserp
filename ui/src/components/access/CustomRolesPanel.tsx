import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ChevronRight, Pencil, Trash2 } from "lucide-react";
import { useState } from "react";
import { accountsQueryRoot, type AccountBot } from "../../lib/accountsApi";
import {
  assignCustomRoles, canManageRole, deleteCustomRole, saveCustomRole, type CustomRole, type CustomRolePreset, type RoleCatalog, type RoleDraft,
} from "../../lib/customRolesApi";
import { ChoiceCountNote, useChoiceSearch } from "./choices";

function Switch({ id, label, checked, disabled, onChange }: {
  id: string; label: string; checked: boolean; disabled?: boolean; onChange: () => void;
}) {
  return (
    <button type="button" role="switch" aria-checked={checked} className="cl-grouped-row" data-testid={id} disabled={disabled} onClick={onChange}>
      <span>{label}</span><span className="cl-ios-switch after:bg-[var(--primary-ink)]!" style={checked ? { background: "var(--primary)" } : undefined} aria-hidden />
    </button>
  );
}

function draftFor(source: CustomRolePreset | CustomRole): RoleDraft {
  const preset = !("id" in source) ? source : undefined;
  return {
    name_th: source.name_th ?? preset?.label_th ?? "",
    name_en: source.name_en ?? preset?.label_en ?? "",
    category: source.category,
    base_preset: source.base_preset || source.slug || preset?.key || "",
    allowed_tabs: source.allowed_tabs ?? [],
    allowed_tools: source.allowed_tools ?? [],
    assigned_bot_ids: source.assigned_bot_ids ?? [],
    erp_read_only: source.erp_read_only ?? true,
  };
}

export default function CustomRolesPanel({ catalog, bots, th }: { catalog: RoleCatalog; bots: AccountBot[]; th: boolean }) {
  const qc = useQueryClient();
  const [editing, setEditing] = useState<string>();
  const [draft, setDraft] = useState<RoleDraft>();
  const [deleting, setDeleting] = useState<string>();
  const [preset, setPreset] = useState<CustomRolePreset>();
  const search = useChoiceSearch(th, th ? "ค้นหาแท็บ บอท หรือเครื่องมือ" : "Search tabs, bots or tools");
  const write = useMutation({
    mutationFn: async (action: { remove: string } | { save: RoleDraft }) => {
      if ("remove" in action) await deleteCustomRole(action.remove);
      else await saveCustomRole(action.save, editing);
    },
    onSuccess: () => {
      setDraft(undefined);
      setDeleting(undefined);
      void qc.invalidateQueries({ queryKey: accountsQueryRoot });
    },
  });
  function start(source: CustomRolePreset | CustomRole) {
    write.reset();
    setDeleting(undefined);
    setEditing("id" in source ? source.id : undefined);
    setPreset("id" in source ? undefined : source);
    search.clear();
    setDraft(draftFor(source));
  }
  const label = (o: { label_th: string; label_en: string }) => th ? o.label_th : o.label_en;
  const caption = (text: string) => <p className="cl-card-caption">{text}</p>;
  const error = write.isError && <p className="cl-auth-alert" role="alert">{write.error.message}</p>;
  const tabs = catalog.available_tabs ?? [];
  const visibleBots = bots.filter(bot => bot.visibility !== "private");
  const tools = catalog.available_tools ?? [];
  function counts(role: RoleDraft) {
    const tabCount = tabs.filter(tab => role.allowed_tabs?.includes(tab.key)).length;
    const botCount = visibleBots.filter(bot => role.assigned_bot_ids?.includes(bot.id)).length;
    const toolCount = tools.filter(tool => role.allowed_tools?.includes(tool.key)).length;
    return th
      ? `แท็บ ${tabCount} · บอท ${botCount} · เครื่องมือ ${toolCount}`
      : `Tabs ${tabCount} · Bots ${botCount} · Tools ${toolCount}`;
  }
  let editor;
  if (draft) {
    const toggle = (field: "allowed_tabs" | "allowed_tools" | "assigned_bot_ids", key: string) => {
      const current = draft[field];
      setDraft({ ...draft, [field]: current.includes(key) ? current.filter(v => v !== key) : [...current, key] });
    };
    const matchesLabel = (option: { label_th: string; label_en: string }) =>
      search.matches(option.label_th) || search.matches(option.label_en);
    const shownTabs = tabs.filter(matchesLabel);
    const shownBots = visibleBots.filter(bot => search.matches(bot.name));
    const shownTools = tools.filter(matchesLabel);
    const groups = new Set(shownTools.map(tool => tool.group));
    const presetName = th ? preset?.name_th ?? preset?.label_th : preset?.name_en ?? preset?.label_en;
    editor = (
      <form className="flex max-h-[85dvh] min-w-0 flex-col gap-3 overflow-y-auto" onSubmit={event => {
        event.preventDefault();
        if (!draft.name_th.trim() || !draft.name_en.trim() || write.isPending) return;
        write.mutate({ save: { ...draft, name_th: draft.name_th.trim(), name_en: draft.name_en.trim() } });
      }}>
        <div className="min-h-24 space-y-4 overflow-y-auto p-1">
          <div className="cl-progress-card space-y-3">
            <h2 className="text-lg font-semibold">{editing ? (th ? "แก้ไขบทบาท" : "Edit role") : th ? "สร้างบทบาท" : "Create role"}</h2>
            {presetName && caption(th
              ? `แม่แบบ · ${presetName} กำหนดค่าเริ่มต้นให้ฟอร์มนี้ ตรวจรายการที่เลือกไว้ก่อนบันทึก`
              : `Preset · ${presetName}. Review the starting choices before saving.`)}
            {(["th", "en"] as const).map(lang => (
              <label key={lang} className="cl-auth-field">
                <span className="cl-auth-label">{lang === "th" ? (th ? "ชื่อภาษาไทย" : "Thai name") : th ? "ชื่อภาษาอังกฤษ" : "English name"}</span>
                <input required className="cl-input min-h-11 text-base" data-testid={`role-name-${lang}`} value={draft[`name_${lang}`]}
                  onChange={e => setDraft({ ...draft, [`name_${lang}`]: e.target.value })} />
              </label>
            ))}
          </div>
          {caption(th
            ? "เลือกเครื่องมือสำหรับบทบาทนี้ แล้วเลือกบอทแยกต่างหาก การเลือกเครื่องมือไม่ได้มอบหมายบอทโดยอัตโนมัติ"
            : "Tools are selected for the role. Selecting tools does not assign a bot.")}
          {search.field}
          {!shownTabs.length && !shownBots.length && !shownTools.length && search.empty}
          {shownTabs.length > 0 && <section>
            <div className="cl-progress-card">
              <h3>{th ? "แท็บเมนูที่เข้าได้" : "Allowed tabs"}</h3>
              {shownTabs.map(tab => (
                <Switch key={tab.key} id={`tab-${tab.key}`} label={label(tab)} disabled={!catalog.can_manage_all}
                  checked={draft.allowed_tabs.includes(tab.key)} onChange={() => toggle("allowed_tabs", tab.key)} />
              ))}
            </div>
            {preset?.category === "bot_only" && caption(th
              ? "แม่แบบนี้เริ่มต้นในโหมดเฉพาะบอท (ไม่แสดงเมนูอื่น)"
              : "This preset starts in bot-only mode (no other menus).")}
          </section>}
          {shownBots.length > 0 && <section>
            <div className="cl-progress-card">
              <h3>{th ? "บอทที่มอบหมาย" : "Assigned bots"}</h3>
              {shownBots.map(bot => <Switch key={bot.id} id={`bot-${bot.id}`} label={bot.name}
                checked={draft.assigned_bot_ids.includes(bot.id)} onChange={() => toggle("assigned_bot_ids", bot.id)} />)}
            </div>
          </section>}
          {shownTools.length > 0 && <section>
            <div className="cl-progress-card">
              <h3>{th ? "เครื่องมือ AI ที่อนุญาต" : "Allowed AI tools"}</h3>
              {Array.from(groups, group => (
                <fieldset key={group} className="min-w-0">
                  <legend className="pt-3 text-sm opacity-80">{group}</legend>
                  {shownTools.filter(tool => tool.group === group).map(tool => (
                    <Switch key={tool.key} id={`tool-${tool.key}`} label={label(tool)} checked={draft.allowed_tools.includes(tool.key)}
                      onChange={() => toggle("allowed_tools", tool.key)} />
                  ))}
                </fieldset>
              ))}
            </div>
            {caption(th ? "ใช้ได้เฉพาะเครื่องมือที่บอท บทบาท และ ERP อนุญาตตรงกัน (Bot ∩ Role ∩ ERP)" : "Each tool requires all three permissions (Bot ∩ Role ∩ ERP).")}
          </section>}
        </div>
        <footer className="shrink-0 space-y-2">
          <output className="block text-sm">{counts(draft)}</output>
          <ChoiceCountNote th={th} />
          {error}
          <div className="flex flex-wrap gap-2">
            <button type="submit" data-testid="save-custom-role" className="cl-btn cl-btn-primary min-h-11"
              disabled={write.isPending || !draft.name_th.trim() || !draft.name_en.trim()}>{th ? "บันทึกบทบาท" : "Save role"}</button>
            <button type="button" className="cl-btn min-h-11" disabled={write.isPending} onClick={() => { write.reset(); setDraft(undefined); }}>{th ? "ยกเลิก" : "Cancel"}</button>
          </div>
        </footer>
      </form>
    );
  }
  const canManage = catalog.can_manage_all || catalog.can_manage_bot_only;
  const roleList = (
    <div className={`min-w-0 space-y-4 lg:order-first ${draft ? "hidden lg:block" : ""}`}>
      {!draft && error}
      {!draft && catalog.items.length > 0 && <ChoiceCountNote th={th} />}
      {catalog.items.length === 0 && (
        <div className="cl-progress-card space-y-2" data-testid="custom-roles-empty">
          <h3>{th ? "ยังไม่มีบทบาทกำหนดเอง" : "No custom roles yet"}</h3>
          <p className="text-sm opacity-80">
            {canManage
              ? th ? "เลือกบทบาทเริ่มต้นทางด้านซ้ายเพื่อสร้างบทบาทแรกขององค์กร" : "Choose a starter preset to create your organization's first custom role."
              : th ? "เฉพาะเจ้าของเวิร์กสเปซเท่านั้นที่สามารถสร้างและกำหนดบทบาทกำหนดเองได้"
                : "Only the workspace owner can create and assign custom roles."}
          </p>
        </div>
      )}
      {catalog.items.map(role => (
        <article className={`cl-progress-card space-y-2 ${draft && editing === role.id ? "ring-2 ring-[var(--ring)]" : ""}`} key={role.id}>
          <div className="flex flex-wrap items-center gap-2">
            <h3>{th ? role.name_th : role.name_en}</h3><span className="cl-badge">{role.category.replaceAll("_", " ")}</span>
          </div>
          <p className="text-sm opacity-80">{counts(role)}</p>
          {canManageRole(catalog, role) && (
            <div className="flex flex-wrap gap-2">
              {deleting === role.id ? <>
                <button type="button" disabled={write.isPending} className="cl-btn min-h-11 font-semibold" data-testid="confirm-delete-role"
                  onClick={() => write.mutate({ remove: role.id })}>{th ? "ยืนยันลบบทบาท" : "Confirm deletion"}</button>
                <button type="button" disabled={write.isPending} className="cl-btn min-h-11" onClick={() => setDeleting(undefined)}>{th ? "ยกเลิก" : "Cancel"}</button>
              </> : <>
                <button type="button" disabled={write.isPending || !!draft} className="cl-btn min-h-11" data-testid={`edit-role-${role.id}`} onClick={() => start(role)}>
                  <Pencil size={16} aria-hidden />{th ? "แก้ไข" : "Edit"}
                </button>
                <button type="button" disabled={write.isPending || !!draft} className="cl-btn min-h-11" data-testid={`delete-role-${role.id}`} onClick={() => setDeleting(role.id)}>
                  <Trash2 size={16} aria-hidden />{th ? "ลบ" : "Delete"}
                </button>
              </>}
            </div>
          )}
        </article>
      ))}
    </div>
  );
  return (
    <div className="grid grid-cols-1 items-start gap-4 lg:grid-cols-2">
      {editor ?? (canManage && (
        <section>
          <div className="cl-progress-card">
            <h2>{th ? "สร้างจากบทบาทเริ่มต้น" : "Start from a preset"}</h2>
            {catalog.presets.map(preset => {
              const id = preset.slug ?? preset.key ?? "";
              return (
                <button key={id} type="button" className="cl-grouped-row" data-testid={`preset-${id}`}
                  disabled={write.isPending || !canManageRole(catalog, preset)} onClick={() => start(preset)}>
                  {th ? preset.name_th ?? preset.label_th : preset.name_en ?? preset.label_en}<ChevronRight size={18} aria-hidden />
                </button>
              );
            })}
          </div>
          {caption(catalog.can_manage_all ? (th ? "เลือกต้นแบบแล้วปรับชื่อและสิทธิ์ก่อนบันทึก" : "Choose a preset, then edit names and permissions.")
            : th ? "เจ้าของกำหนดบทบาท ทีม AI มอบหมายชุดผู้ช่วยในหน้าตั้งค่า"
              : "Owners define roles. The AI team assigns assistant profiles in Settings.")}
        </section>
      ))}
      {roleList}
    </div>
  );
}

export function RoleAssignment({ memberId, choices, ids, th, onDone }: {
  memberId: string; choices: CustomRole[]; ids: string[]; th: boolean; onDone: () => void;
}) {
  const qc = useQueryClient();
  const [picked, setPicked] = useState(ids);
  const save = useMutation({
    mutationFn: () => assignCustomRoles(memberId, picked),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: accountsQueryRoot });
      onDone();
    },
  });
  return (
    <div className="cl-progress-card">
      {choices.map(role => (
        <Switch key={role.id} id={`assign-${role.id}`} label={th ? role.name_th : role.name_en} checked={picked.includes(role.id)}
          disabled={save.isPending} onChange={() => setPicked(picked.includes(role.id) ? picked.filter(id => id !== role.id) : [...picked, role.id])} />
      ))}
      {save.isError && <p className="cl-auth-alert" role="alert">{save.error.message}</p>}
      <div className="flex flex-wrap gap-2 pt-2">
        <button type="button" className="cl-btn cl-btn-primary min-h-11" data-testid="save-assignments" disabled={save.isPending}
          onClick={() => save.mutate()}>{th ? "บันทึก" : "Save"}</button>
        <button type="button" className="cl-btn min-h-11" disabled={save.isPending} onClick={onDone}>{th ? "ยกเลิก" : "Cancel"}</button>
      </div>
    </div>
  );
}
