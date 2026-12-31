import { fitFigure } from "../../lib/fitFigure";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowUpRight, ClipboardPaste, Database, Download, Layers, RefreshCw, Shield, Undo2 } from "lucide-react";
import { useMemo, useState, type FormEvent } from "react";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { ObserpBrandMark } from "../../components/BrandMarks";
import { useToast } from "../../components/ToastProvider";
import { formatSatangTHB } from "../../lib/money";
import { fetchJSON, type ModuleListResponse } from "../../lib/api";
import {
  buildJsonlAndDataCard,
  datasetDisplayLabel,
  parseGenericChatExport,
  profileAndAnalyzeDataset,
  type FactoryDatasetRead,
  type FactoryRunSummary,
} from "../../lib/dataFactory";
import { useI18n } from "../../lib/i18n";
import { isNativeMobileShell } from "../../lib/platform";

interface RunsResponse {
  runs: FactoryRunSummary[];
  can_manage: boolean;
}

interface SourceCardSummary {
  id: string;
  route: `/${string}`;
  th: string;
  en: string;
  count: number;
  attentionCount: number;
  highlight: string;
}

// Both standalone entry points own one title. The embedded ERP tab inherits the page header.
export function FactoryHeader() {
  const th = useI18n().locale === "th";
  return (
    <header className="cl-factory-hub ak-library-header" data-testid="library-header">
      <div className="ak-library-brand">
        <ObserpBrandMark size="sm" />
        <div>
          <h1 id="title-data-factory" className="cl-page-title" data-testid="page-title">Data Factory</h1>
          <p className="cl-page-sub">
            {th
              ? "คลังข้อมูลและความรู้แบบควบคุมสิทธิ์ (RLS) พร้อมสถานะเวกเตอร์และกราฟความสัมพันธ์"
              : "RLS-governed data & knowledge library, vector coverage, and interactive knowledge graph"}
          </p>
        </div>
      </div>
    </header>
  );
}

export function DataFactoryPage({ embedded = false }: { embedded?: boolean }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const access = useAccess();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();

  const [search, setSearch] = useState("");
  const [selectedSource, setSelectedSource] = useState("");
  const [attentionOnly, setAttentionOnly] = useState(false);

  const [importFileName, setImportFileName] = useState("messages.txt");
  const [chatText, setChatText] = useState("");
  const [includePII, setIncludePII] = useState(false);
  const [exported, setExported] = useState<{ stem: string; jsonlUrl: string; cardUrl: string; dataCardJson: string } | null>(null);

  const snapshotQuery = useQuery({
    queryKey: ["data-factory", "erp-snapshot"],
    enabled: ready,
    staleTime: 30_000,
    retry: false,
    queryFn: async () => {
      const specs: Array<{ id: string; route: `/${string}`; url: string; th: string; en: string }> = [
        { id: "invoices", route: "/finance", url: "/api/v2/finance/invoices", th: "ใบแจ้งหนี้และรายได้", en: "Invoices & Revenue" },
        { id: "expenses", route: "/expenses", url: "/api/v2/finance/expenses", th: "ค่าใช้จ่ายรออนุมัติ", en: "Expense Claims" },
        { id: "deals", route: "/deals", url: "/api/v2/commercial/deals", th: "ไปป์ไลน์ดีลขาย", en: "Sales Pipeline" },
        { id: "clients", route: "/clients", url: "/api/v2/commercial/clients", th: "ฐานข้อมูลลูกค้า", en: "Clients" },
        { id: "vendors", route: "/vendors", url: "/api/v2/finance/vendors", th: "ผู้ขาย", en: "Vendors" },
        { id: "products", route: "/products", url: "/api/v2/ops/products", th: "สินค้าและบริการ", en: "Products" },
        { id: "inventory", route: "/inventory", url: "/api/v2/ops/inventory", th: "สต็อกคงคลัง", en: "Inventory" },
      ];
      const settled = await Promise.allSettled(
        specs.filter((spec) => access.canPath(spec.route)).map(async (spec) => {
          const res = await fetchJSON<ModuleListResponse>(spec.url);
          return { spec, items: res.items ?? [] };
        }),
      );
      const cards: SourceCardSummary[] = [];
      // A source that failed is counted, so the totals never read as complete when they are not.
      const failed = settled.filter((r) => r.status !== "fulfilled").length;
      for (const r of settled) {
        if (r.status !== "fulfilled") continue;
        const { spec, items } = r.value;
        const attentionCount = items.filter((item) => {
          const st = String(item.status ?? "").toLowerCase();
          return st === "overdue" || st === "pending" || st === "draft" || st === "low";
        }).length;
        let highlight = th ? `${items.length} รายการ` : `${items.length} records`;
        if (spec.id === "invoices") {
          const sumSatang = items.reduce((sum, x) => sum + (Number(x.net_satang ?? x.total_satang ?? 0) || 0), 0);
          highlight = formatSatangTHB(sumSatang);
        } else if (spec.id === "deals") {
          const sumSatang = items.reduce((sum, x) => sum + (Number(x.value_satang ?? 0) || 0), 0);
          highlight = formatSatangTHB(sumSatang);
        }
        cards.push({
          id: spec.id,
          route: spec.route,
          th: spec.th,
          en: spec.en,
          count: items.length,
          attentionCount,
          highlight,
        });
      }
      return { cards, failed };
    },
  });

  const runsQuery = useQuery({
    queryKey: ["data-factory", "runs"],
    enabled: ready,
    staleTime: 20_000,
    retry: false,
    queryFn: () => fetchJSON<RunsResponse>("/api/v2/data-factory/runs"),
  });

  const datasetQuery = useQuery({
    queryKey: ["data-factory", "dataset", includePII],
    enabled: ready && runsQuery.isSuccess,
    staleTime: 20_000,
    retry: false,
    queryFn: () => fetchJSON<FactoryDatasetRead>(`/api/v2/data-factory/dataset?include_pii=${includePII ? "true" : "false"}`),
  });

  const refreshAll = () => {
    void queryClient.invalidateQueries({ queryKey: ["data-factory"] });
  };

  const importChatMutation = useMutation({
    mutationFn: async () => {
      const parsed = parseGenericChatExport(chatText, importFileName || "chat-export.txt");
      if (parsed.rows.length === 0) {
        throw new Error(th ? "กรุณาวางข้อความที่นำเข้าหรือ JSON อย่างน้อย 1 แถว" : "Enter at least one imported message line or JSON entry.");
      }
      return fetchJSON<{ id: string; counts: FactoryRunSummary["counts"] }>("/api/v2/data-factory/command", {
        method: "POST",
        body: JSON.stringify({
          command: "record",
          data: {
            dataset: "chat_message",
            parser: parsed.parser,
            file: { name: importFileName || "chat-export.txt", bytes: new Blob([chatText]).size },
            rows: parsed.rows,
          },
        }),
      });
    },
    onSuccess: (res) => {
      setChatText("");
      pushToast(
        th ? `นำเข้าแล้ว ${res.counts.cleaned} แถว (ซ้ำ ${res.counts.duplicates})` : `Imported ${res.counts.cleaned} rows (${res.counts.duplicates} duplicates)`,
        "success",
      );
      refreshAll();
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const undoMutation = useMutation({
    mutationFn: (id: string) =>
      fetchJSON("/api/v2/data-factory/command", {
        method: "POST",
        body: JSON.stringify({ command: "undo", data: { id } }),
      }),
    onSuccess: () => {
      pushToast(th ? "ยกเลิกชุดนำเข้าและบันทึก Audit Log แล้ว" : "Reverted Data Factory run", "success");
      refreshAll();
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const exportMutation = useMutation({
    mutationFn: async () => {
      const ds = await fetchJSON<FactoryDatasetRead>("/api/v2/data-factory/command", {
        method: "POST",
        body: JSON.stringify({ command: "export", data: { include_pii: includePII } }),
      });
      return buildJsonlAndDataCard(ds);
    },
    onSuccess: (res) => {
      setExported({
        stem: res.fileStem,
        jsonlUrl: URL.createObjectURL(new Blob([res.jsonl], { type: "application/jsonl" })),
        cardUrl: URL.createObjectURL(new Blob([res.dataCardJson], { type: "application/json" })),
        dataCardJson: res.dataCardJson,
      });
      pushToast(th ? "สร้างไฟล์ JSONL และ Data Card แล้ว" : "Exported JSONL & Data Card", "success");
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const filteredCards = useMemo(() => {
    const cards = snapshotQuery.data?.cards ?? [];
    const q = search.trim().toLowerCase();
    return cards.filter((c) => {
      if (selectedSource && c.id !== selectedSource) return false;
      if (attentionOnly && c.attentionCount === 0) return false;
      if (!q) return true;
      return c.th.toLowerCase().includes(q) || c.en.toLowerCase().includes(q) || c.highlight.toLowerCase().includes(q);
    });
  }, [snapshotQuery.data, search, selectedSource, attentionOnly]);

  const analysis = useMemo(() => {
    if (!datasetQuery.data) return { profiles: [], insights: [] };
    return profileAndAnalyzeDataset(datasetQuery.data);
  }, [datasetQuery.data]);

  const snapshotCards = snapshotQuery.data?.cards ?? [];
  const totalLiveRecords = snapshotCards.reduce((s, c) => s + c.count, 0);
  const totalAttention = snapshotCards.reduce((s, c) => s + c.attentionCount, 0);
  const runs = runsQuery.data?.runs ?? [];
  // A figure shows only once its call has answered; "—" marks a failed one.
  const figure = (q: { isPending: boolean; isError: boolean }, value: number) => (q.isError ? "—" : q.isPending ? "…" : value);
  const canManage = runsQuery.data?.can_manage ?? false;
  const lineagePendingUpdate = runsQuery.isError && runsQuery.error instanceof Error && runsQuery.error.message.includes("404");
  const mobileExecutive = isNativeMobileShell();

  const importDisabled = importChatMutation.isPending || !chatText.trim();
  const lineageToolsSection = (
    <div className="space-y-3">
      {canManage ? (
        <form
          className="cl-card space-y-3"
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            if (importDisabled) return;
            importChatMutation.mutate();
          }}
        >
          <div className="cl-row justify-between">
            <strong className="flex items-center gap-2 text-sm">
              <ClipboardPaste size={15} aria-hidden />
              {th ? "นำเข้าข้อความที่วาง (Owner/Admin)" : "Import pasted messages (Owner/Admin)"}
            </strong>
            <span className="cl-badge">SHA-256 · Dedup Key</span>
          </div>
          <label className="grid gap-1 text-sm">
            {th ? "ชื่อไฟล์ต้นทาง (ไม่บังคับ)" : "Source file name (optional)"}
            <input
              type="text"
              className="cl-input w-full"
              value={importFileName}
              onChange={(e) => setImportFileName(e.target.value)}
              placeholder="chat-export.txt"
              aria-describedby="df-import-name-help"
            />
          </label>
          <p id="df-import-name-help" className="cl-page-sub">
            {th
              ? "ชื่อนี้ใช้ตรวจข้อมูลซ้ำ หากเว้นว่างจะใช้ chat-export.txt"
              : "The name helps identify duplicates. Leave it blank to use chat-export.txt."}
          </p>
          <label className="grid gap-1 text-sm">
            {th ? "ข้อความที่ต้องการนำเข้า (จำเป็น)" : "Messages to import (required)"}
            <textarea
              rows={4}
              className="cl-input w-full"
              value={chatText}
              onChange={(e) => setChatText(e.target.value)}
              aria-describedby="df-import-paste-help"
              required
            />
          </label>
          <p id="df-import-paste-help" className="cl-page-sub">
            {th
              ? "วางข้อความบรรทัดละรายการ เช่น 2026-11-25 09:00 ชื่อผู้ส่ง: ข้อความ หรือวางอาร์เรย์ JSON (sent_at, author, text) ระบบจะใช้ 500 รายการแรก แบบฟอร์มนี้ไม่มีปุ่มเลือกไฟล์"
              : "Paste one message per line, e.g. 2026-11-25 09:00 Author: message, or a JSON array (sent_at, author, text). The import uses the first 500 entries. This form has no file picker."}
          </p>
          <button type="submit" className="cl-btn cl-btn-primary text-xs" disabled={importDisabled}>
            {importChatMutation.isPending ? (th ? "กำลังบันทึก..." : "Recording...") : th ? "บันทึกชุดนำเข้า" : "Record Run"}
          </button>
        </form>
      ) : null}

      <div className="cl-card space-y-3">
        <div className="cl-row justify-between" style={{ flexWrap: "wrap" }}>
          <strong className="text-sm">{th ? "โปรไฟล์ข้อมูล & ส่งออก JSONL" : "Field Profiles & JSONL Export"}</strong>
          <div className="cl-row">
            {canManage ? (
              <label className="cl-row cursor-pointer text-xs">
                <input type="checkbox" checked={includePII} onChange={(e) => setIncludePII(e.target.checked)} />
                <span>{th ? "รวมข้อมูลส่วนบุคคล (PII)" : "Include PII"}</span>
              </label>
            ) : null}
            <button
              type="button"
              className="cl-btn text-xs"
              disabled={exportMutation.isPending || (datasetQuery.data?.rows.length ?? 0) === 0}
              onClick={() => exportMutation.mutate()}
            >
              <Download size={13} aria-hidden />
              {th ? "ส่งออก JSONL + Data Card" : "Export JSONL"}
            </button>
          </div>
        </div>

        {datasetQuery.isSuccess && !datasetQuery.data.rows.length ? (
          <p className="cl-page-sub">{th ? "ยังไม่มีแถวข้อมูลสำหรับส่งออก" : "No rows available to export."}</p>
        ) : null}
        {analysis.profiles.length > 0 ? (
          <div className="space-y-2">
            {analysis.profiles.map((p) => (
              <div key={p.dataset} className="rounded border border-[var(--border)] p-3 text-xs">
                <div className="mb-2 font-semibold">
                  {th ? p.labelTh : p.labelEn} · {p.rows} {th ? "แถว" : "rows"} ({p.runs} {th ? "ชุด" : "runs"})
                </div>
                <div className="flex flex-wrap gap-2">
                  {p.fields.map((f) => (
                    <span key={f.field} className="cl-badge whitespace-normal [overflow-wrap:anywhere]">
                      {f.field}: {f.classification}
                      {f.included ? ` (${f.filled}/${f.filled + f.missing})` : th ? " (ซ่อน PII)" : " (redacted)"}
                    </span>
                  ))}
                </div>
              </div>
            ))}
          </div>
        ) : null}

        {exported ? (
          <div className="cl-row text-xs" style={{ flexWrap: "wrap" }}>
            <a className="cl-btn cl-btn-primary text-xs" href={exported.jsonlUrl} download={`${exported.stem}.jsonl`}>
              {exported.stem}.jsonl
            </a>
            <a className="cl-btn text-xs" href={exported.cardUrl} download={`${exported.stem}.datacard.json`}>
              {exported.stem}.datacard.json
            </a>
          </div>
        ) : null}
      </div>

      <div className="cl-card space-y-2">
        <strong className="text-sm">{th ? "ประวัติชุดนำเข้า (Lineage Runs)" : "Data Factory Runs"}</strong>
        {runs.length === 0 ? (
          <p className="cl-page-sub text-xs">{th ? "ยังไม่มีชุดนำเข้าใน Lineage Store" : "No Data Factory runs recorded yet."}</p>
        ) : (
          <div className="space-y-2">
            {runs.map((run) => {
              const status = run.status ?? (run.reverted_at ? "reverted" : "imported");
              return (
                <div key={run.id} className="cl-row justify-between rounded border border-[var(--border)] p-2.5 text-xs">
                  <div className="min-w-0 flex-1 space-y-0.5 break-words">
                    <div className="flex flex-wrap items-center gap-1 font-semibold">
                      {datasetDisplayLabel(run.dataset, th)} · <span className="cl-badge">{run.parser}</span>{" "}
                      <span className="cl-badge">{status}</span>
                    </div>
                    <div className="cl-page-sub break-all text-xs tabular-nums">
                      {run.file_name ? `${run.file_name} · ` : ""}
                      {`clean ${run.counts.cleaned} / dup ${run.counts.duplicates} / rej ${run.counts.rejected}`}
                    </div>
                  </div>
                  {canManage && status !== "reverted" ? (
                    <button
                      type="button"
                      className="cl-btn text-xs"
                      disabled={undoMutation.isPending}
                      onClick={() => undoMutation.mutate(run.id)}
                    >
                      <Undo2 size={12} aria-hidden />
                      {th ? "ย้อนกลับ" : "Undo"}
                    </button>
                  ) : null}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );

  const headerAndRefresh = embedded ? (
    <div className="cl-row justify-end">
      <button type="button" className="cl-btn" onClick={refreshAll}>
        <RefreshCw size={14} aria-hidden />
        {th ? "อ่านข้อมูลใหม่" : "Refresh data"}
      </button>
    </div>
  ) : (
    <div className="cl-page-head">
      <div>
        <h2 className="cl-page-title">
          <Database size={18} className="mr-2 inline" />
          {th ? "ภาพรวมข้อมูล ERP" : "ERP snapshot"}
        </h2>
        {!mobileExecutive ? (
          <p className="cl-page-sub">
            {th
              ? "รวมข้อมูลสดจากทุกโมดูล ERP พร้อมสายข้อมูล (Lineage), กฎวิเคราะห์อัตโนมัติ และการส่งออก JSONL แบบคุมสิทธิ์"
              : "Live ERP data factory snapshot, verifiable lineage store, deterministic insights, and gated JSONL export."}
          </p>
        ) : null}
      </div>
      <div className="cl-row">
        <button type="button" className="cl-btn" onClick={refreshAll}>
          <RefreshCw size={14} aria-hidden />
          {th ? "อ่านข้อมูลใหม่" : "Refresh data"}
        </button>
      </div>
    </div>
  );

  const innerContent = (
    <>
      {headerAndRefresh}

      <div className="cl-grid">
        <div className="cl-card">
          <div className="cl-kpi-label">{th ? "แหล่งข้อมูล ERP ที่เชื่อมต่อ" : "Connected Sources"}</div>
          <div ref={fitFigure} className="cl-kpi-value tabular-nums">{figure(snapshotQuery, snapshotCards.length)}</div>
        </div>
        <div className="cl-card">
          <div className="cl-kpi-label">{th ? "รายการข้อมูลสดรวม" : "Live ERP Records"}</div>
          <div ref={fitFigure} className="cl-kpi-value tabular-nums">{figure(snapshotQuery, totalLiveRecords)}</div>
        </div>
        <div className="cl-card">
          <div className="cl-kpi-label">{th ? "รายการที่ต้องติดตาม" : "Needs Attention"}</div>
          <div ref={fitFigure} className="cl-kpi-value tabular-nums">{figure(snapshotQuery, totalAttention)}</div>
        </div>
        <div className="cl-card">
          <div className="cl-kpi-label">{th ? "ชุดนำเข้า Lineage Store" : "Data Factory Runs"}</div>
          <div ref={fitFigure} className="cl-kpi-value tabular-nums">{figure(runsQuery, runs.length)}</div>
        </div>
      </div>
      {snapshotQuery.data && snapshotQuery.data.failed > 0 ? (
        <p className="cl-page-sub text-xs" role="alert" data-testid="df-sources-failed">
          {th
            ? `โหลดแหล่งข้อมูลไม่สำเร็จ ${snapshotQuery.data.failed} แหล่ง ตัวเลขด้านบนจึงยังไม่ครบ`
            : `${snapshotQuery.data.failed} source(s) could not be loaded, so the figures above are incomplete`}
        </p>
      ) : null}

      <div className="cl-card space-y-3">
        <div className="cl-row" style={{ justifyContent: "space-between", flexWrap: "wrap" }}>
          <strong className="text-sm">{th ? "ภาพรวมแหล่งข้อมูล ERP สด (Live Sources)" : "Live ERP Data Sources"}</strong>
          <div className="cl-row">
            <input
              type="search"
              className="cl-input text-xs"
              placeholder={th ? "ค้นหาแหล่งข้อมูล..." : "Filter sources..."}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
            <select
              className="cl-input text-xs"
              value={selectedSource}
              onChange={(e) => setSelectedSource(e.target.value)}
              aria-label="Filter Data Factory source"
            >
              <option value="">{th ? "ทุกแหล่งข้อมูล" : "All sources"}</option>
              {snapshotCards.map((c) => (
                <option key={c.id} value={c.id}>
                  {th ? c.th : c.en}
                </option>
              ))}
            </select>
            <button
              type="button"
              className={`cl-btn text-xs${attentionOnly ? " cl-btn-primary" : ""}`}
              aria-pressed={attentionOnly}
              onClick={() => setAttentionOnly((v) => !v)}
            >
              {th ? "เฉพาะต้องตรวจ" : "Attention only"}
            </button>
          </div>
        </div>

        <div className="cl-grid" style={{ gridTemplateColumns: "repeat(auto-fit, minmax(min(100%, 17rem), 1fr))" }}>
          {filteredCards.map((card) => (
            <Link key={card.id} to={card.route as "/finance"} className="cl-card space-y-1.5" style={{ textDecoration: "none", containerType: "inline-size" }}>
              <div className="cl-row justify-between">
                <span className="text-xs font-semibold text-[var(--muted-ink)]">{th ? card.th : card.en}</span>
                <ArrowUpRight size={14} aria-hidden />
              </div>
              <div
                ref={fitFigure}
                className="cl-kpi-value tabular-nums"
                style={card.id === "invoices" || card.id === "deals" ? {
                  whiteSpace: "nowrap",
                  // Reserve about 0.71em per character at the card's actual content width.
                  fontSize: `min(var(--fs-figure), 140cqi / ${card.highlight.length})`,
                } : undefined}
              >
                {card.highlight}
              </div>
              <div className="cl-row justify-between text-xs text-[var(--muted-ink)]">
                <span className="tabular-nums">{th ? `${card.count} รายการ` : `${card.count} records`}</span>
                {card.attentionCount > 0 ? (
                  <span className="cl-badge tabular-nums">{th ? `ติดตาม ${card.attentionCount}` : `${card.attentionCount} pending`}</span>
                ) : null}
              </div>
            </Link>
          ))}
        </div>
      </div>

      {!lineagePendingUpdate && (runsQuery.isError || datasetQuery.isError) ? (
        <div className="cl-card cl-row" role="alert" data-testid="df-lineage-error">
          {th ? "โหลดข้อมูลชุดนำเข้าหรือข้อมูลส่งออกไม่สำเร็จ" : "Could not load runs or export data."}
          <button type="button" className="cl-btn" onClick={refreshAll}>{th ? "ลองอีกครั้ง" : "Retry"}</button>
        </div>
      ) : null}
      {lineagePendingUpdate ? (
        <div className="cl-card cl-row text-xs">
          <Shield size={15} aria-hidden />
          <span>
            {th
              ? "ภาพรวมแหล่งข้อมูล ERP สดพร้อมใช้งานแล้ว · Lineage Store (/api/v2/data-factory/*) จะเปิดใช้งานเมื่ออัปเดตเซิร์ฟเวอร์หลักเป็นเวอร์ชันล่าสุด"
              : "Live ERP sources above are active. Lineage Store (/api/v2/data-factory/*) activates as soon as the host server restarts with the updated binary."}
          </span>
        </div>
      ) : (
        <>
          <div className="cl-card space-y-3">
            <strong className="flex items-center gap-2 text-sm">
              <Layers size={15} aria-hidden />
              {th ? "กฎวิเคราะห์และแนวโน้มสำคัญ" : "Executive Insights"}
            </strong>
            {analysis.insights.length === 0 ? (
              <p className="cl-page-sub text-xs">
                {th
                  ? "ยังไม่มีแนวโน้มหรือความผิดปกติเกินเกณฑ์ใน Lineage Store"
                  : "No threshold insights detected in the Lineage Store yet."}
              </p>
            ) : (
              <div className="cl-grid">
                {analysis.insights.map((ins) => (
                  <div key={ins.id} className="cl-card space-y-1">
                    <span className="cl-badge text-xs uppercase">{ins.kind}</span>
                    <div className="text-xs font-semibold">{th ? ins.titleTh : ins.titleEn}</div>
                    <div className="cl-page-sub text-xs">{th ? ins.detailTh : ins.detailEn}</div>
                    <div className="text-xs text-[var(--muted-ink)]">
                      {th ? `อ้างอิง ${ins.cited} แถวต้นทาง` : `${ins.cited} source row citation(s)`}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>

          {mobileExecutive ? (
            <details className="cl-exec-accordion">
              <summary>{th ? "เครื่องมือ Lineage และส่งออกข้อมูล" : "Lineage Store & Export Tools"}</summary>
              <div className="cl-exec-accordion-body" style={{ paddingTop: 12 }}>
                {lineageToolsSection}
              </div>
            </details>
          ) : (
            lineageToolsSection
          )}
        </>
      )}
    </>
  );

  if (embedded) {
    return (
      <div className="space-y-4" data-testid="erp-data-factory-view">
        {innerContent}
      </div>
    );
  }

  return (
    <section aria-labelledby="title-data-factory" className="space-y-4" data-testid="data-factory-page">
      <FactoryHeader />
      {innerContent}
    </section>
  );
}
