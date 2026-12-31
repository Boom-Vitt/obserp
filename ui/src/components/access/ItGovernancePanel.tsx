import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ShieldCheck } from "lucide-react";
import { fetchItAudit, fetchItPolicy, IT_POLICY_KEYS, patchItPolicy, type ItPolicy } from "../../lib/accountsApi";
import { roleTag } from "../../lib/access-roles";

const policyKey = ["workspace", "acl", "it-policy"];
const auditKey = ["workspace", "acl", "it-audit"];

const groups = {
  bots: ["งานบอท", "Bot tasks"],
  api: ["API ภายนอก", "External APIs"],
  staff: ["บัญชีและแชตพนักงาน", "Staff accounts and chats"],
};

const labels: Record<keyof ItPolicy, [keyof typeof groups, string, string, string, string]> = {
  it_can_create_bots: ["bots", "IT สร้างบอทได้", "IT can create bots", "สร้างบอทใหม่ให้ทีมได้เอง", "Create new bots for teams"],
  it_can_train_bots: ["bots", "IT ฝึกสอนบอทได้", "IT can train bots", "เพิ่มความรู้และความจำให้บอท", "Add knowledge and memory to bots"],
  it_can_publish_bots_without_owner: ["bots", "IT เผยแพร่บอทได้โดยไม่รอเจ้าของ", "IT can publish bots without the owner", "ปิดไว้ = เจ้าของต้องอนุมัติก่อนเผยแพร่", "Off = the owner approves each publish"],
  it_can_manage_external_apis: ["api", "IT จัดการ API ภายนอกได้", "IT can manage external APIs", "จัดการการเชื่อมต่อกับบริการภายนอก", "Manage connections to external services"],
  it_can_create_staff_accounts: ["staff", "IT สร้างบัญชีพนักงานได้", "IT can create staff accounts", "สร้างบัญชีพนักงานได้ สิทธิ์มอบหมายผู้ช่วยแยกอยู่ที่ทีม AI", "Staff accounts only. The AI team assigns assistants separately."],
  it_can_view_staff_chats_redacted: ["staff", "IT ดูแชตพนักงานแบบปิดข้อมูลส่วนตัวได้", "IT can view redacted staff chats", "ข้อมูลส่วนบุคคลถูกปิดก่อนแสดง", "Personal data is masked first"],
};

export default function ItGovernancePanel({ th }: { th: boolean }) {
  const qc = useQueryClient();
  const policy = useQuery({ queryKey: policyKey, queryFn: fetchItPolicy });
  const audit = useQuery({ queryKey: auditKey, queryFn: fetchItAudit });
  const save = useMutation({
    mutationFn: patchItPolicy,
    onSuccess: (next) => {
      qc.setQueryData(policyKey, next);
      void qc.invalidateQueries({ queryKey: auditKey });
    },
  });
  const current = save.isPending ? { ...policy.data, ...save.variables } : policy.data;

  return (
    <div className="space-y-4">
      <section className="cl-card space-y-2" aria-labelledby="it-policy-title">
        <h3 id="it-policy-title" className="flex items-center gap-2 font-semibold">
          <ShieldCheck size={18} aria-hidden /> {th ? "สิ่งที่ฝ่าย IT ทำได้" : "What IT may do"}
        </h3>
        {policy.isError && <p className="cl-auth-alert" role="alert">{th ? "โหลดนโยบาย IT ไม่ได้" : "Could not load the IT policy"}</p>}
        {save.isError && <p className="cl-auth-alert" role="alert">{th ? "บันทึกไม่สำเร็จ ลองอีกครั้ง" : "Could not save. Try again."}</p>}
        {!current ? (
          !policy.isError && <p role="status">{th ? "กำลังโหลด…" : "Loading…"}</p>
        ) : Object.entries(groups).map(([group, [thTitle, enTitle]]) => (
          <fieldset key={group} className="min-w-0">
            <legend className="pt-2 text-sm font-semibold text-[var(--muted-ink)]">{th ? thTitle : enTitle}</legend>
            <ul>
              {IT_POLICY_KEYS.filter((key) => labels[key][0] === group).map((key) => {
                const [, thLabel, enLabel, thHint, enHint] = labels[key];
                const on = Boolean(current[key]);
                return (
                  <li key={key} className="flex min-h-11 items-center justify-between gap-3 border-b border-[var(--border)] py-2 last:border-b-0">
                    <span className="min-w-0">
                      <span className="block font-medium">{th ? thLabel : enLabel}</span>
                      <span className="block text-sm text-[var(--muted-ink)]">{th ? thHint : enHint}</span>
                    </span>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={on}
                      aria-label={th ? thLabel : enLabel}
                      disabled={save.isPending}
                      className={`relative inline-flex h-11 w-16 shrink-0 items-center rounded-full border-2 px-1 transition-colors ${on ? "border-[var(--ok)] bg-[var(--ok)]" : "border-[var(--muted-ink)] bg-transparent"}`}
                      onClick={() => save.mutate({ [key]: !on } as ItPolicy)}
                    >
                      <span className={`size-7 rounded-full shadow transition-transform ${on ? "translate-x-5 bg-[var(--card)]" : "bg-[var(--muted-ink)]"}`} />
                    </button>
                  </li>
                );
              })}
            </ul>
          </fieldset>
        ))}
      </section>
      <section className="cl-card space-y-2" aria-labelledby="it-audit-title">
        <h3 id="it-audit-title" className="font-semibold">{th ? "บันทึกการทำงานของ IT" : "IT activity log"}</h3>
        {audit.isError ? (
          <p className="cl-auth-alert" role="alert">{th ? "โหลดบันทึกไม่ได้" : "Could not load the log"}</p>
        ) : !audit.data ? (
          <p role="status">{th ? "กำลังโหลด…" : "Loading…"}</p>
        ) : (audit.data.items ?? []).length === 0 ? (
          <p className="text-[var(--muted-ink)]">{th ? "ยังไม่มีกิจกรรม" : "No activity yet"}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[520px] text-left text-sm">
              <thead className="text-[var(--muted-ink)]">
                <tr>
                  <th className="py-2 pr-3 font-medium">{th ? "เวลา" : "When"}</th>
                  <th className="py-2 pr-3 font-medium">{th ? "ผู้ทำ" : "Who"}</th>
                  <th className="py-2 font-medium">{th ? "รายการ" : "What"}</th>
                </tr>
              </thead>
              <tbody>
                {audit.data.items.map((item) => (
                  <tr key={item.id} className="border-t border-[var(--border)] align-top">
                    <td className="whitespace-nowrap py-2 pr-3 tabular-nums">
                      <time dateTime={item.created_at}>{new Date(item.created_at).toLocaleString(th ? "th-TH" : "en-GB")}</time>
                    </td>
                    <td className="py-2 pr-3">
                      <span className="block">{item.actor_name?.trim() || item.actor_user_id?.slice(0, 8) || "-"}</span>
                      <span className="block text-xs text-[var(--muted-ink)]">{roleTag(item.actor_role, th)}</span>
                    </td>
                    <td className="py-2">{item.summary}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
