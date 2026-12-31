import { fetchORMModels, installORMTemplate, searchORMRecords, upsertORMRecord, type ORMRecord } from "../../lib/ormApi";

export const DIGITAL_DOC_TEMPLATE_ID = "enterprise_digital_document";
export const DIGITAL_DOC_MODEL_KEY = "x_digital_document";

const DOC_TYPES = new Set(["accounting", "payment_slip", "contract", "receipt", "invoice", "general", "other"]);

export interface SaveDigitalDocumentInput {
  title?: string;
  documentType?: string;
  documentDate?: string;
  referenceNo?: string;
  counterparty?: string;
  filename?: string;
  rawText: string;
  extractedFields?: Record<string, unknown>;
  sourceOcrId?: string;
  tags?: string;
  confidenceRatio?: number | null;
  fieldMeta?: Record<string, { confidence?: number }>;
  verified?: boolean;
}

export interface SaveDigitalDocumentResult {
  record: ORMRecord;
  modelKey: string;
  studioHref: string;
}

export async function ensureDigitalDocumentModel(): Promise<{ installed: boolean; modelKey: string }> {
  const { models } = await fetchORMModels();
  if ((models ?? []).some((m) => m.model_key === DIGITAL_DOC_MODEL_KEY)) {
    return { installed: false, modelKey: DIGITAL_DOC_MODEL_KEY };
  }
  await installORMTemplate(DIGITAL_DOC_TEMPLATE_ID);
  return { installed: true, modelKey: DIGITAL_DOC_MODEL_KEY };
}

export async function saveOcrToDigitalDb(input: SaveDigitalDocumentInput): Promise<SaveDigitalDocumentResult> {
  const fullText = input.rawText.trim();
  if (!fullText) throw new Error("Document text is empty");
  await ensureDigitalDocumentModel();

  const counterparty = input.counterparty?.trim() || "";
  const referenceNo = input.referenceNo?.trim() || "";
  const docType = (input.documentType ?? "").trim().toLowerCase();
  const data: Record<string, unknown> = {
    title: input.title?.trim() || [counterparty, referenceNo].filter(Boolean).join(" — ") || input.filename?.trim() || "Scanned Document",
    document_type: DOC_TYPES.has(docType) ? docType : "general",
    full_text: fullText,
  };

  const date = input.documentDate?.trim() || "";
  if (/^\d{4}-\d{2}-\d{2}$/.test(date)) data.document_date = date;
  if (referenceNo) data.reference_no = referenceNo;
  if (counterparty) data.counterparty = counterparty;
  if (input.sourceOcrId?.trim()) data.source_ocr_id = input.sourceOcrId.trim();
  if (input.tags?.trim()) data.tags = input.tags.trim();

  const cleaned = Object.fromEntries(
    Object.entries(input.extractedFields ?? {}).filter(([, v]) => v != null && (typeof v !== "string" || v.trim() !== "")),
  );
  if (Object.keys(cleaned).length) data.extracted_fields_json = JSON.stringify(cleaned);

  let ratio = typeof input.confidenceRatio === "number" && Number.isFinite(input.confidenceRatio) ? input.confidenceRatio : undefined;
  if (ratio === undefined && input.fieldMeta) {
    const scores = Object.values(input.fieldMeta).map((m) => m?.confidence).filter((n): n is number => typeof n === "number" && Number.isFinite(n));
    if (scores.length) ratio = scores.reduce((a, b) => a + b, 0) / scores.length;
  }
  if (ratio !== undefined) data.confidence = Math.round(Math.max(0, Math.min(1, ratio)) * 10_000);

  const { record } = await upsertORMRecord({
    model_key: DIGITAL_DOC_MODEL_KEY,
    state: input.verified ? "verified" : "draft",
    data,
  });
  return { record, modelKey: DIGITAL_DOC_MODEL_KEY, studioHref: "/studio" };
}

export async function findSavedDigitalDocumentByScanId(sourceOcrId: string): Promise<ORMRecord | null> {
  const id = sourceOcrId.trim();
  if (!id) return null;
  try {
    const res = await searchORMRecords({
      model_key: DIGITAL_DOC_MODEL_KEY,
      domain: [{ field: "source_ocr_id", op: "=", value: id }],
      limit: 1,
    });
    return res.items?.[0] ?? null;
  } catch {
    return null;
  }
}
