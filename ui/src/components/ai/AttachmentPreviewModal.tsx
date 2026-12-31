import { Download, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { StoredAttachmentRef } from "../../lib/storageFilesApi";
import { workspaceFetch } from "../../lib/workspaceFetch";
import { isNativeMobileShell } from "../../lib/platform";
import { useI18n } from "../../lib/i18n";

export default function AttachmentPreviewModal({ file, onClose }: { file: StoredAttachmentRef; onClose: () => void }) {
  const th = useI18n().locale === "th";
  const dialog = useRef<HTMLDialogElement>(null);
  const [zoom, setZoom] = useState(false);
  const [pdfUrl, setPdfUrl] = useState("");
  const [text, setText] = useState("");
  const [failed, setFailed] = useState(false);
  const image = file.content_type.startsWith("image/");
  const pdf = file.content_type === "application/pdf";
  useEffect(() => {
    const el = dialog.current;
    if (el && !el.open) el.showModal?.();
    return () => { if (el?.open) el.close?.(); };
  }, []);
  useEffect(() => {
    if (image) return;
    let blobUrl = "";
    const controller = new AbortController();
    void workspaceFetch(file.preview_url, { signal: controller.signal })
      .then(async (res) => {
        if (!res.ok) throw new Error();
        if (pdf && res.headers.get("content-type")?.startsWith("application/pdf")) {
          const blob = await res.blob();
          if (controller.signal.aborted) return;
          blobUrl = URL.createObjectURL(blob);
          setPdfUrl(blobUrl);
          return;
        }
        if (!res.headers.get("content-type")?.startsWith("text/")) throw new Error();
        setText((await res.text()).slice(0, 100000));
      })
      .catch(() => {
        if (!controller.signal.aborted) setFailed(true);
      });
    return () => {
      controller.abort();
      if (blobUrl) URL.revokeObjectURL(blobUrl);
    };
  }, [file.preview_url, image, pdf]);
  return (
    <dialog ref={dialog} className="ob-sheet ob-preview" onClose={e => { if (!e.currentTarget.open) onClose(); }}
      onClick={e => { if (e.target === e.currentTarget) onClose(); }} aria-labelledby="file-title" data-testid="attachment-preview">
      <header>
        <strong id="file-title">{file.filename}</strong>
        <button type="button" className="cl-btn" aria-label={th ? "ปิด" : "Close"} data-testid="attachment-close" onClick={onClose}>
          <X size={18} />
        </button>
      </header>
      <div className="ob-preview-body">
        {failed ? (
          <p>{th ? "ไม่มีตัวอย่าง ดาวน์โหลดเพื่อเปิดไฟล์" : "Preview unavailable. Download to open."}</p>
        ) : image ? (
          <button type="button" aria-pressed={zoom} aria-label={th ? "ขยายภาพ" : "Zoom image"} onClick={() => setZoom(!zoom)}>
            <img src={file.preview_url} alt={file.filename} onError={() => setFailed(true)} />
          </button>
        ) : pdf ? (
          pdfUrl && <iframe title={file.filename} src={pdfUrl} sandbox="" />
        ) : (
          <pre>{text}</pre>
        )}
      </div>
      <footer>
        <span className="ob-verified">
          {th ? "ผ่านการสแกนไฟล์" : "File scanned"} · SHA-256 {file.sha256.slice(0, 12)}
        </span>
        {pdf && !isNativeMobileShell() && (
          <a className="cl-btn" href={pdfUrl || file.preview_url} target="_blank" rel="noopener noreferrer">
            {th ? "เปิด PDF" : "Open PDF"}
          </a>
        )}
        <a className="cl-btn cl-btn-primary" href={file.download_url} download={file.filename} data-testid="attachment-download">
          <Download size={16} />
          {th ? "ดาวน์โหลด" : "Download"}
        </a>
      </footer>
    </dialog>
  );
}
