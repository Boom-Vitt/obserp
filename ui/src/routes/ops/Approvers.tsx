import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useAuthSession } from "../../components/AuthGate";
import { fetchJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";

interface Person {
  id: string; name: string; branch: string | null; approver_id: string | null; approver_name: string | null;
  /** The viewer, whose approver somebody else sets; ask names who can. */
  own?: boolean; ask?: string[];
}
/** people are of the counted branches only; elsewhere names the colleagues who are not, with their branch. */
interface ApproverList { people: Person[]; approvers: { id: string; name: string }[]; every_branch?: boolean; branches?: string[]; elsewhere?: { name: string; branch: string | null }[] }

const ENDPOINT = "/api/v2/ops/hr/approvers";
const load = async (init: RequestInit) => {
  const list = await fetchJSON<ApproverList>(ENDPOINT, init);
  if (!Array.isArray(list?.people) || !Array.isArray(list.approvers)) throw new Error("Invalid approver list");
  return list;
};

/** Who approves each person's expenses, leave and overtime. The server lists people without an approver first. */
export default function Approvers({ settingsKey }: { settingsKey: string[] }) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const { ready, session } = useAuthSession();
  const queryClient = useQueryClient();
  const ids = useId();
  const [linked] = useState(() => window.location.hash === "#approvers"); // opened from "no approver is set"
  const [find, setFind] = useState("");
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [approverId, setApproverId] = useState("");
  const query = useQuery({
    queryKey: [...settingsKey, "approvers"], queryFn: ({ signal }) => load({ signal }),
    enabled: ready, retry: false, networkMode: "always", staleTime: 0, gcTime: 0,
  });
  const save = useMutation({
    mutationFn: (change: { people: Person[]; approver: { id: string; name: string } }) =>
      load({ method: "POST", body: JSON.stringify({ employee_ids: change.people.map((p) => p.id), approver_id: change.approver.id }) }),
    onSuccess: () => {
      setChosen(new Set());
      // Assigning an approver also changes who can receive leave days.
      return queryClient.resetQueries({ queryKey: settingsKey });
    },
  });

  const snapshot = ready && query.isSuccess ? query.data : undefined;
  const list = query.isFetching ? undefined : snapshot;
  const [previous, setPrevious] = useState(snapshot);
  if (previous !== snapshot) {
    setPrevious(snapshot);
    setChosen(new Set());
    setApproverId("");
  }
  const people = list?.people ?? [];
  const missing = people.filter((p) => !p.approver_id);
  const needle = find.trim().toLowerCase();
  const shown = needle ? people.filter((p) => `${p.name} ${p.approver_name ?? ""}`.toLowerCase().includes(needle)) : people;
  const partly = list?.every_branch === false;
  const elsewhere = needle ? (list?.elsewhere ?? []).filter((p) => p.name.toLowerCase().includes(needle)) : [];
  const shownMissing = shown.filter((p) => !p.approver_id && !p.own);
  const selected = people.filter((p) => chosen.has(p.id) && !p.own);
  const approvers = list?.approvers.filter((a) => !chosen.has(a.id)) ?? []; // nobody approves for themselves
  const approver = approvers.find((a) => a.id === approverId);
  const choose = (list: Person[], on: boolean) => {
    save.reset();
    setChosen((prior) => {
      const next = new Set(prior);
      for (const p of list) if (on) next.add(p.id); else next.delete(p.id);
      return next;
    });
  };
  const failed = (save.error as { code?: unknown } | null)?.code;

  return (
    <details id="approvers" className="cl-card mt-3" open={linked}>
      <summary className="cursor-pointer py-3 font-semibold">
        {tx("ใครอนุมัติให้ใคร", "Who approves for whom")}
        {query.isError && <span role="alert"> · {tx("โหลดรายชื่อไม่ได้", "Could not load the list.")}</span>}
        {list && people.length > 0 && <>{" "}<span className="cl-badge tabular-nums">{missing.length
          ? tx(`ยังไม่มีผู้อนุมัติ ${missing.length} คน`, `${missing.length} without an approver`)
          : partly ? tx("ครบทุกคนในสาขาที่คุณดูแล", "Everyone in your branches has an approver")
          : tx("มีผู้อนุมัติครบทุกคน", "Everyone has an approver")}</span></>}
      </summary>
      <div className="grid gap-3">
        <p className="cl-page-sub m-0!">{tx(
          "ผู้อนุมัติจะได้รับใบเบิก คำขอลา และคำขอล่วงเวลาของคนนั้น ปีใหม่ใช้ผู้อนุมัติคนเดิมต่อ และวันลาไม่เปลี่ยน",
          "An approver receives that person's expenses, leave and overtime requests. The same approver continues in a new year. Leave days do not change.")}</p>
        {partly && <p className="m-0"><strong>{tx("นับเฉพาะสาขาที่คุณดูแล", "Only the branches you look after are counted")}:</strong> {list.branches?.join(", ") || tx("ยังไม่มีสาขา", "none")}</p>}
        {!ready || query.isPending || query.isFetching ? <p role="status">{tx("กำลังโหลด…", "Loading…")}</p>
          : !list ? (
            <button type="button" className="cl-btn" onClick={() => void query.refetch()}>{tx("ลองใหม่", "Try again")}</button>
          ) : !people.length ? <p role="status">{tx("ยังไม่มีพนักงานที่มีบัญชีผู้ใช้ในสาขาที่คุณดูแล", "No staff with an account in the branches you look after.")}</p>
          : <>
            <div className="grid gap-1">
              <label htmlFor={`${ids}-find`} className="cl-auth-label">{tx("ค้นหาชื่อ", "Search names")}</label>
              <input id={`${ids}-find`} type="search" className="cl-input min-h-11 w-full min-w-0! text-base" autoComplete="off" value={find} onChange={(e) => setFind(e.target.value)} />
            </div>
            {shownMissing.length > 0 && (
              <button type="button" className="cl-btn min-h-11 justify-self-start" onClick={() => choose(shownMissing, true)}>
                {tx(`เลือกคนที่ยังไม่มีผู้อนุมัติ (${shownMissing.length})`, `Select those without an approver (${shownMissing.length})`)}
              </button>
            )}
            <ul className="m-0 max-h-[50dvh] list-none overflow-y-auto p-0" aria-label={tx("พนักงาน", "Staff")}>
              {shown.map((p) => (
                <li key={p.id} className="border-t border-[var(--border)]">
                  <label className="flex min-h-11 items-center gap-3 py-2">
                    <input type="checkbox" className="size-5 shrink-0" checked={chosen.has(p.id) && !p.own} disabled={p.own} onChange={(e) => choose([p], e.target.checked)} />
                    <span className="min-w-0 [overflow-wrap:anywhere]">
                      <strong>{p.name}</strong>{p.branch && <span className="text-[var(--muted-ink)]"> · {p.branch}</span>}<br />
                      {p.approver_id ? <>{tx("ผู้อนุมัติ", "Approver")}: {p.approver_name}</>
                        : <span className="font-semibold text-[var(--warn)]">{tx("ยังไม่มีผู้อนุมัติ", "No approver")}</span>}
                      {p.own && <><br />{p.ask?.length
                        ? tx(`ตั้งผู้อนุมัติของตัวเองไม่ได้ ให้ ${p.ask.join(" หรือ ")} ตั้งให้`, `You cannot set your own approver. Ask ${p.ask.join(" or ")}.`)
                        : tx("ตั้งผู้อนุมัติของตัวเองไม่ได้ ให้ฝ่ายบุคคลหรือผู้ดูแลระบบคนอื่นตั้งให้", "You cannot set your own approver. Ask someone else in HR or an admin.")}</>}
                    </span>
                  </label>
                </li>
              ))}
              {elsewhere.map((p, i) => (
                <li key={i} role="status" className="border-t border-[var(--border)] py-2"><strong>{p.name}</strong><br />{p.branch
                  ? tx(`อยู่${p.branch} ซึ่งคุณไม่ได้ดูแล ให้ฝ่ายบุคคลที่ดูแลสาขานั้นหรือเจ้าของตั้งผู้อนุมัติให้`, `Works at ${p.branch}, which you do not look after. HR for that branch, or the owner, can set the approver.`)
                  : tx("บัญชียังไม่ผูกกับสาขา ให้เจ้าของหรือผู้ดูแลระบบตั้งผู้อนุมัติให้", "The account is not linked to a branch. Ask an owner or admin to set the approver.")}</li>
              ))}
              {!shown.length && !elsewhere.length && <li role="status">{tx("ไม่พบชื่อนี้", "No matching name.")}</li>}
            </ul>
            <form className="grid gap-2" onSubmit={(e) => {
              e.preventDefault();
              if (approver && selected.length && !save.isPending) save.mutate({ people: selected, approver });
            }}>
              <label htmlFor={`${ids}-approver`} className="cl-auth-label">{tx("ให้คนนี้เป็นผู้อนุมัติ", "Make this person the approver")}</label>
              <select id={`${ids}-approver`} className="cl-select min-h-11 w-full" value={approver?.id ?? ""} onChange={(e) => { save.reset(); setApproverId(e.target.value); }}>
                <option value="">{tx("เลือกผู้อนุมัติ", "Choose an approver")}</option>
                {approvers.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
              </select>
              <button type="submit" className="cl-btn cl-btn-primary min-h-[52px]! w-full! justify-center!" disabled={!approver || !selected.length || save.isPending}>
                {save.isPending ? tx("กำลังบันทึก…", "Saving…")
                  : selected.length ? tx(`บันทึกให้ ${selected.length} คน`, `Save for ${selected.length} ${selected.length === 1 ? "person" : "people"}`)
                  : tx("เลือกพนักงานก่อน", "Select staff first")}
              </button>
            </form>
            {save.isSuccess && <p role="status" className="m-0">{tx(
              `ตั้ง ${save.variables.approver.name} เป็นผู้อนุมัติให้ ${save.variables.people.length} คนแล้ว`,
              `${save.variables.approver.name} now approves for ${save.variables.people.length} ${save.variables.people.length === 1 ? "person" : "people"}.`)}</p>}
            {save.isError && <p role="alert" className="cl-auth-alert m-0">{
              failed === "approver_unavailable" ? tx("คนนี้อนุมัติไม่ได้แล้ว เลือกคนอื่น", "This person can no longer approve. Choose someone else.")
              : failed === "own_approver" ? tx("ตั้งผู้อนุมัติของตัวเองไม่ได้ ยังไม่มีการบันทึก", "You cannot set your own approver. Nothing was saved.")
              : failed === "forbidden" ? tx("คุณตั้งผู้อนุมัติให้บางคนที่เลือกไม่ได้ ยังไม่มีการบันทึก", "You cannot set the approver for someone you selected. Nothing was saved.")
              : tx("ยังไม่ได้รับการยืนยันการบันทึก ลองอีกครั้ง", "The change was not confirmed. Try again.")}</p>}
          </>}
        {list && !list.elsewhere && session?.role !== "owner" && session?.role !== "admin" && <p className="cl-page-sub m-0!">{tx(
          "ไม่พบชื่อที่ต้องการ: คนนั้นอาจอยู่สาขาอื่น หรือบัญชียังไม่ผูกกับข้อมูลพนักงาน ให้เจ้าของหรือผู้ดูแลระบบตั้งให้",
          "Someone missing? They may work at another branch, or their account is not linked to an employee record. Ask an owner or admin to set it.")}</p>}
      </div>
    </details>
  );
}
