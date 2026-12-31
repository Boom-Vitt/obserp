import { fetchJSON, MAX_SAFE_SATANG } from "./api";

export type ORMFieldType =
  | "text"
  | "integer"
  | "satang"
  | "bps"
  | "boolean"
  | "date"
  | "datetime"
  | "selection"
  | "many2one"
  | "many2many"
  | "computed";

export interface ORMField {
  model_key: string;
  field_key: string;
  label_en: string;
  label_th: string;
  field_type: ORMFieldType;
  required: boolean;
  unique_in_org: boolean;
  readonly: boolean;
  default_value?: unknown;
  options?: string[];
  target_model?: string;
  formula?: string;
  privacy_class: "internal" | "personal" | "sensitive";
  sort_order: number;
  archived_at?: string;
}

interface ORMModel {
  model_key: string;
  label_en: string;
  label_th: string;
  module: string;
  extends_target?: string;
  zero_phi: boolean;
  read_cap: string;
  write_cap: string;
  states: string[];
  transitions: Record<string, string[]>;
  revision: number;
  fields: ORMField[];
  record_count: number;
}

interface ORMTemplateMeta {
  id: string;
  model_key: string;
  label_en: string;
  label_th: string;
  module: string;
  summary_en: string;
  summary_th: string;
  field_count: number;
}

interface ORMModelsResponse {
  ok: boolean;
  models: ORMModel[];
  templates: ORMTemplateMeta[];
  extensible_targets: string[];
  field_types: ORMFieldType[];
  modules: string[];
  capabilities: string[];
  persistence: "memory" | "postgres";
  can_manage_schema: boolean;
  role: string;
}

export interface ORMRecord {
  model_key: string;
  id: string;
  target_ref?: string;
  state?: string;
  data: Record<string, unknown>;
  computed?: Record<string, number>;
  revision: number;
  created_by: string;
  updated_by: string;
  archived_at?: string;
  created_at: string;
  updated_at: string;
}

export interface ORMPredicate {
  field: string;
  op: "=" | "!=" | ">" | ">=" | "<" | "<=" | "ilike" | "in" | "not_in" | "is_null";
  value?: unknown;
}

interface ORMSearchResponse {
  ok: boolean;
  model_key: string;
  items: ORMRecord[];
  total: number;
  has_more: boolean;
  expanded?: Record<string, Record<string, ORMRecord>>;
  persistence: string;
}

interface ORMGroupRow {
  key: string;
  count: number;
  sums?: Record<string, number>;
  mins?: Record<string, number>;
  maxs?: Record<string, number>;
}

interface ORMGroupResponse {
  ok: boolean;
  result: {
    model_key: string;
    group_by: string;
    groups: ORMGroupRow[];
    totals?: Record<string, number>;
    total_count: number;
  };
  persistence: string;
}

interface ORMAuditEvent {
  seq: number;
  action: string;
  model_key: string;
  record_id?: string;
  actor_user_id: string;
  revision: number;
  summary?: Record<string, unknown>;
  created_at: string;
}

/** Formats exact integer satang (100 satang = 1 THB) via pure integer division. Never uses floats. */
export function formatSatangBaht(satang: unknown): string {
  if (typeof satang !== "number" || !Number.isSafeInteger(satang)) {
    return "฿0.00";
  }
  const neg = satang < 0;
  const abs = Math.abs(satang);
  const whole = Math.trunc(abs / 100);
  const frac = String(abs % 100).padStart(2, "0");
  const wholeStr = whole.toString().replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  return `${neg ? "-" : ""}฿${wholeStr}.${frac}`;
}

/** Parses signed THB text ("1,500.25", "-250") into exact integer satang without parseFloat. */
export function parseSignedBahtToSatang(raw: string): number | null {
  const cleaned = raw.trim().replace(/,/g, "").replace(/\s+/g, "");
  const m = /^(-?)(\d{1,13})(?:\.(\d{1,2}))?$/.exec(cleaned);
  if (!m) return null;
  const sign = m[1] === "-" ? -1 : 1;
  const whole = Number(m[2]);
  const frac = Number((m[3] ?? "").padEnd(2, "0"));
  const absSatang = whole * 100 + frac;
  if (!Number.isSafeInteger(absSatang) || absSatang > MAX_SAFE_SATANG) {
    return null;
  }
  return absSatang === 0 ? 0 : sign * absSatang;
}

export function fetchORMModels(): Promise<ORMModelsResponse> {
  return fetchJSON<ORMModelsResponse>("/api/v2/orm/models");
}

export function installORMTemplate(template_id: string): Promise<{ ok: boolean; model: ORMModel }> {
  return fetchJSON("/api/v2/orm/templates/install", {
    method: "POST",
    body: JSON.stringify({ template_id }),
  });
}

export function upsertORMModel(payload: {
  model_key: string;
  label_en: string;
  label_th?: string;
  module: string;
  extends_target?: string;
  states?: string[];
  transitions?: Record<string, string[]>;
  read_cap?: string;
  write_cap?: string;
}): Promise<{ ok: boolean; model: ORMModel }> {
  return fetchJSON("/api/v2/orm/models", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function upsertORMField(payload: {
  model_key: string;
  action?: "upsert" | "archive";
  field_key: string;
  label_en?: string;
  label_th?: string;
  field_type?: ORMFieldType;
  required?: boolean;
  unique_in_org?: boolean;
  options?: string[];
  target_model?: string;
  formula?: string;
  sort_order?: number;
}): Promise<{ ok: boolean; model: ORMModel }> {
  return fetchJSON("/api/v2/orm/models/fields", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function searchORMRecords(payload: {
  model_key: string;
  domain?: ORMPredicate[];
  logic?: "and" | "or";
  limit?: number;
  offset?: number;
  expand?: boolean;
}): Promise<ORMSearchResponse> {
  return fetchJSON("/api/v2/orm/records/search", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function groupORMRecords(payload: {
  model_key: string;
  group_by: string;
  agg_fields?: string[];
  domain?: ORMPredicate[];
}): Promise<ORMGroupResponse> {
  return fetchJSON("/api/v2/orm/records/group", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function upsertORMRecord(payload: {
  model_key: string;
  id?: string;
  target_ref?: string;
  state?: string;
  data: Record<string, unknown>;
  expected_revision?: number;
}): Promise<{ ok: boolean; record: ORMRecord }> {
  return fetchJSON("/api/v2/orm/records", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function archiveORMRecord(modelKey: string, id: string, expectedRevision?: number): Promise<{ ok: boolean }> {
  const params = new URLSearchParams({ model: modelKey, id });
  if (expectedRevision && expectedRevision > 0) {
    params.set("expected_revision", String(expectedRevision));
  }
  return fetchJSON(`/api/v2/orm/records?${params.toString()}`, { method: "DELETE" });
}

export function fetchORMAudit(modelKey?: string, limit = 50): Promise<{ ok: boolean; items: ORMAuditEvent[] }> {
  const params = new URLSearchParams({ limit: String(limit) });
  if (modelKey) params.set("model", modelKey);
  return fetchJSON(`/api/v2/orm/audit?${params.toString()}`);
}
