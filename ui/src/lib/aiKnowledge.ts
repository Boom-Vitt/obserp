// Client for the plain "AI knowledge" page (cmd/obserpd/ai_knowledge.go).
import { fetchJSON, httpErrorMessage, HttpError, notifyUnauthorized } from "./api";
import { workspaceFetch } from "./workspaceFetch";
import { AttachmentRejected, fileReviewCode, prepareLocalFile } from "./storageFilesApi";
import { hasPhotoHeader, sniff } from "../components/ai/attachments";

export type LearnedFileState = "ready" | "learning" | "flagged" | "failed";

export interface LearnedFile {
  id: string;
  note_id?: string;
  sha256?: string;
  name: string;
  kind_label?: string;
  /** Folder the document came from; "" for documents added on the page. */
  source: string;
  state?: LearnedFileState;
  status_th?: string;
  reason_th?: string;
  role?: string;
  role_th?: string;
  updated_at: string;
}

export interface KnowledgeStatus {
  state: "ready" | "learning" | "problem";
  problem?: "failed" | "stopped";
  articles?: number;
  documents: number;
  flagged?: number;
  failed?: number;
  updated_at?: string;
  done: number;
  total: number;
  files: LearnedFile[];
}

export interface KnowledgeResponse {
  status: KnowledgeStatus;
  added: number;
  skipped: number;
  duplicate?: number;
  held?: number;
  review_issues?: Record<string, number>;
}

export interface KnowledgeHit {
  kind: "article" | "document" | "record";
  title: string;
  excerpt: string;
  source?: string;
  article_id?: string;
  href?: string;
  /** Documents only: the matched passage, shown in the reader. */
  text?: string;
}

interface KnowledgeSearchResponse {
  query: string;
  hits: KnowledgeHit[];
  notice?: string;
}

/** A file to add, with the folder path it came from ("" for loose files). */
export interface PickedFile {
  file: File;
  folder: string;
}

const ENDPOINT = "/api/v2/ai/knowledge";

// The knowledge and logo endpoints can only store PNG, JPEG or WebP stills.
const cameraPhotos = [".png", ".webp", ".jpg", ".jpeg", ".heic", ".heif", ".avif", ".tif", ".tiff", ".bmp", ".gif", ".jfif", ".jpe"];

export async function prepareCameraPhoto(file: File, signal?: AbortSignal): Promise<File> {
  const image = await (await prepareLocalFile(file, "prepare_image", signal)).blob();
  const header = new Uint8Array(await image.slice(0, 12).arrayBuffer());
  signal?.throwIfAborted();
  if (image.size > 3 * 1024 * 1024 || !["image/jpeg", "image/png"].includes(image.type) || sniff(header) !== image.type)
    throw new AttachmentRejected("scan_not_verified");
  // The library replaces changed files by name and deduplicates identical bytes by hash.
  const id = Array.from(crypto.getRandomValues(new Uint32Array(3)), n => n.toString(16).padStart(8, "0")).join("-");
  const suffix = "-" + id + (image.type === "image/png" ? ".png" : ".jpg");
  const stem = file.name.replace(/\.[^.]+$/, "");
  // knowledgeName accepts at most 200 UTF-8 bytes. The scanner already checked the original name.
  const name = (stem && new TextEncoder().encode(stem + suffix).length <= 200 ? stem : "photo") + suffix;
  return new File([image], name, { type: image.type });
}

// Supported text, structured tables, Office documents, PDFs, and scanned images (knowledge.go).
export const LEARNABLE_EXTENSIONS = [
  ".pdf", ".docx", ".xlsx",
  ...cameraPhotos,
  ".md", ".txt", ".csv", ".tsv", ".json", ".jsonl", ".html", ".yaml", ".yml", ".toml", ".sql", ".css",
  ".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".dart", ".swift", ".m", ".rs", ".sh",
];
/** datafactory.KnowledgeMaxFileBytes (16 MiB). */
export const MAX_FILE_BYTES = 16 * 1024 * 1024;
const BATCH_FILES = 100;
const BATCH_BYTES = 60 * 1024 * 1024; // under the server's 100 MiB request cap

function fileIssue(file: File): "unsupported" | "tooLarge" | null {
  const name = file.name.toLowerCase();
  const dot = name.lastIndexOf(".");
  const unnamedPhoto = dot === -1 && file.type.startsWith("image/");
  if (!unnamedPhoto && (dot <= 0 || !LEARNABLE_EXTENSIONS.includes(name.slice(dot)))) return "unsupported";
  return file.size <= MAX_FILE_BYTES ? null : "tooLarge";
}

export function learnable(file: File): boolean {
  return fileIssue(file) === null;
}

export const fetchKnowledge = () => fetchJSON<KnowledgeResponse>(ENDPOINT);
/** The retry button: learn the knowledge folder again. */
export const retryKnowledge = () => fetchJSON<KnowledgeResponse>(ENDPOINT, { method: "POST" });
export const forgetKnowledge = (id: string) => fetchJSON<KnowledgeResponse>(`${ENDPOINT}?id=${encodeURIComponent(id)}`, { method: "DELETE" });
export const searchKnowledge = (q: string) => fetchJSON<KnowledgeSearchResponse>(`${ENDPOINT}/search?q=${encodeURIComponent(q)}`);

async function postFiles(files: File[], folder: string, role: string, signal?: AbortSignal): Promise<KnowledgeResponse> {
  const form = new FormData();
  if (folder) form.append("folder", folder);
  if (role) form.append("role", role);
  for (const f of files) form.append("file", f, f.name);
  const res = await workspaceFetch(ENDPOINT, { method: "POST", credentials: "same-origin", body: form, signal });
  if (!res.ok) {
    if (res.status === 401) notifyUnauthorized();
    const review = fileReviewCode(await res.clone().json().catch(() => null));
    if (review) throw new AttachmentRejected(review);
    throw new HttpError(res.status, await httpErrorMessage(res, ENDPOINT));
  }
  return (await res.json()) as KnowledgeResponse;
}

/**
 * Sends the files the AI can read, one folder at a time in batches the server accepts. Learning
 * starts on the server with the first batch. Unreadable files are counted, never sent.
 */
export async function addKnowledge(
  picked: PickedFile[],
  role = "",
  signal?: AbortSignal,
): Promise<{ added: number; skipped: number; duplicate: number; status?: KnowledgeStatus; unsupported: number; tooLarge: number; reviewIssues: string[] }> {
  const rejected = { unsupported: 0, tooLarge: 0 };
  const reviewIssues = new Set<string>();
  let added = 0;
  let duplicate = 0;
  let status: KnowledgeStatus | undefined;
  const byFolder = new Map<string, File[]>();
  for (const p of picked) {
    const file = p.file;
    let issue = fileIssue(file);
    if (issue === "unsupported" && !file.name.includes(".") && file.size > 0 && file.size <= MAX_FILE_BYTES &&
        (!file.type || file.type === "application/octet-stream")) {
      signal?.throwIfAborted();
      const header = new Uint8Array(await file.slice(0, 12).arrayBuffer());
      signal?.throwIfAborted();
      if (hasPhotoHeader(header)) issue = null;
    }
    if (issue) {
      rejected[issue]++;
      continue;
    }
    const list = byFolder.get(p.folder) ?? [];
    list.push(file);
    byFolder.set(p.folder, list);
  }
  let skipped = rejected.unsupported + rejected.tooLarge;
  for (const [folder, files] of byFolder) {
    let batch: File[] = [];
    let bytes = 0;
    const flush = async () => {
      if (batch.length === 0) return;
      signal?.throwIfAborted();
      const res = await postFiles(batch, folder, role, signal);
      added += res.added;
      skipped += res.skipped + (res.held ?? 0);
      if (res.held) reviewIssues.add("patient_data_blocked");
      for (const [code, count] of Object.entries(res.review_issues ?? {})) {
        if (!Number.isSafeInteger(count) || count < 1 || !fileReviewCode({ code })) continue;
        skipped += count;
        reviewIssues.add(code);
      }
      duplicate += res.duplicate ?? 0;
      status = res.status;
      batch = [];
      bytes = 0;
    };
    for (const file of files) {
      signal?.throwIfAborted();
      const name = file.name.toLowerCase();
      let f = file;
      if (!name.includes(".") || cameraPhotos.some(ext => name.endsWith(ext))) {
        try {
          f = await prepareCameraPhoto(file, signal);
        } catch (error) {
          if (!(error instanceof AttachmentRejected) ||
            ["access_denied", "choose_operating_site", "identity_changed", "operating_site_changed"].includes(error.reason)) throw error;
          const review = fileReviewCode(error);
          if (review) reviewIssues.add(review);
          skipped++;
          continue;
        }
      }
      if (batch.length === BATCH_FILES || bytes + f.size > BATCH_BYTES) await flush();
      batch.push(f);
      bytes += f.size;
    }
    await flush();
  }
  return { added, skipped, duplicate, status, ...rejected, reviewIssues: [...reviewIssues] };
}

/** Files from a folder picker (<input webkitdirectory>): each keeps its folder path. */
export function pickedFromInput(files: FileList | File[]): PickedFile[] {
  return [...files].map((file) => {
    const parts = (file.webkitRelativePath || "").split("/").filter(Boolean);
    return { file, folder: parts.slice(0, -1).join("/") };
  });
}

const SKIPPED_FOLDERS = new Set(["node_modules", "__MACOSX"]);

/**
 * Files from a drop, walking dropped folders. Call it straight from the drop handler: the browser
 * clears the dropped items once the handler returns, so they are read before the first await.
 */
export async function pickedFromDrop(dt: DataTransfer, signal?: AbortSignal): Promise<PickedFile[]> {
  const entries = [...dt.items].map((item) => item.webkitGetAsEntry?.() ?? null).filter((e): e is FileSystemEntry => e !== null);
  if (entries.length === 0) return [...dt.files].map((file) => ({ file, folder: "" }));
  const out: PickedFile[] = [];
  const walk = async (entry: FileSystemEntry): Promise<void> => {
    signal?.throwIfAborted();
    if (entry.name.startsWith(".") || SKIPPED_FOLDERS.has(entry.name)) return;
    if (entry.isFile) {
      const file = await new Promise<File>((resolve, reject) => (entry as FileSystemFileEntry).file(resolve, reject));
      out.push({ file, folder: entry.fullPath.split("/").filter(Boolean).slice(0, -1).join("/") });
      return;
    }
    const reader = (entry as FileSystemDirectoryEntry).createReader();
    for (;;) {
      signal?.throwIfAborted();
      const batch = await new Promise<FileSystemEntry[]>((resolve, reject) => reader.readEntries(resolve, reject));
      if (batch.length === 0) return;
      for (const child of batch) await walk(child);
    }
  };
  for (const entry of entries) await walk(entry);
  return out;
}
