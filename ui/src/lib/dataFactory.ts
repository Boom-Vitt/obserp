import { formatSatangTHB } from "./money";

interface FactoryModeledRow {
  on?: string;
  amount_satang?: number;
  segment?: string;
  ref?: string;
}

export interface FactoryFieldTag {
  field: string;
  kind: string;
  classification: string;
  pii: boolean;
  included: boolean;
}

export interface FactoryRunSummary {
  id: string;
  dataset: string;
  parser: string;
  file_name?: string | null;
  file_sha256: string;
  file_bytes: number;
  batch_id?: string | null;
  counts: { raw: number; cleaned: number; rejected: number; duplicates: number; erased?: number };
  created_at: string;
  reverted_at?: string | null;
  status?: string;
}

export interface FactoryDatasetRow {
  run: string;
  row: number;
  dataset: string;
  data: Record<string, unknown>;
  modeled: FactoryModeledRow;
}

export interface FactoryDatasetRead {
  generated_at: string;
  include_pii: boolean;
  truncated: boolean;
  runs: FactoryRunSummary[];
  fields: Record<string, FactoryFieldTag[]>;
  rows: FactoryDatasetRow[];
}

interface FactoryFieldProfile {
  field: string;
  classification: string;
  included: boolean;
  filled: number;
  missing: number;
  distinct: number;
  min: string | null;
  max: string | null;
  top: { value: string; count: number }[];
}

interface FactoryDatasetProfile {
  dataset: string;
  labelTh: string;
  labelEn: string;
  rows: number;
  runs: number;
  fields: FactoryFieldProfile[];
}

interface FactoryInsight {
  id: string;
  kind: "trend" | "anomaly" | "segment";
  dataset: string;
  titleTh: string;
  titleEn: string;
  detailTh: string;
  detailEn: string;
  cited: number;
  citations: { run: string; row: number }[];
}

const DATASET_LABELS: Record<string, { th: string; en: string }> = {
  gl_account: { th: "ผังบัญชี", en: "Chart of Accounts" },
  vendor: { th: "ผู้ขาย", en: "Vendors" },
  product: { th: "สินค้า", en: "Products" },
  opening_balance: { th: "ยอดยกมา", en: "Opening Balances" },
  open_ar: { th: "ลูกหนี้คงค้าง", en: "Open Receivables" },
  open_ap: { th: "เจ้าหนี้คงค้าง", en: "Open Payables" },
  stock_on_hand: { th: "สต็อกตั้งต้น", en: "Stock on Hand" },
  ocr_document: { th: "เอกสาร OCR", en: "OCR Documents" },
  chat_message: { th: "ข้อความที่นำเข้า", en: "Imported Messages" },
};

export function datasetDisplayLabel(dataset: string, th: boolean): string {
  const entry = DATASET_LABELS[dataset];
  if (!entry) return dataset;
  return th ? entry.th : entry.en;
}

export function parseGenericChatExport(rawText: string, fileName = "chat-export.txt"): {
  parser: "chat_json" | "chat_text";
  rows: Array<{
    row: number;
    key?: string;
    raw: unknown;
    cleaned?: { sent_at: string; author: string; text: string };
    issues?: string[];
  }>;
} {
  const trimmed = rawText.trim();
  if (!trimmed) {
    return { parser: "chat_text", rows: [] };
  }

  if (trimmed.startsWith("[")) {
    try {
      const parsed = JSON.parse(trimmed) as unknown[];
      if (Array.isArray(parsed)) {
        const rows = parsed.slice(0, 500).map((item, idx) => {
          const rec = (item && typeof item === "object" ? item : {}) as Record<string, unknown>;
          const sentRaw = String(rec.sent_at ?? rec.timestamp ?? rec.date ?? "").trim();
          const author = String(rec.author ?? rec.sender ?? rec.from ?? "").trim();
          const text = String(rec.text ?? rec.body ?? rec.message ?? "").trim();
          const normalizedTs = /^\d{4}-\d{2}-\d{2}$/.test(sentRaw)
            ? `${sentRaw}T00:00:00+07:00`
            : /^\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}(:\d{2})?$/.test(sentRaw)
              ? `${sentRaw.replace(" ", "T")}+07:00`
              : sentRaw;
          if (!normalizedTs || !author || !text || Number.isNaN(Date.parse(normalizedTs))) {
            return { row: idx + 1, raw: item, issues: ["Invalid timestamp, author, or text"] };
          }
          return {
            row: idx + 1,
            key: `chat:${fileName}:${idx + 1}:${normalizedTs}:${author}`,
            raw: item,
            cleaned: { sent_at: normalizedTs, author, text },
          };
        });
        return { parser: "chat_json", rows };
      }
    } catch {
      // fall through to line parser
    }
  }

  const lines = rawText.split(/\r?\n/).filter((l) => l.trim().length > 0).slice(0, 500);
  const lineRe = /^(\d{4}-\d{2}-\d{2})[ T](\d{2}:\d{2}(?::\d{2})?)\s+([^:]{1,80}):\s+(.+)$/;
  const rows = lines.map((line, idx) => {
    const m = lineRe.exec(line.trim());
    if (!m) {
      return { row: idx + 1, raw: line, issues: ["Expected 'YYYY-MM-DD HH:MM author: text'"] };
    }
    const ts = `${m[1]}T${m[2].length === 5 ? `${m[2]}:00` : m[2]}+07:00`;
    const author = m[3].trim();
    const text = m[4].trim();
    return {
      row: idx + 1,
      key: `chat:${fileName}:${idx + 1}:${ts}:${author}`,
      raw: line,
      cleaned: { sent_at: ts, author, text },
    };
  });
  return { parser: "chat_text", rows };
}

export function profileAndAnalyzeDataset(dataset: FactoryDatasetRead): {
  profiles: FactoryDatasetProfile[];
  insights: FactoryInsight[];
} {
  const byDataset = new Map<string, FactoryDatasetRow[]>();
  for (const r of dataset.rows) {
    const list = byDataset.get(r.dataset) ?? [];
    list.push(r);
    byDataset.set(r.dataset, list);
  }

  const profiles: FactoryDatasetProfile[] = [];
  const insights: FactoryInsight[] = [];

  for (const [ds, rows] of byDataset.entries()) {
    const tags = dataset.fields[ds] ?? [];
    const runIDs = new Set(rows.map((r) => r.run));
    const fields: FactoryFieldProfile[] = tags.map((tag) => {
      if (!tag.included) {
        return {
          field: tag.field,
          classification: tag.classification,
          included: false,
          filled: 0,
          missing: rows.length,
          distinct: 0,
          min: null,
          max: null,
          top: [],
        };
      }
      const counts = new Map<string, number>();
      let filled = 0;
      let min: string | null = null;
      let max: string | null = null;
      for (const r of rows) {
        const val = r.data[tag.field];
        if (val === undefined || val === null || val === "") continue;
        filled++;
        const s = String(val);
        counts.set(s, (counts.get(s) ?? 0) + 1);
        if (min === null || s < min) min = s;
        if (max === null || s > max) max = s;
      }
      const top = [...counts.entries()]
        .sort((a, b) => b[1] - a[1])
        .slice(0, 3)
        .map(([value, count]) => ({ value, count }));
      return {
        field: tag.field,
        classification: tag.classification,
        included: true,
        filled,
        missing: rows.length - filled,
        distinct: counts.size,
        min,
        max,
        top,
      };
    });

    const label = DATASET_LABELS[ds] ?? { th: ds, en: ds };
    profiles.push({ dataset: ds, labelTh: label.th, labelEn: label.en, rows: rows.length, runs: runIDs.size, fields });

    // 1. Deterministic Trend rule (>= 3 rows in latest & previous month, >= 25% delta).
    const useAmounts = rows.some((r) => typeof r.modeled.amount_satang === "number");
    const byMonth = new Map<string, FactoryDatasetRow[]>();
    for (const r of rows) {
      const m = r.modeled.on?.slice(0, 7);
      if (!m || !/^\d{4}-\d{2}$/.test(m)) continue;
      const list = byMonth.get(m) ?? [];
      list.push(r);
      byMonth.set(m, list);
    }
    const months = [...byMonth.keys()].sort();
    if (months.length >= 2) {
      const prevM = months[months.length - 2];
      const curM = months[months.length - 1];
      const prevRows = byMonth.get(prevM)!;
      const curRows = byMonth.get(curM)!;
      if (prevRows.length >= 3 && curRows.length >= 3) {
        const measure = (list: FactoryDatasetRow[]) =>
          useAmounts ? list.reduce((s, x) => s + (x.modeled.amount_satang ?? 0), 0) : list.length;
        const prevVal = measure(prevRows);
        const curVal = measure(curRows);
        if (prevVal !== 0) {
          const ratio = (curVal - prevVal) / Math.abs(prevVal);
          if (Math.abs(ratio) >= 0.25) {
            const pct = Math.round(ratio * 100);
            insights.push({
              id: `trend-${ds}-${curM}`,
              kind: "trend",
              dataset: ds,
              titleTh: `${label.th}: เปลี่ยนแปลง ${pct > 0 ? `+${pct}%` : `${pct}%`} (${curM})`,
              titleEn: `${label.en}: ${pct > 0 ? `+${pct}%` : `${pct}%`} month-over-month (${curM})`,
              detailTh: `เทียบ ${prevM} (${useAmounts ? formatSatangTHB(prevVal) : `${prevVal} แถว`}) กับ ${curM} (${useAmounts ? formatSatangTHB(curVal) : `${curVal} แถว`})`,
              detailEn: `${prevM} (${useAmounts ? formatSatangTHB(prevVal) : `${prevVal} rows`}) -> ${curM} (${useAmounts ? formatSatangTHB(curVal) : `${curVal} rows`})`,
              cited: prevRows.length + curRows.length,
              citations: [...prevRows, ...curRows].slice(0, 20).map((x) => ({ run: x.run, row: x.row })),
            });
          }
        }
      }
    }

    // 2. Deterministic Robust Z-score Anomaly (>= 8 numeric rows, |z| >= 3.5).
    const numRows = rows.filter((r) => typeof r.modeled.amount_satang === "number");
    if (numRows.length >= 8) {
      const vals = numRows.map((r) => r.modeled.amount_satang!).sort((a, b) => a - b);
      const med = vals[Math.floor(vals.length / 2)];
      const devs = vals.map((v) => Math.abs(v - med)).sort((a, b) => a - b);
      const mad = devs[Math.floor(devs.length / 2)];
      if (mad > 0) {
        const outliers = numRows.filter((r) => (0.6745 * Math.abs(r.modeled.amount_satang! - med)) / mad >= 3.5);
        if (outliers.length > 0) {
          insights.push({
            id: `anomaly-${ds}`,
            kind: "anomaly",
            dataset: ds,
            titleTh: `${label.th}: พบค่าผิดปกติ ${outliers.length} รายการ`,
            titleEn: `${label.en}: ${outliers.length} statistical outlier row(s)`,
            detailTh: `ค่ามัธยฐาน ${formatSatangTHB(med)} (Robust Z >= 3.5)`,
            detailEn: `Median ${formatSatangTHB(med)} with robust Z-score >= 3.5`,
            cited: outliers.length,
            citations: outliers.slice(0, 20).map((x) => ({ run: x.run, row: x.row })),
          });
        }
      }
    }

    // 3. Deterministic Segment Dominance (>= 5 rows, >= 50% share).
    const segRows = rows.filter((r) => Boolean(r.modeled.segment));
    if (segRows.length >= 5) {
      const buckets = new Map<string, FactoryDatasetRow[]>();
      for (const r of segRows) {
        const k = r.modeled.segment!;
        const list = buckets.get(k) ?? [];
        list.push(r);
        buckets.set(k, list);
      }
      const total = useAmounts
        ? segRows.reduce((s, x) => s + Math.abs(x.modeled.amount_satang ?? 0), 0)
        : segRows.length;
      if (total > 0) {
        for (const [seg, list] of buckets.entries()) {
          const shareVal = useAmounts
            ? list.reduce((s, x) => s + Math.abs(x.modeled.amount_satang ?? 0), 0)
            : list.length;
          const share = shareVal / total;
          if (share >= 0.5) {
            const pct = Math.round(share * 100);
            insights.push({
              id: `segment-${ds}-${seg}`,
              kind: "segment",
              dataset: ds,
              titleTh: `${label.th}: กลุ่ม “${seg}” คิดเป็น ${pct}%`,
              titleEn: `${label.en}: segment “${seg}” accounts for ${pct}%`,
              detailTh: `${list.length} รายการ จากทั้งหมด ${segRows.length} รายการที่มีกลุ่ม`,
              detailEn: `${list.length} of ${segRows.length} segmented rows`,
              cited: list.length,
              citations: list.slice(0, 20).map((x) => ({ run: x.run, row: x.row })),
            });
            break;
          }
        }
      }
    }
  }

  return { profiles, insights };
}

export function buildJsonlAndDataCard(dataset: FactoryDatasetRead): {
  fileStem: string;
  jsonl: string;
  dataCardJson: string;
} {
  const jsonl = dataset.rows.map((r) => JSON.stringify(r)).join("\n");
  const stamp = (dataset.generated_at || new Date().toISOString()).slice(0, 10);
  const dataCardJson = JSON.stringify(
    {
      name: `obserp-data-factory-${stamp}`,
      generated_at: dataset.generated_at,
      include_pii: dataset.include_pii,
      row_count: dataset.rows.length,
      truncated: dataset.truncated,
      runs: dataset.runs.map((r) => ({
        id: r.id,
        dataset: r.dataset,
        parser: r.parser,
        file_sha256: r.file_sha256,
        counts: r.counts,
      })),
    },
    null,
    2,
  );
  return {
    fileStem: `obserp-data-factory-${stamp}`,
    jsonl,
    dataCardJson,
  };
}
