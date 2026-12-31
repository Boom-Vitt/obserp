import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Archive, Blocks, Plus, RefreshCw, ShieldCheck } from "lucide-react";
import { createRef, useEffect, useRef, useState, type FormEvent, type RefObject } from "react";
import { useAuthSession } from "../../components/AuthGate";
import { useRecordView } from "../../components/RecordView";
import { useToast } from "../../components/ToastProvider";
import { useI18n } from "../../lib/i18n";
import { valueLabel } from "../../lib/labels";
import { bahtStringToSatang, formatSatangTHB, parseBahtInput } from "../../lib/money";
import {
  archiveORMRecord,
  fetchORMAudit,
  fetchORMModels,
  formatSatangBaht,
  groupORMRecords,
  installORMTemplate,
  searchORMRecords,
  upsertORMField,
  upsertORMModel,
  upsertORMRecord,
  type ORMField,
  type ORMFieldType,
  type ORMPredicate,
  type ORMRecord,
} from "../../lib/ormApi";

type StudioTab = "records" | "schema" | "pivot";
type TemplateCatalog = Awaited<ReturnType<typeof fetchORMModels>>;
type FilterTarget = { modelKey: string; field: string; type: ORMFieldType };
type ArchiveTarget = { modelKey: string } & (
  | { kind: "record"; id: string; revision: number }
  | { kind: "field"; id: string; label: string }
);

const auditLabels = new Map<string, [string, string]>([
  ["record_archive", ["เก็บถาวรรายการ", "Archive record"]],
  ["field_archive", ["เก็บถาวรฟิลด์", "Archive field"]],
  ["record_create", ["สร้างรายการ", "Create record"]],
  ["record_update", ["แก้ไขรายการ", "Update record"]],
  ["model_upsert", ["บันทึกตาราง", "Save table"]],
  ["field_upsert", ["บันทึกฟิลด์", "Save field"]],
  ["template_install", ["ติดตั้งแม่แบบ", "Install template"]],
]);

const bpsHint = "125 bps = 1.25%";

function displaysBaht(f: ORMField) {
  return f.field_type === "satang" || (f.field_type === "computed" && f.field_key.endsWith("_satang"));
}

function matchingStateKeys(states: string[], text: string) {
  if (!states.length || !text) return [];
  if (states.includes(text)) return [text];
  // A draft can survive a language switch. Only send the model's original key.
  const needle = text.toLowerCase();
  return states.filter((key) => [key, valueLabel(key, "th"), valueLabel(key, "en")]
    .some((alias) => alias?.toLowerCase() === needle));
}

function parseFilterDate(text: string): string | null {
  const iso = text.replace(/^(\d{2})\/(\d{2})\/(\d{4})$/, "$3-$2-$1");
  if (!/^\d{4}-\d{2}-\d{2}$/.test(iso)) return null;
  const [year, month, day] = iso.split("-").map(Number);
  if (!year || month < 1 || month > 12 || !day) return null;
  const leap = year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0);
  const days = [31, leap ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];
  return day <= days[month - 1] ? iso : null;
}

export default function StudioPage() {
  const { ready, session } = useAuthSession();
  const { locale, t } = useI18n();
  const th = locale === "th";
  const tx = (thText: string, enText: string) => (th ? thText : enText);
  const { pushToast } = useToast();
  const queryClient = useQueryClient();

  const [selectedModelKey, setSelectedModelKey] = useState<string>("");
  const [tab, setTab] = useState<StudioTab>("records");
  const activeTab = useRef<HTMLButtonElement>(null);
  const [archiveTarget, setArchiveTarget] = useState<ArchiveTarget | null>(null);
  const archiveDialog = useRef<HTMLDialogElement>(null);
  const archiveTrigger = useRef<HTMLButtonElement | null>(null);
  const cancelButton = useRef<HTMLButtonElement>(null);
  const submittingArchive = useRef(false);

  // Pivot state
  const [groupBy, setGroupBy] = useState("state");

  // Create Model form
  const [showNewModel, setShowNewModel] = useState(false);
  const [templateScope, setTemplateScope] = useState<string | null>(null);
  const [templateReview, setTemplateReview] = useState<{
    catalog: TemplateCatalog;
    template: TemplateCatalog["templates"][number];
    trigger: HTMLButtonElement;
    dialog: RefObject<HTMLDialogElement | null>;
  } | null>(null);
  const templateAlert = useRef<HTMLParagraphElement>(null);
  const cancelTemplateButton = useRef<HTMLButtonElement>(null);
  const submittingTemplate = useRef(false);
  const [newModelKey, setNewModelKey] = useState("x_");
  const [newModelLabelEN, setNewModelLabelEN] = useState("");
  const [newModelLabelTH, setNewModelLabelTH] = useState("");
  const [newModelModule, setNewModelModule] = useState("custom");
  const [newModelTarget, setNewModelTarget] = useState("");
  const [newModelStates, setNewModelStates] = useState("draft,approved,done");

  // Add Field form
  const [fieldKey, setFieldKey] = useState("");
  const [fieldLabelEN, setFieldLabelEN] = useState("");
  const [fieldType, setFieldType] = useState<ORMFieldType>("text");
  const [fieldRequired, setFieldRequired] = useState(false);
  const [fieldUnique, setFieldUnique] = useState(false);
  const [fieldOptions, setFieldOptions] = useState("");
  const [fieldTargetModel, setFieldTargetModel] = useState("");
  const [fieldFormula, setFieldFormula] = useState("");

  // Dynamic Record form
  const [editingRecord, setEditingRecord] = useState<ORMRecord | null>(null);
  const [recordTargetRef, setRecordTargetRef] = useState("");
  const [recordInputs, setRecordInputs] = useState<Record<string, string>>({});

  const modelsQuery = useQuery({
    queryKey: ["orm", "models"],
    queryFn: fetchORMModels,
    enabled: ready,
    retry: false,
  });

  const models = modelsQuery.data?.models ?? [];
  const activeModel = models.find((m) => m.model_key === selectedModelKey) ?? models[0] ?? null;
  const activeKey = activeModel?.model_key ?? "";
  const activeFields = (activeModel?.fields ?? []).filter((f) => !f.archived_at);

  // The draft can target another field while the last valid search is still displayed.
  const fieldTypeFor = (field: string) => field === "state" || field === "target_ref"
    ? "text" : activeFields.find((f) => f.field_key === field)?.field_type;
  const isCurrentFilter = (target: FilterTarget) => target.modelKey === activeKey && target.type === fieldTypeFor(target.field);
  const defaultTarget: FilterTarget = { modelKey: activeKey, field: "state", type: "text" };
  const [filterTarget, setFilterTarget] = useState(defaultTarget);
  const [filterOp, setFilterOp] = useState<ORMPredicate["op"]>("=");
  const [filterVal, setFilterVal] = useState("");
  const [applied, setApplied] = useState<{ target: FilterTarget; predicate: ORMPredicate } | null>(null);
  const appliedDomain = applied && isCurrentFilter(applied.target) ? [applied.predicate] : [];
  if (applied && !appliedDomain.length) setApplied(null);
  if (!isCurrentFilter(filterTarget)) {
    setFilterTarget(defaultTarget);
    setFilterOp("=");
    setFilterVal("");
  }

  const recordsQuery = useQuery({
    queryKey: ["orm", "records", activeKey, appliedDomain, modelsQuery.dataUpdatedAt],
    queryFn: () =>
      searchORMRecords({
        model_key: activeKey,
        domain: appliedDomain,
        expand: true,
        limit: 100,
      }),
    enabled: ready && activeKey !== "" && modelsQuery.isSuccess && !modelsQuery.isFetching,
    retry: false,
  });
  const records = recordsQuery.data?.items ?? [];
  const matches = recordsQuery.data?.total ?? records.length;

  const filterMeta = activeFields.find((f) => f.field_key === filterTarget.field);
  const bahtFilter = filterMeta && displaysBaht(filterMeta);
  const numericFilter = bahtFilter || filterMeta?.field_type === "integer" ||
    filterMeta?.field_type === "bps" || filterMeta?.field_type === "computed";
  const dateFilter = filterMeta?.field_type === "date";
  const dateHint = tx("วัน/เดือน/ปี ค.ศ. เช่น 16/12/2026 หรือ YYYY-MM-DD", "DD/MM/YYYY or YYYY-MM-DD");
  const allowContains = !numericFilter && !dateFilter;
  const effectiveOp = !allowContains && filterOp === "ilike" ? "=" : filterOp;
  const stateChoices = filterTarget.field === "state" && effectiveOp === "=" ? activeModel?.states ?? [] : [];
  const stateMatches = matchingStateKeys(stateChoices, filterVal.trim());
  const ambiguousState = stateMatches.length > 1;
  const stateChoiceLabel = (key: string) => {
    const label = valueLabel(key, locale);
    const duplicate = stateChoices.some((other) => other !== key && valueLabel(other, locale) === label);
    return duplicate ? `${label} (${key})` : label;
  };
  // Money is shown and typed in baht, so a template label's "(สตางค์)" unit reads "(บาท)".
  const fieldLabel = (f: ORMField) => (th ? f.label_th : f.label_en).replace(/\((สตางค์|satang)\)/i, th ? "(บาท)" : "(baht)");
  const fieldName = (key: string) => {
    const f = activeFields.find((x) => x.field_key === key);
    return f ? fieldLabel(f) : key;
  };
  const numericKeys = activeFields
    .filter((f) => f.field_type === "satang" || f.field_type === "integer" || f.field_type === "computed")
    .map((f) => f.field_key);

  const groupQuery = useQuery({
    queryKey: ["orm", "group", activeKey, groupBy, numericKeys],
    queryFn: () =>
      groupORMRecords({
        model_key: activeKey,
        group_by: groupBy,
        agg_fields: numericKeys,
      }),
    enabled: ready && activeKey !== "" && tab === "pivot",
    retry: false,
  });

  const auditQuery = useQuery({
    queryKey: ["orm", "audit", activeKey],
    queryFn: () => fetchORMAudit(activeKey, 40),
    enabled: ready && activeKey !== "" && tab === "pivot",
    retry: false,
  });

  const invalidateAll = () => {
    // The updated model snapshot triggers records only after the predicate has been checked.
    void queryClient.invalidateQueries({ queryKey: ["orm"], predicate: (q) => q.queryKey[1] !== "records" });
  };

  const templateCatalog = ready && showNewModel && modelsQuery.isSuccess && modelsQuery.data.can_manage_schema
    ? modelsQuery.data : null;
  // A failure can outlive its preview, but never the initiating session or permissions.
  const currentScope = ready && modelsQuery.data?.can_manage_schema ? JSON.stringify([
    session?.org_id, session?.user_id ?? session?.email, session?.session_id, session?.operating_site,
    session?.role, session?.roles, session?.permissions, modelsQuery.data.role,
  ]) : null;
  if (templateScope && templateScope !== currentScope) setTemplateScope(null);
  // A refreshed list can change the meaning of the same template ID or model key.
  if (templateReview && (templateReview.catalog !== templateCatalog || templateScope !== currentScope)) setTemplateReview(null);
  const preview = templateReview?.template;
  const existingKey = preview && models.some((m) => m.model_key === preview.model_key);
  useEffect(() => {
    const dialog = templateReview?.dialog.current;
    if (!dialog || !templateReview) return;
    dialog.showModal();
    cancelTemplateButton.current?.focus();
    return () => {
      if (dialog.hasAttribute("open")) dialog.close();
      const trigger = templateReview.trigger;
      (document.body.contains(trigger) ? trigger : activeTab.current)?.focus();
    };
  }, [templateReview]);

  const installTemplateMut = useMutation({
    // Do not queue a schema change for a later connection.
    networkMode: "always",
    retry: false,
    mutationFn: async (template: TemplateCatalog["templates"][number]) => {
      const res = await installORMTemplate(template.id);
      if (!res.ok || res.model?.model_key !== template.model_key) throw new Error("Template installation failed");
      return res.model;
    },
    onSuccess: (model, template) => {
      if (templateReview?.dialog.current?.hasAttribute("open") && templateReview.template === template &&
          queryClient.getQueryData(["orm", "models"]) === templateReview.catalog) {
        setTemplateReview(null);
        setSelectedModelKey(model.model_key);
        pushToast(tx(`ติดตั้งแม่แบบ ${model.label_th} แล้ว`, `Installed template ${model.label_en}`), "success");
      }
      invalidateAll();
    },
    onError: () => {
      // A lost response can mean the write succeeded. Refresh before allowing another confirmation.
      if (templateScope && queryClient.getQueryData<TemplateCatalog>(["orm", "models"])?.can_manage_schema) {
        void queryClient.invalidateQueries({ queryKey: ["orm", "models"], exact: true });
      }
    },
    onSettled: () => { submittingTemplate.current = false; },
  });
  const templateNotice = templateScope && installTemplateMut.isError ? (
    <p ref={templateAlert} role="alert" tabIndex={-1}>
      {tx("ยืนยันผลการติดตั้งไม่ได้ กรุณาตรวจสอบตารางก่อนลองอีกครั้ง", "Could not verify installation. Check the table before retrying.")}
    </p>
  ) : null;
  useEffect(() => {
    if (!installTemplateMut.isError) return;
    if (modelsQuery.isError) templateAlert.current?.focus();
    else cancelTemplateButton.current?.focus();
  }, [installTemplateMut.isError, modelsQuery.isError]);
  const cancelTemplate = () => {
    if (!submittingTemplate.current) setTemplateReview(null);
  };
  const confirmTemplate = () => {
    const current = queryClient.getQueryState(["orm", "models"]);
    if (!templateReview?.dialog.current?.hasAttribute("open") || submittingTemplate.current ||
        current?.data !== templateReview.catalog || current.isInvalidated ||
        current.status !== "success" || current.fetchStatus !== "idle") return;
    // The pending state is published after a second click could arrive.
    submittingTemplate.current = true;
    installTemplateMut.mutate(templateReview.template);
  };

  const createModelMut = useMutation({
    mutationFn: upsertORMModel,
    onSuccess: (res) => {
      setSelectedModelKey(res.model.model_key);
      setShowNewModel(false);
      setNewModelKey("x_");
      setNewModelLabelEN("");
      setNewModelLabelTH("");
      pushToast(tx(`สร้างโมเดล ${res.model.model_key} แล้ว`, `Saved model ${res.model.model_key}`), "success");
      invalidateAll();
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const upsertFieldMut = useMutation({
    mutationFn: upsertORMField,
    onSuccess: () => {
      setFieldKey("");
      setFieldLabelEN("");
      setFieldFormula("");
      setFieldOptions("");
      pushToast(tx("บันทึกโครงสร้างฟิลด์แล้ว", "Field schema updated"), "success");
      invalidateAll();
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const saveRecordMut = useMutation({
    mutationFn: upsertORMRecord,
    onSuccess: () => {
      setEditingRecord(null);
      setRecordInputs({});
      setRecordTargetRef("");
      pushToast(tx("บันทึกข้อมูลสำเร็จ", "Record saved"), "success");
      invalidateAll();
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  useEffect(() => {
    const dialog = archiveDialog.current;
    if (dialog && !dialog.open) dialog.showModal();
    cancelButton.current?.focus();
    return () => { if (dialog?.open) dialog.close(); };
  }, [archiveTarget]);

  const closeArchive = (focus: HTMLButtonElement | null) => {
    archiveDialog.current?.close();
    setArchiveTarget(null);
    archiveTrigger.current = null;
    (document.body.contains(focus) ? focus : activeTab.current)?.focus();
  };
  const archiveMut = useMutation({
    retry: false,
    mutationFn: async (target: ArchiveTarget) => {
      const result = target.kind === "record"
        ? await archiveORMRecord(target.modelKey, target.id, target.revision)
        : await upsertORMField({ model_key: target.modelKey, action: "archive", field_key: target.id });
      if (!result.ok) throw new Error("Archive failed");
    },
    onSuccess: (_, target) => {
      // After refresh the initiating row is gone. Keep focus in its view.
      closeArchive(activeTab.current);
      pushToast(target.kind === "record" ? tx("เก็บถาวรรายการแล้ว", "Record archived") : tx("เก็บถาวรฟิลด์แล้ว", "Field archived"), "success");
      invalidateAll();
    },
    onSettled: () => { submittingArchive.current = false; },
  });
  const openArchive = (trigger: HTMLButtonElement, target: ArchiveTarget) => {
    if (submittingArchive.current || archiveTarget) return;
    archiveMut.reset();
    archiveTrigger.current = trigger;
    setArchiveTarget(target);
  };
  const cancelArchive = () => {
    if (archiveTarget && !submittingArchive.current) closeArchive(archiveTrigger.current);
  };
  const archiveAllowed = archiveTarget?.modelKey === activeKey &&
    (archiveTarget.kind === "record" || modelsQuery.data?.can_manage_schema);
  const confirmArchive = () => {
    if (!archiveTarget || !archiveAllowed || submittingArchive.current) return;
    // React Query publishes isPending on the next render, after a second click could arrive.
    submittingArchive.current = true;
    archiveMut.mutate(archiveTarget);
  };

  const handleCreateModel = (e: FormEvent) => {
    e.preventDefault();
    const states = newModelStates
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
    const transitions: Record<string, string[]> = {};
    for (let i = 0; i < states.length; i++) {
      transitions[states[i]] = states.filter((_, j) => j !== i);
    }
    createModelMut.mutate({
      model_key: newModelKey.trim(),
      label_en: newModelLabelEN.trim(),
      label_th: newModelLabelTH.trim() || newModelLabelEN.trim(),
      module: newModelModule,
      extends_target: newModelTarget.trim() || undefined,
      states,
      transitions,
    });
  };

  const handleAddField = (e: FormEvent) => {
    e.preventDefault();
    if (!activeModel) return;
    upsertFieldMut.mutate({
      model_key: activeModel.model_key,
      action: "upsert",
      field_key: fieldKey.trim(),
      label_en: fieldLabelEN.trim(),
      label_th: fieldLabelEN.trim(),
      field_type: fieldType,
      required: fieldRequired,
      unique_in_org: fieldUnique,
      options:
        fieldType === "selection"
          ? fieldOptions
              .split(",")
              .map((o) => o.trim())
              .filter(Boolean)
          : undefined,
      target_model: fieldType === "many2one" || fieldType === "many2many" ? fieldTargetModel.trim() : undefined,
      formula: fieldType === "computed" ? fieldFormula.trim() : undefined,
    });
  };

  const handleFilter = (e: FormEvent) => {
    e.preventDefault();
    const text = filterVal.trim();
    if (!text) {
      setApplied(null);
      return;
    }
    if (ambiguousState) return;
    let value: string | number = stateMatches[0] ?? text;
    if (dateFilter) {
      const date = parseFilterDate(text);
      if (!date) {
        pushToast(tx(`กรุณาระบุวันที่ที่ถูกต้องในรูปแบบ ${dateHint}`, `Enter a valid date using ${dateHint}`), "error");
        return;
      }
      value = date;
    } else if (bahtFilter) {
      // Validate grouping before removing separators from a displayed baht amount.
      const satang = /^-?฿?(?:\d+|\d{1,3}(?:,\d{3})+)(?:\.\d{1,2})?$/.test(text)
        ? bahtStringToSatang(text.replace(/[฿,]/g, ""))
        : null;
      if (satang === null) {
        pushToast(tx("กรุณาระบุจำนวนเงินเป็นบาท เช่น 1,250.50", "Enter an amount in baht, e.g. 1,250.50"), "error");
        return;
      }
      value = satang;
    } else if (numericFilter) {
      value = Number(text);
      if (!/^[+-]?\d+$/.test(text) || !Number.isSafeInteger(value)) {
        pushToast(filterMeta?.field_type === "bps"
          ? tx("กรุณาระบุจำนวนเต็มในหน่วย bps เช่น 5333", "Enter a whole number in bps, e.g. 5333")
          : tx("กรุณาระบุจำนวนเต็มในช่วงที่รองรับ", "Enter a whole number within the supported range"), "error");
        return;
      }
    }
    setApplied({ target: filterTarget, predicate: { field: filterTarget.field, op: effectiveOp, value } });
  };

  const handleSaveRecord = (e: FormEvent) => {
    e.preventDefault();
    if (!activeModel) return;
    const data: Record<string, unknown> = {};
    for (const f of activeFields) {
      if (f.field_type === "computed" || (editingRecord && f.readonly)) continue;
      const raw = recordInputs[f.field_key];
      if (raw === undefined || raw.trim() === "") continue;
      const name = fieldLabel(f);
      if (f.field_type === "satang") {
        // Money is typed in baht (a refund may be negative) and stored in satang.
        const text = raw.trim();
        const neg = text.startsWith("-");
        const parsed = parseBahtInput(neg ? text.slice(1) : text);
        if (parsed === null) {
          pushToast(tx(`ฟิลด์ ${name}: กรุณาระบุจำนวนเงินเป็นบาท เช่น 1,250.50`, `${name}: enter an amount in baht, e.g. 1,250.50`), "error");
          return;
        }
        data[f.field_key] = neg ? -parsed : parsed;
      } else if (f.field_type === "integer" || f.field_type === "bps") {
        const parsed = Number(raw.trim());
        if (f.field_type === "bps" && (!/^\+?\d+$/.test(raw.trim()) || parsed > 10000)) {
          pushToast(tx(`กรอก ${name} เป็นจำนวนเต็ม 0–10000 bps`, `Enter ${name} as a whole number from 0 to 10000 bps`), "error");
          return;
        }
        if (!Number.isSafeInteger(parsed)) {
          pushToast(tx(`ฟิลด์ ${name} ต้องเป็นจำนวนเต็ม`, `${name} must be a whole number`), "error");
          return;
        }
        data[f.field_key] = parsed;
      } else if (f.field_type === "boolean") {
        data[f.field_key] = raw.trim().toLowerCase() === "true";
      } else if (f.field_type === "many2many") {
        data[f.field_key] = raw
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean);
      } else {
        data[f.field_key] = raw.trim();
      }
    }
    saveRecordMut.mutate({
      model_key: activeModel.model_key,
      id: editingRecord?.id,
      target_ref: recordTargetRef.trim() || undefined,
      data,
      expected_revision: editingRecord?.revision,
    });
  };

  const startEditRecord = (rec: ORMRecord) => {
    setEditingRecord(rec);
    setRecordTargetRef(rec.target_ref ?? "");
    const next: Record<string, string> = {};
    for (const f of activeFields) {
      const val = rec.data[f.field_key];
      if (val !== undefined && val !== null) {
        next[f.field_key] = Array.isArray(val) ? val.join(",") : f.field_type === "satang" ? formatSatangTHB(Number(val)) : String(val);
      }
    }
    setRecordInputs(next);
  };

  const renderFieldValue = (f: ORMField, rec: ORMRecord): string => {
    const val = f.field_type === "computed" ? rec.computed?.[f.field_key] : rec.data[f.field_key];
    if (val === undefined || val === null || val === "") return "—";
    if (displaysBaht(f)) {
      return formatSatangBaht(val);
    }
    if (f.field_type === "bps" && typeof val === "number" && Number.isSafeInteger(val) && val >= 0 && val <= 10000) {
      const digits = String(val).padStart(3, "0");
      return `${val} bps (${digits.slice(0, -2)}.${digits.slice(-2)}%)`;
    }
    if (Array.isArray(val)) return val.join(", ");
    return String(val);
  };

  const record = useRecordView<ORMRecord>((rec) => [
    { label: tx("รหัส", "ID"), value: rec.id },
    ...(activeModel?.states.length ? [{ label: tx("สถานะ", "State"), value: rec.state }] : []),
    ...activeFields.map((f) => ({ label: fieldLabel(f), value: renderFieldValue(f, rec) })),
  ]);

  return (
    <section aria-labelledby="title-studio" className="space-y-4">
      <div className="cl-page-head">
        <div>
          <h1 id="title-studio" className="cl-page-title" data-testid="page-title">
            <span className="inline-flex items-center gap-2">
              <Blocks size={22} aria-hidden />
              {tx("สตูดิโอสร้างตารางข้อมูล", "Table studio")}
            </span>
          </h1>
          <p className="cl-page-sub">
            {tx(
              "สร้างตารางข้อมูลของบริษัทเอง เพิ่มฟิลด์ สูตรคำนวณเงินเป็นบาท และขั้นตอนอนุมัติ ข้อมูลแต่ละบริษัทแยกจากกันเสมอ",
              "Build your company's own tables: add fields, baht formulas and approval steps. Each company's data stays separate.",
            )}
          </p>
        </div>
        <div className="cl-row">
          {modelsQuery.isSuccess && modelsQuery.data.persistence && <span className="cl-badge whitespace-normal [overflow-wrap:anywhere]" data-testid="orm-persistence-badge">
            <ShieldCheck size={13} className="shrink-0" aria-hidden />
            {modelsQuery.data?.persistence === "postgres"
              ? tx("บันทึกถาวร · แยกข้อมูลตามบริษัท", "Saved · each company kept apart")
              : tx("เก็บชั่วคราวในหน่วยความจำ", "Temporary in-memory storage")}
          </span>}
          <button type="button" className="cl-btn" onClick={() => invalidateAll()}>
            <RefreshCw size={13} aria-hidden />
            {t("refresh")}
          </button>
        </div>
      </div>

      {modelsQuery.isLoading ? (
        <div className="cl-card text-xs">{t("loadingWorkspace")}</div>
      ) : modelsQuery.isError ? (
        <div className="cl-card cl-row justify-between" role="alert">
          <span className="text-xs">{modelsQuery.error.message}</span>
          <button type="button" className="cl-btn text-xs" onClick={() => void modelsQuery.refetch()}>
            {t("retry")}
          </button>
        </div>
      ) : (
        <>
          <div className="cl-card space-y-3" data-testid="orm-templates-card">
            <div className="cl-row justify-between">
              <label className="cl-row text-sm min-w-0">
                <strong>{tx("ตารางข้อมูล", "Table")}</strong>
                {/* A select is as wide as its longest option; on a phone it must shrink to the row. */}
                <select
                  className="cl-input max-w-full"
                  data-testid="orm-model-select"
                  value={activeKey}
                  onChange={(e) => {
                    setSelectedModelKey(e.target.value);
                    setEditingRecord(null);
                  }}
                >
                  {models.map((m) => (
                    <option key={m.model_key} value={m.model_key}>
                      {th ? m.label_th : m.label_en} ({tx(`${m.record_count} รายการ`, `${m.record_count} records`)})
                    </option>
                  ))}
                </select>
              </label>
              {modelsQuery.data?.can_manage_schema ? (
                <button
                  type="button"
                  className="cl-btn cl-btn-primary text-xs"
                  aria-expanded={showNewModel}
                  onClick={() => setShowNewModel((v) => !v)}
                >
                  <Plus size={13} aria-hidden />
                  {tx("สร้างตารางใหม่", "New table")}
                </button>
              ) : (
                <span className="cl-badge text-xs whitespace-normal [overflow-wrap:anywhere]">
                  {tx("ดูและบันทึกข้อมูลได้ แก้โครงสร้างได้เฉพาะเจ้าของหรือผู้ดูแล", "You can view and record data; only owners and admins change the structure")}
                </span>
              )}
            </div>

            {!preview && templateNotice}
            {templateCatalog && templateCatalog.templates?.length > 0 ? (
              <div className="flex flex-wrap items-center gap-1.5 border-t pt-3 text-xs">
                <span className="cl-page-sub">{tx("เริ่มจากเทมเพลต", "Start from a template")}</span>
                {templateCatalog.templates.map((tpl) => {
                  const keyInUse = models.some((m) => m.model_key === tpl.model_key);
                  return (
                    <button
                      key={tpl.id}
                      type="button"
                      className="cl-btn text-xs"
                      aria-haspopup="dialog"
                      aria-disabled={installTemplateMut.isPending}
                      onClick={(e) => {
                        if (submittingTemplate.current || installTemplateMut.isPending || templateReview) return;
                        installTemplateMut.reset();
                        setTemplateScope(currentScope);
                        setTemplateReview({ catalog: templateCatalog, template: tpl, trigger: e.currentTarget, dialog: createRef() });
                      }}
                      title={th ? tpl.summary_th : tpl.summary_en}
                    >
                      {tx(`ตรวจสอบ ${tpl.label_th}`, `Review ${tpl.label_en}`)}
                      {keyInUse ? tx(" (มีตารางแล้ว)", " (existing table)") : null}
                    </button>
                  );
                })}
              </div>
            ) : null}

            {showNewModel ? (
              <form className="grid gap-2 border-t pt-3 grid-cols-[repeat(auto-fit,minmax(min(100%,220px),1fr))]" onSubmit={handleCreateModel}>
                <input
                  className="cl-input min-w-0 w-full text-xs"
                  placeholder="model_key (e.g. x_cssd_sterile_batch)"
                  value={newModelKey}
                  onChange={(e) => setNewModelKey(e.target.value)}
                  required
                />
                <input
                  className="cl-input min-w-0 w-full text-xs"
                  placeholder="Label EN (e.g. CSSD Sterile Lot)"
                  value={newModelLabelEN}
                  onChange={(e) => setNewModelLabelEN(e.target.value)}
                  required
                />
                <input
                  className="cl-input min-w-0 w-full text-xs"
                  placeholder="ชื่อภาษาไทย"
                  value={newModelLabelTH}
                  onChange={(e) => setNewModelLabelTH(e.target.value)}
                />
                <select className="cl-input min-w-0 w-full text-xs" value={newModelModule} onChange={(e) => setNewModelModule(e.target.value)}>
                  {(modelsQuery.data?.modules ?? ["accounting", "supply", "ops", "hr", "custom"]).map((mod) => (
                    <option key={mod} value={mod}>
                      {mod}
                    </option>
                  ))}
                </select>
                <select className="cl-input min-w-0 w-full text-xs" value={newModelTarget} onChange={(e) => setNewModelTarget(e.target.value)}>
                  <option value="">{tx("ไม่ผูกตารางหลัก", "Standalone model")}</option>
                  {(modelsQuery.data?.extensible_targets ?? []).map((tgt) => (
                    <option key={tgt} value={tgt}>
                      extends: {tgt}
                    </option>
                  ))}
                </select>
                <input
                  className="cl-input min-w-0 w-full text-xs"
                  placeholder="Workflow states (comma-separated)"
                  value={newModelStates}
                  onChange={(e) => setNewModelStates(e.target.value)}
                />
                <div className="cl-row col-span-full">
                  <button type="submit" className="cl-btn cl-btn-primary text-xs" disabled={createModelMut.isPending}>
                    {tx("บันทึกโมเดล", "Save Model")}
                  </button>
                </div>
              </form>
            ) : null}
          </div>

          {activeModel ? (
            <div className="cl-card space-y-3" data-testid="orm-active-model-card">
              <div className="cl-row justify-between">
                <strong className="text-sm">{th ? activeModel.label_th : activeModel.label_en}</strong>
                <div className="cl-row" role="tablist" aria-label={tx("มุมมองตาราง", "Table views")}>
                  {(
                    [
                      ["records", "รายการข้อมูล", "Records"],
                      ["schema", "โครงสร้างฟิลด์", "Fields"],
                      ["pivot", "สรุปและประวัติแก้ไข", "Summary and change log"],
                    ] as const
                  ).map(([id, thLabel, enLabel]) => (
                    <button
                      key={id}
                      ref={tab === id ? activeTab : null}
                      type="button"
                      role="tab"
                      aria-selected={tab === id}
                      className={`cl-btn text-xs${tab === id ? " cl-btn-primary" : ""}`}
                      onClick={() => setTab(id)}
                    >
                      {th ? thLabel : enLabel}
                    </button>
                  ))}
                </div>
              </div>

              {tab === "records" ? (
                <div className="space-y-3">
                  <form className="cl-row text-xs" onSubmit={handleFilter}>
                    <select
                      className="cl-input max-w-full min-w-0 text-xs"
                      aria-label={tx("กรองตาม", "Filter by")}
                      value={filterTarget.field}
                      onChange={(e) => {
                        const field = e.target.value;
                        const type = fieldTypeFor(field);
                        if (!type) return;
                        setFilterTarget({ modelKey: activeKey, field, type });
                        setFilterVal("");
                      }}
                    >
                      <option value="state">{tx("สถานะ", "Status")}</option>
                      <option value="target_ref">{tx("รายการที่อ้างถึง", "Linked record")}</option>
                      {activeFields.map((f) => (
                        <option key={f.field_key} value={f.field_key}>
                          {fieldLabel(f)}
                        </option>
                      ))}
                    </select>
                    <select className="cl-input max-w-full min-w-0 text-xs" aria-label={tx("เงื่อนไข", "Condition")} value={effectiveOp} onChange={(e) => setFilterOp(e.target.value as ORMPredicate["op"])}>
                      <option value="=">{tx("เท่ากับ", "is")}</option>
                      {allowContains && <option value="ilike">{tx("มีคำว่า", "contains")}</option>}
                      <option value=">">{tx("มากกว่า", "more than")}</option>
                      <option value=">=">{tx("ตั้งแต่", "at least")}</option>
                      <option value="<">{tx("น้อยกว่า", "less than")}</option>
                    </select>
                    <input
                      className="cl-input min-w-0 flex-1 text-xs"
                      placeholder={tx("ค่าที่ค้นหา", "Filter value")}
                      aria-label={tx("ค่าที่ค้นหา", "Filter value")}
                      list={stateChoices.length ? "orm-state-choices" : undefined}
                      aria-invalid={ambiguousState || undefined}
                      aria-describedby={ambiguousState ? "orm-state-error" : dateFilter ? "orm-date-hint" : filterMeta?.field_type === "bps" ? "orm-bps-hint" : undefined}
                      inputMode={bahtFilter ? "decimal" : numericFilter ? "numeric" : undefined}
                      value={filterVal}
                      onChange={(e) => setFilterVal(e.target.value)}
                    />
                    {stateChoices.length > 0 && (
                      <datalist id="orm-state-choices">
                        {stateChoices.map((key) => <option key={key} value={key} label={stateChoiceLabel(key)} />)}
                      </datalist>
                    )}
                    {ambiguousState && (
                      <span id="orm-state-error" role="alert" className="[overflow-wrap:anywhere]">
                        {tx("ชื่อนี้ตรงกับหลายสถานะ กรุณาใช้รหัสใดรหัสหนึ่ง", "Multiple states match. Enter one of these keys")} ({stateMatches.join(", ")})
                      </span>
                    )}
                    {filterMeta?.field_type === "bps" && <span id="orm-bps-hint">{bpsHint}</span>}
                    {dateFilter && <span id="orm-date-hint">{dateHint}</span>}
                    <button type="submit" className="cl-btn text-xs">
                      {tx("กรอง", "Filter")}
                    </button>
                    {appliedDomain.length > 0 ? (
                      <button
                        type="button"
                        className="cl-btn text-xs"
                        onClick={() => {
                          setFilterVal("");
                          setApplied(null);
                        }}
                      >
                        {tx("ล้าง", "Clear")}
                      </button>
                    ) : null}
                  </form>

                  {record.view}
                  {recordsQuery.isPending || (recordsQuery.isFetching && !records.length) ? (
                    <p role="status">{tx("กำลังโหลดรายการ…", "Loading records…")}</p>
                  ) : recordsQuery.isError ? (
                    <div className="cl-row" role="alert">
                      {tx("โหลดรายการไม่สำเร็จ", "Could not load records.")}
                      <button type="button" className="cl-btn" onClick={() => void recordsQuery.refetch()}>{t("retry")}</button>
                    </div>
                  ) : appliedDomain.length ? (
                    <p role="status" className="text-xs">
                      {!records.length && <span className="block">
                        {tx("ไม่พบรายการที่ตรงกับตัวกรอง กดล้างเพื่อดูรายการทั้งหมด", "No records match this filter. Choose Clear to see all records.")}
                      </span>}
                      {tx(`ตรงกับตัวกรอง ${matches} รายการ`, `Matches: ${matches}`)}
                      {activeModel.record_count != null && tx(` · ทั้งหมด ${activeModel.record_count} รายการ`, ` · Table total: ${activeModel.record_count}`)}
                    </p>
                  ) : !records.length ? (
                    <p role="status">{tx("ยังไม่มีรายการในตารางนี้", "No records in this table yet.")}</p>
                  ) : null}
                  {recordsQuery.isSuccess && records.length > 0 && (
                    <div className="overflow-x-auto cl-fit-frame" role="region" aria-label={tx("รายการข้อมูล", "Records")} tabIndex={0}>
                      <table className="cl-table cl-table-stack text-xs">
                        <thead>
                          <tr>
                            <th className="min-w-32">{tx("รหัส", "ID")}</th>
                            {activeModel.states.length > 0 ? <th className="min-w-32">{tx("สถานะ", "State")}</th> : null}
                            {activeFields.map((f) => (
                              <th key={f.field_key} className="wrap min-w-32 [overflow-wrap:anywhere]">{fieldLabel(f)}</th>
                            ))}
                            <th className="min-w-72">{tx("การทำงาน", "Actions")}</th>
                          </tr>
                        </thead>
                        <tbody>
                          {records.map((rec) => {
                            const nextStates = activeModel.transitions[rec.state ?? ""] ?? [];
                            return (
                              <tr key={rec.id} {...record.rowProps(rec)}>
                                <td className="font-mono whitespace-normal! [overflow-wrap:anywhere]" data-label={tx("รหัส", "ID")}>{rec.id}</td>
                                {activeModel.states.length > 0 ? (
                                  <td data-label={tx("สถานะ", "State")}>
                                    <span className="cl-badge whitespace-normal! overflow-visible! [overflow-wrap:anywhere]">{valueLabel(rec.state, locale)}</span>
                                  </td>
                                ) : null}
                                {activeFields.map((f) => (
                                  <td key={f.field_key} className="tabular-nums whitespace-normal! [overflow-wrap:anywhere]" data-label={fieldLabel(f)}>
                                    {renderFieldValue(f, rec)}
                                  </td>
                                ))}
                                <td className="flex-col" data-label={tx("การทำงาน", "Actions")}>
                                  <div className="cl-row min-w-0 [&>button]:flex-none [&>button]:max-w-full [&>button]:min-w-11">
                                    <button type="button" className="cl-btn text-xs" onClick={() => startEditRecord(rec)}>
                                      {tx("แก้ไข", "Edit")}
                                    </button>
                                    {nextStates.slice(0, 2).map((st) => (
                                      <button
                                        key={st}
                                        type="button"
                                        className="cl-btn text-xs"
                                        aria-label={tx(`เปลี่ยนสถานะรายการ ${rec.id} เป็น ${valueLabel(st, locale)}`, `Change record ${rec.id} state to ${valueLabel(st, locale)}`)}
                                        onClick={() =>
                                          saveRecordMut.mutate({
                                            model_key: activeModel.model_key,
                                            id: rec.id,
                                            state: st,
                                            data: {},
                                            expected_revision: rec.revision,
                                          })
                                        }
                                      >
                                        → {valueLabel(st, locale)}
                                      </button>
                                    ))}
                                    <button
                                      type="button"
                                      className="cl-btn min-h-11 min-w-11 justify-center text-xs"
                                      aria-label={`${tx("เก็บถาวรรายการ", "Archive record")} ${rec.id}`}
                                      aria-haspopup="dialog"
                                      onClick={(e) => openArchive(e.currentTarget, { kind: "record", modelKey: activeKey, id: rec.id, revision: rec.revision })}
                                    >
                                      <Archive size={14} aria-hidden />
                                      {tx("เก็บถาวรรายการ", "Archive record")}
                                    </button>
                                  </div>
                                </td>
                              </tr>
                            );
                          })}
                        </tbody>
                      </table>
                    </div>
                  )}

                  <form className="grid items-end gap-2 border-t pt-3 grid-cols-[repeat(auto-fit,minmax(min(100%,220px),1fr))]" onSubmit={handleSaveRecord}>
                    <div className="col-span-full text-xs font-semibold">
                      {editingRecord ? tx("แก้ไขรายการ", "Edit record") : tx("เพิ่มรายการใหม่", "Create Record")}
                    </div>
                    {activeModel.extends_target ? (
                      <input
                        className="cl-input min-w-0 w-full text-xs"
                        placeholder={tx("รหัสรายการที่เชื่อมโยง", "Linked record code")}
                        value={recordTargetRef}
                        onChange={(e) => setRecordTargetRef(e.target.value)}
                      />
                    ) : null}
                    {activeFields
                      .filter((f) => f.field_type !== "computed")
                      .map((f) => (
                        <RecordFieldInput
                          key={`${activeKey}:${editingRecord?.id ?? ""}:${f.field_key}`}
                          field={f}
                          label={fieldLabel(f)}
                          th={th}
                          disabled={!!editingRecord && f.readonly}
                          required={f.required && !(editingRecord && f.readonly)}
                          value={recordInputs[f.field_key] ?? ""}
                          onChange={(value) => setRecordInputs((prev) => ({ ...prev, [f.field_key]: value }))}
                        />
                      ))}
                    <div className="cl-row col-span-full">
                      <button type="submit" className="cl-btn cl-btn-primary text-xs" disabled={saveRecordMut.isPending}>
                        {editingRecord ? tx("อัปเดต", "Update") : tx("เพิ่มข้อมูล", "Create")}
                      </button>
                      {editingRecord ? (
                        <button
                          type="button"
                          className="cl-btn text-xs"
                          onClick={() => {
                            setEditingRecord(null);
                            setRecordInputs({});
                            setRecordTargetRef("");
                          }}
                        >
                          {tx("ยกเลิก", "Cancel")}
                        </button>
                      ) : null}
                    </div>
                  </form>
                </div>
              ) : tab === "schema" ? (
                <div className="space-y-3">
                  <div className="overflow-x-auto cl-fit-frame">
                    <table className="cl-table cl-table-stack text-xs">
                      <thead>
                        <tr>
                          <th>{tx("รหัสฟิลด์", "Field key")}</th>
                          <th>{tx("ชื่อที่แสดง", "Label")}</th>
                          <th>{tx("ประเภท", "Type")}</th>
                          <th>{tx("กฎ / สูตร", "Rules / formula")}</th>
                          <th>{tx("ความเป็นส่วนตัว", "Privacy")}</th>
                          {modelsQuery.data?.can_manage_schema ? <th>{tx("เก็บถาวร", "Archive")}</th> : null}
                        </tr>
                      </thead>
                      <tbody>
                        {activeFields.map((f) => (
                          <tr key={f.field_key}>
                            <td className="font-mono" data-label={tx("รหัสฟิลด์", "Field key")}>{f.field_key}</td>
                            <td data-label={tx("ชื่อที่แสดง", "Label")}>{fieldLabel(f)}</td>
                            <td data-label={tx("ประเภท", "Type")}>
                              <span className="cl-badge">{f.field_type}</span>
                            </td>
                            <td className="font-mono" data-label={tx("กฎ / สูตร", "Rules / formula")}>
                              {[
                                f.required ? "required" : "",
                                f.unique_in_org ? "unique" : "",
                                f.formula ? `= ${f.formula}` : "",
                                f.target_model ? `-> ${f.target_model}` : "",
                                f.options?.length ? `[${f.options.join("|")}]` : "",
                              ]
                                .filter(Boolean)
                                .join(" · ") || "—"}
                            </td>
                            <td data-label={tx("ความเป็นส่วนตัว", "Privacy")}>{f.privacy_class}</td>
                            {modelsQuery.data?.can_manage_schema ? (
                              <td data-label={tx("เก็บถาวร", "Archive")}>
                                <button
                                  type="button"
                                  className="cl-btn min-h-11 min-w-11 justify-center text-xs"
                                  aria-label={`${tx("เก็บถาวรฟิลด์", "Archive field")} ${f.field_key}`}
                                  aria-haspopup="dialog"
                                  onClick={(e) => openArchive(e.currentTarget, { kind: "field", modelKey: activeKey, id: f.field_key, label: fieldLabel(f) })}
                                >
                                  <Archive size={14} aria-hidden />
                                  {tx("เก็บถาวรฟิลด์", "Archive field")}
                                </button>
                              </td>
                            ) : null}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>

                  {modelsQuery.data?.can_manage_schema ? (
                    <form className="grid gap-2 border-t pt-3 grid-cols-[repeat(auto-fit,minmax(min(100%,220px),1fr))]" onSubmit={handleAddField}>
                      <div className="col-span-full text-xs font-semibold">
                        {tx("เพิ่มฟิลด์ใหม่ (บังคับ Zero-PHI & Exact int64 Satang)", "Add Custom Field (Zero-PHI & Exact Satang Guard)")}
                      </div>
                      <input
                        className="cl-input min-w-0 w-full text-xs"
                        placeholder="field_key (snake_case)"
                        value={fieldKey}
                        onChange={(e) => setFieldKey(e.target.value)}
                        required
                      />
                      <input
                        className="cl-input min-w-0 w-full text-xs"
                        placeholder="Label"
                        value={fieldLabelEN}
                        onChange={(e) => setFieldLabelEN(e.target.value)}
                        required
                      />
                      <select className="cl-input min-w-0 w-full text-xs" value={fieldType} onChange={(e) => setFieldType(e.target.value as ORMFieldType)}>
                        {(modelsQuery.data?.field_types ?? ["text", "integer", "satang", "bps", "boolean", "date", "selection", "many2one", "computed"]).map((ft) => (
                          <option key={ft} value={ft}>
                            {FIELD_TYPE[ft]?.[th ? "th" : "en"] ?? ft}
                          </option>
                        ))}
                      </select>
                      {fieldType === "selection" ? (
                        <input
                          className="cl-input min-w-0 w-full text-xs"
                          placeholder="Options (comma-separated)"
                          value={fieldOptions}
                          onChange={(e) => setFieldOptions(e.target.value)}
                        />
                      ) : null}
                      {fieldType === "many2one" || fieldType === "many2many" ? (
                        <input
                          className="cl-input min-w-0 w-full text-xs"
                          placeholder="Target model (x_*)"
                          value={fieldTargetModel}
                          onChange={(e) => setFieldTargetModel(e.target.value)}
                        />
                      ) : null}
                      {fieldType === "computed" ? (
                        <input
                          className="cl-input min-w-0 w-full text-xs col-span-full"
                          placeholder="Formula (e.g. bps(cal_cost_satang, 700))"
                          value={fieldFormula}
                          onChange={(e) => setFieldFormula(e.target.value)}
                        />
                      ) : null}
                      <label className="cl-row min-h-11 text-xs">
                        <input type="checkbox" checked={fieldRequired} onChange={(e) => setFieldRequired(e.target.checked)} />
                        required
                      </label>
                      <label className="cl-row min-h-11 text-xs">
                        <input type="checkbox" checked={fieldUnique} onChange={(e) => setFieldUnique(e.target.checked)} />
                        unique_in_org
                      </label>
                      <div className="cl-row col-span-full">
                        <button type="submit" className="cl-btn cl-btn-primary text-xs" disabled={upsertFieldMut.isPending}>
                          {tx("เพิ่มฟิลด์", "Add Field")}
                        </button>
                      </div>
                    </form>
                  ) : null}
                </div>
              ) : (
                <div className="space-y-3">
                  <p className="text-xs">
                    {tx("สรุปข้อมูลของตารางนี้", "Summary for this table")}
                    {appliedDomain.length > 0 && (
                      <strong className="block">{tx("ตัวกรองที่ใช้ในแท็บรายการข้อมูลไม่มีผลต่อสรุปนี้", "The active filter on the Records tab does not apply to this summary.")}</strong>
                    )}
                  </p>
                  <div className="cl-row text-xs">
                    <span>{tx("จัดกลุ่มตาม", "Group by")}</span>
                    <select className="cl-input max-w-full min-w-0 text-xs" aria-label={tx("จัดกลุ่มตาม", "Group by")} value={groupBy} onChange={(e) => setGroupBy(e.target.value)}>
                      <option value="state">{tx("สถานะ", "State")} (state)</option>
                      {activeFields
                        .filter((f) => f.field_type === "selection" || f.field_type === "boolean" || f.field_type === "text")
                        .map((f) => (
                          <option key={f.field_key} value={f.field_key}>
                            {fieldLabel(f)} ({f.field_key})
                          </option>
                        ))}
                    </select>
                  </div>
                  <div className="overflow-x-auto cl-fit-frame">
                    <table className="cl-table cl-table-stack text-xs">
                      <thead>
                        <tr>
                          <th>{groupBy === "state" ? tx("สถานะ", "State") : fieldName(groupBy)}</th>
                          <th>{tx("จำนวน", "Count")}</th>
                          {numericKeys.map((k) => (
                            <th key={k}>{fieldName(k)} ({tx("รวม", "sum")})</th>
                          ))}
                        </tr>
                      </thead>
                      <tbody>
                        {(groupQuery.data?.result.groups ?? []).map((g) => (
                          <tr key={g.key}>
                            <td data-label={groupBy === "state" ? tx("สถานะ", "State") : fieldName(groupBy)}>{g.key}</td>
                            <td className="tabular-nums" data-label={tx("จำนวน", "Count")}>{g.count}</td>
                            {numericKeys.map((k) => (
                              <td key={k} className="tabular-nums" data-label={`${fieldName(k)} (${tx("รวม", "sum")})`}>
                                {k.endsWith("_satang") ? formatSatangBaht(g.sums?.[k] ?? 0) : String(g.sums?.[k] ?? 0)}
                              </td>
                            ))}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>

                  <div className="border-t pt-3">
                    <strong className="text-xs">{tx("บันทึกการเปลี่ยนแปลง (แก้ย้อนหลังไม่ได้)", "Change log (append-only)")}</strong>
                    <div className="mt-2 overflow-x-auto cl-fit-frame">
                      <table className="cl-table cl-table-stack text-xs">
                        <thead>
                          <tr>
                            <th>#</th>
                            <th>{tx("การทำงาน", "Action")}</th>
                            <th>{tx("รายการ", "Record")}</th>
                            <th>{tx("ฉบับที่", "Revision")}</th>
                            <th>{tx("เวลา", "At")}</th>
                          </tr>
                        </thead>
                        <tbody>
                          {(auditQuery.data?.items ?? []).map((ev) => (
                            <tr key={ev.seq}>
                              <td className="tabular-nums" data-label="#">{ev.seq}</td>
                              <td data-label={tx("การทำงาน", "Action")}>
                                {tx(...(auditLabels.get(ev.action) ?? ["การทำงานอื่น", "Other action"]))}
                              </td>
                              <td className="font-mono" data-label={tx("รายการ", "Record")}>{ev.record_id || "—"}</td>
                              <td className="tabular-nums" data-label={tx("ฉบับที่", "Revision")}>{ev.revision}</td>
                              <td data-label={tx("เวลา", "At")}>{ev.created_at}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  </div>
                </div>
              )}
            </div>
          ) : (
            <p role="status" className="cl-card">{tx("ไม่มีตารางข้อมูลที่ใช้ได้", "No tables available.")}</p>
          )}
        </>
      )}
      {modelsQuery.isError && templateNotice}
      {preview ? (
        <dialog
          ref={templateReview.dialog}
          className="cl-card cl-record space-y-3 [overflow-wrap:anywhere]"
          aria-labelledby="orm-template-title"
          aria-describedby="orm-template-summary orm-template-impact orm-template-log"
          onCancel={(e) => { e.preventDefault(); cancelTemplate(); }}
          onClose={(e) => {
            if (templateReview.dialog.current === e.currentTarget && !e.currentTarget.hasAttribute("open")) {
              setTemplateReview(null);
            }
          }}
        >
          <h2 id="orm-template-title" className="font-semibold">
            {tx(`ตรวจสอบแม่แบบ ${preview.label_th}`, `Review template ${preview.label_en}`)}
          </h2>
          <p id="orm-template-summary">{th ? preview.summary_th : preview.summary_en}</p>
          <dl>
            <dt>{tx("โมดูล", "Module")}</dt><dd>{preview.module}</dd>
            <dt>{tx("รหัสตาราง", "Model key")}</dt><dd>{preview.model_key}</dd>
            <dt>{tx("จำนวนฟิลด์ในแม่แบบ", "Fields in template")}</dt><dd>{preview.field_count}</dd>
          </dl>
          <p id="orm-template-impact">
            {existingKey
              ? tx("มีตารางที่ใช้รหัสนี้แล้ว การติดตั้งซ้ำอาจเปลี่ยนโครงสร้างตารางและฟิลด์ที่มีรหัสตรงกัน",
                "This model key is already in use. Reinstalling may update the table and matching fields.")
              : tx("หากมีตารางที่ใช้รหัสนี้อยู่แล้ว การติดตั้งอาจเปลี่ยนโครงสร้างตารางและฟิลด์ที่มีรหัสตรงกัน",
                "If this model key is already in use, installation may update the table and matching fields.")}{" "}
            {tx("ระบบอาจแทนที่ชื่อ สถานะ และสิทธิ์การอ่านและเขียนด้วยค่าเริ่มต้นของแม่แบบ กู้คืนตารางที่เก็บถาวร และคำนวณค่าในรายการเดิมใหม่ตามสูตร",
              "Installation may reset names, states, and read and write permissions to the template defaults. It may also restore archived tables and recalculate values in existing records.")}
          </p>
          <p id="orm-template-log">
            {tx("เมื่อยืนยัน ระบบจะบันทึกโครงสร้างตารางและฟิลด์ พร้อมเพิ่มรายการในประวัติการเปลี่ยนแปลง คุณไม่สามารถย้อนการติดตั้งจากหน้าประวัติได้",
              "Confirming saves the table and field definitions and adds a change log entry. You cannot undo the installation from the change log.")}
          </p>
          {installTemplateMut.isPending ? (
            <p role="status">{tx("กำลังติดตั้งแม่แบบ…", "Installing template…")}</p>
          ) : templateNotice}
          <div className="cl-row justify-end">
            <button type="button" ref={cancelTemplateButton} className="cl-btn min-h-11" disabled={installTemplateMut.isPending} onClick={cancelTemplate}>
              {tx("ยกเลิก", "Cancel")}
            </button>
            <button type="button" className="cl-btn cl-btn-primary min-h-11" disabled={modelsQuery.fetchStatus !== "idle" || installTemplateMut.isPending} onClick={confirmTemplate}>
              {existingKey ? tx("ยืนยันติดตั้งซ้ำ", "Confirm reinstall") : tx("ยืนยันติดตั้ง", "Confirm install")}
            </button>
          </div>
        </dialog>
      ) : null}
      {archiveTarget ? (
        <dialog
          ref={archiveDialog}
          className="cl-card cl-record space-y-3 [overflow-wrap:anywhere]"
          aria-labelledby="orm-archive-title"
          aria-describedby="orm-archive-detail"
          onCancel={(e) => { e.preventDefault(); cancelArchive(); }}
        >
          <h2 id="orm-archive-title" className="font-semibold">
            {archiveTarget.kind === "record"
              ? tx(`เก็บถาวรรายการ ${archiveTarget.id} หรือไม่`, `Archive record ${archiveTarget.id}?`)
              : tx(`เก็บถาวรฟิลด์ ${archiveTarget.label} (${archiveTarget.id}) หรือไม่`, `Archive field ${archiveTarget.label} (${archiveTarget.id})?`)}
          </h2>
          <p id="orm-archive-detail">
            {archiveTarget.kind === "record"
              ? tx("รายการนี้จะถูกซ่อนจากตาราง การเก็บถาวรไม่ใช่การเปลี่ยนสถานะ", "This hides the record from the active list without changing its workflow state.")
              : tx("ฟิลด์นี้จะไม่แสดงในตารางและแบบฟอร์มของทุกรายการ", "This field will be hidden from the table and forms for all records.")}
          </p>
          {!archiveAllowed ? (
            <p role="alert">{tx("ตารางหรือสิทธิ์เปลี่ยนไป กรุณาปิดหน้าต่างนี้และตรวจสอบอีกครั้ง", "The table or permissions changed. Close this dialog and check again.")}</p>
          ) : archiveMut.isError ? (
            <p role="alert">{tx("เก็บถาวรไม่สำเร็จ กรุณาปิดหน้าต่างนี้และรีเฟรชข้อมูลก่อนลองอีกครั้ง", "Could not archive. Close this dialog and refresh before trying again.")}</p>
          ) : null}
          <div className="cl-row justify-end">
            <button type="button" ref={cancelButton} className="cl-btn min-h-11" disabled={archiveMut.isPending} onClick={cancelArchive}>
              {tx("ยกเลิก", "Cancel")}
            </button>
            <button type="button" className="cl-btn cl-btn-primary min-h-11" disabled={!archiveAllowed || archiveMut.isPending} onClick={confirmArchive}>
              {archiveMut.isPending ? tx("กำลังเก็บถาวร…", "Archiving…") : archiveTarget.kind === "record"
                ? tx("ยืนยันเก็บถาวรรายการ", "Confirm record archive")
                : tx("ยืนยันเก็บถาวรฟิลด์", "Confirm field archive")}
            </button>
          </div>
        </dialog>
      ) : null}
    </section>
  );
}// Field types in words; the stored type key stays as sent.
const FIELD_TYPE: Record<string, { th: string; en: string }> = {
  text: { th: "ข้อความ", en: "Text" },
  integer: { th: "จำนวนเต็ม", en: "Whole number" },
  satang: { th: "จำนวนเงิน (บาท)", en: "Money (baht)" },
  bps: { th: "อัตรา (bps)", en: "Rate (bps)" },
  boolean: { th: "ใช่ / ไม่ใช่", en: "Yes / no" },
  date: { th: "วันที่", en: "Date" },
  selection: { th: "ตัวเลือก", en: "Choice" },
  many2one: { th: "อ้างอิงรายการอื่น", en: "Link to a record" },
  computed: { th: "สูตรคำนวณ", en: "Formula" },
};

export function RecordFieldInput({ field, label, th, required, disabled, value, onChange }: {
  field: ORMField; label: string; th: boolean; required: boolean; disabled?: boolean; value: string; onChange: (value: string) => void;
}) {
  const [invalid, setInvalid] = useState(false);
  const id = `orm-field-${field.field_key}`;
  const unit = field.field_type === "satang" && !/\((บาท|baht)\)/i.test(label) ? (th ? " (บาท)" : " (baht)") : "";
  const shared = {
    id, required, disabled, value, className: "cl-input min-w-0! w-full text-xs",
    "aria-invalid": invalid || undefined,
    "aria-describedby": invalid ? `${id}-error` : field.field_type === "bps" ? `${id}-hint` : undefined,
    onInvalid(e: FormEvent<HTMLInputElement | HTMLSelectElement>) {
      e.preventDefault();
      setInvalid(true);
      const control = e.currentTarget;
      if (control.form?.querySelector(":invalid") === control) control.focus();
    },
    onChange(e: FormEvent<HTMLInputElement | HTMLSelectElement>) {
      if (e.currentTarget.validity.valid) setInvalid(false);
      onChange(e.currentTarget.value);
    },
  };
  const date = field.field_type === "date";
  return (
    <div className="flex flex-col gap-1 min-w-0 text-xs [overflow-wrap:anywhere]">
      <label htmlFor={id}>{label}{unit}{required ? " *" : ""}</label>
      {field.field_type === "selection" ? (
        <select {...shared}>
          <option value="">{th ? "เลือก" : "Select"}</option>
          {(field.options ?? []).map((opt) => <option key={opt} value={opt}>{opt}</option>)}
        </select>
      ) : date ? (
        <input {...shared} type="date" />
      ) : (
        <input
          {...shared}
          inputMode={field.field_type === "satang" ? "decimal" : field.field_type === "bps" ? "numeric" : undefined}
          pattern={required ? ".*\\S.*" : undefined}
          title={`${label} (${FIELD_TYPE[field.field_type]?.[th ? "th" : "en"] ?? field.field_type})`}
        />
      )}
      {field.field_type === "bps" && <span id={`${id}-hint`}>{bpsHint}</span>}
      {invalid && (
        <span role="alert" id={`${id}-error`} className="text-[var(--danger)]">
          {date ? (th ? "กรุณาเลือกวันที่ที่ถูกต้อง" : "Please choose a valid date.")
            : field.field_type === "selection" ? (th ? "กรุณาเลือกตัวเลือก" : "Please select an option.")
            : (th ? "กรุณากรอกข้อมูลในช่องนี้" : "Please fill in this field.")}
        </span>
      )}
    </div>
  );
}


