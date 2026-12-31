import { Check, ChevronDown, MapPin } from "lucide-react";
import { useRef } from "react";
import { useI18n } from "../lib/i18n";

/** Presentation model. The caller supplies only relationships the server disclosed. */
export interface BranchNode {
  id: string;
  name: string;
  selectable: boolean;
  children: BranchNode[];
}

export interface BranchView {
  roots: BranchNode[];
  selectedId: string | null;
  switching: boolean;
  selection?: "saved" | "only_grant" | "revoked" | "none";
  remembered?: boolean;
  /** Flat directory in server order, for the phone branch picker. */
  sites?: { code: string; name: string; address?: string; selectable: boolean }[];
  error?: string;
  /** remember: save "skip the picker next sign-in"; omitted keeps the saved flag. */
  select: (id: string | null, remember?: boolean) => void;
}

function selectedPath(nodes: BranchNode[], selectedId: string | null): string[] {
  for (const node of nodes) {
    if (node.selectable && node.id === selectedId) return [node.name];
    const path = selectedPath(node.children, selectedId);
    if (path.length) return [node.name, ...path];
  }
  return [];
}

export function OrganizationBranches({ view, onOpen }: { view: BranchView; onOpen?: () => void }) {
  const { t } = useI18n();
  const disclosure = useRef<HTMLDetailsElement>(null);
  const path = selectedPath(view.roots, view.selectedId);
  const current = path.join(" › ") || t(view.roots.length ? "allGrantedBranches" : "noBranches");

  const list = (nodes: BranchNode[]) => <ul>{nodes.map(node => (
    <li key={node.id}>
      {node.selectable ? (
        <button type="button" aria-current={node.id === view.selectedId || undefined}
          disabled={view.switching} onClick={() => {
            if (node.id !== view.selectedId) view.select(node.id);
            if (disclosure.current) {
              disclosure.current.open = false;
              disclosure.current.querySelector("summary")?.focus();
            }
          }}>
          <span>{node.name}</span>{node.id === view.selectedId && <Check size={15} aria-hidden />}
        </button>
      ) : <span className="cl-branch-parent">{node.name}</span>}
      {node.children.length > 0 && list(node.children)}
    </li>
  ))}</ul>;

  return <section className="cl-branches" aria-label={t("orgBranches")} data-testid="org-branches">
    {view.roots.length ? (
      <details ref={disclosure} onToggle={e => { if (e.currentTarget.open) onOpen?.(); }}>
        <summary title={current} aria-label={`${t("orgBranches")} · ${current}`}>
          <MapPin size={16} aria-hidden />
          <span className="cl-branch-context"><small>{t("currentBranch")}</small><strong>{current}</strong></span>
          <ChevronDown className="cl-branch-chevron" size={14} aria-hidden />
        </summary>
        <div className="cl-branch-tree">{list(view.roots)}
          {view.selection === "saved" && <button type="button" onClick={() => view.select(null)}>{t("clearBranch")}</button>}
        </div>
      </details>
    ) : <p className="cl-branch-empty"><MapPin size={15} aria-hidden />{current}</p>}
    {view.switching && <p role="status">{t("switchingBranch")}</p>}
    {view.error && <p role="alert">{view.error}</p>}
    {view.selection === "revoked" && <p role="status">{t("revokedBranch")}</p>}
  </section>;
}
