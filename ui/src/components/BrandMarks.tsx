import { useEffect, useState } from "react";
import { fetchJSON } from "../lib/api";

export interface WorkspaceBrand {
  org_id: string;
  org_name: string;
  slug?: string;
  has_logo: boolean;
  logo_url?: string;
  logo_hash?: string;
  logo_mime?: string;
  role?: string;
  can_edit?: boolean;
}

export function fetchWorkspaceBrand(): Promise<WorkspaceBrand> {
  return fetchJSON<WorkspaceBrand>("/api/v2/workspace/brand");
}

function sizeClass(size: "sm" | "md" | "lg"): string {
  switch (size) {
    case "sm":
      return "is-sm";
    case "lg":
      return "is-lg";
    default:
      return "is-md";
  }
}

function extractInitials(orgName: string): string {
  const clean = orgName.trim();
  if (!clean) return "CO";
  const words = clean.split(/\s+/).filter(Boolean);
  if (words.length >= 2) {
    const a = Array.from(words[0])[0] ?? "";
    const b = Array.from(words[1])[0] ?? "";
    return (a + b).toUpperCase();
  }
  return Array.from(clean).slice(0, 2).join("").toUpperCase();
}

export function ObserpBrandMark({
  size = "md",
  showWordmark = false,
  testId = "obserp-brandmark",
}: {
  size?: "sm" | "md" | "lg";
  showWordmark?: boolean;
  testId?: string;
}) {
  return (
    <div className="cl-brand-mark">
      <img
        src="/brandmark.png"
        alt="obserp"
        className={`cl-brand-logo ${sizeClass(size)}`}
        data-testid={testId}
      />
      {showWordmark ? <span className="cl-brand-text">obserp</span> : null}
    </div>
  );
}

export function CompanyLogoBadge({
  orgName,
  logoUrl,
  size = "md",
  testId,
}: {
  orgName: string;
  logoUrl?: string;
  size?: "sm" | "md" | "lg";
  testId?: string;
}) {
  const [broken, setBroken] = useState(false);

  useEffect(() => {
    setBroken(false);
  }, [logoUrl]);

  if (logoUrl && !broken) {
    return (
      <img
        src={logoUrl}
        alt={orgName || "Company logo"}
        className={`cl-company-logo ${sizeClass(size)}`}
        data-testid={testId}
        onError={() => setBroken(true)}
      />
    );
  }

  return (
    <span
      className={`cl-company-monogram ${sizeClass(size)}`}
      aria-label={orgName || "Company"}
      data-testid={testId}
    >
      {extractInitials(orgName)}
    </span>
  );
}
