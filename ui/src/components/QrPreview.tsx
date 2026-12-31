import { useEffect, useState } from "react";
import QRCode from "qrcode";

export default function QrPreview({
  payload,
  caption,
}: {
  payload: string;
  caption?: string;
}) {
  const [dataUrl, setDataUrl] = useState<string>("");

  useEffect(() => {
    let cancelled = false;
    void QRCode.toDataURL(payload, {
      width: 196,
      margin: 1,
      color: { dark: "#0b1222", light: "#ffffff" },
    }).then((url) => {
      if (!cancelled) setDataUrl(url);
    });
    return () => {
      cancelled = true;
    };
  }, [payload]);

  return (
    <div className="flex flex-col items-center gap-2">
      <div className="cl-qr-box">
        {dataUrl ? (
          <img src={dataUrl} alt={caption ?? "PromptPay QR"} width={180} height={180} />
        ) : (
          <div className="grid h-[180px] w-[180px] place-items-center text-xs text-[#4a566e]">
            Generating QR...
          </div>
        )}
      </div>
      {caption ? <span className="cl-page-sub text-xs tabular-nums">{caption}</span> : null}
    </div>
  );
}
