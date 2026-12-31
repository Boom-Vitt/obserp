import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bot, ChevronRight } from "lucide-react";
import { useState } from "react";
import { useAuthSession } from "../AuthGate";
import { fetchJSON } from "../../lib/api";
import { accountsQueryRoot } from "../../lib/accountsApi";

const path = "/api/v2/workspace/custom-roles/ai-team";
type Change = { action: "team" | "assign" | "profile"; target: string; profile?: string; enabled: boolean };
type Directory = {
  owner: boolean;
  members: { id: string; name: string; eligible: boolean; team: boolean; baseline: boolean; assigned: string[]; fixed: string[] }[];
  profiles: { id: string; name_th: string; name_en: string; approved: boolean; bots: string[]; tools: string[] }[];
};

export function AiTeamPanel({ th }: { th: boolean }) {
  const { session, ready } = useAuthSession();
  const client = useQueryClient();
  const [selected, select] = useState("");
  const queryKey = [...accountsQueryRoot, "ai-team", session?.org_id, session?.user_id, session?.session_id];
  const query = useQuery({
    queryKey, enabled: ready, retry: false, gcTime: 0,
    queryFn: () => fetchJSON<Partial<Directory>>(path),
  });
  const write = useMutation({
    mutationFn: (change: Change) => fetchJSON(path, { method: "POST", body: JSON.stringify(change) }),
    onSettled: () => client.invalidateQueries({ queryKey: accountsQueryRoot }),
  });
  if (query.isError || !query.data?.members || !query.data.profiles) return null;
  const { owner, members, profiles } = query.data;
  const member = members.find(m => m.id === selected);
  const busy = write.isPending || query.isFetching;
  const tx = (thai: string, english: string) => th ? thai : english;
  return (
    <details>
      <summary className="cl-settings-row">
        <Bot size={20} aria-hidden /><span>{tx("ทีม AI และผู้ช่วยเฉพาะทาง", "AI team and specialist assistants")}</span><ChevronRight size={17} aria-hidden />
      </summary>
      <div className="cl-settings-body space-y-3">
        <p>{tx("ทีม AI มอบหมายผู้ช่วยและเครื่องมือเสริมได้ตามชุดที่เจ้าของอนุมัติ สิทธิ์ใช้งานจริงขึ้นกับบัญชีและบอทแต่ละตัว",
          "AI team members can assign approved profiles. Account and bot permissions still limit which tools work.")}</p>
        {owner && <>
          <p>{tx("สร้างบทบาทเฉพาะบอทพร้อมผู้ช่วยในหน้าสิทธิ์เข้าถึง และกำหนดบทบาทพื้นฐานให้ผู้รับก่อน เลือกสมาชิกทีม AI ที่เปิดตั้งค่า AI จากเมนูบัญชีได้",
            "In Access, create bot-only roles with named assistants and give recipients a baseline custom role. Choose team members who can open AI settings from their account menu.")}</p>
          <fieldset className="space-y-2" disabled={busy}>
            <legend className="font-semibold">{tx("ชุดที่อนุมัติให้มอบหมาย", "Approved profiles")}</legend>
            {profiles.map(p => <label key={p.id} className="flex min-h-11 items-center gap-3">
              <input type="checkbox" checked={p.approved} onChange={() => write.mutate({ action: "profile", target: p.id, enabled: !p.approved })} />
              <span className="break-words min-w-0">{tx(p.name_th, p.name_en)} · {[...p.bots, ...p.tools].join(", ")}</span>
            </label>)}
            <small>{tx("การยกเลิกอนุมัติหรือถอดสมาชิกทีมไม่ถอนสิทธิ์ที่มอบไปแล้ว", "Removing approval or a team member keeps existing assignments.")}</small>
          </fieldset>
        </>}
        <label className="grid gap-1">{tx("เลือกสมาชิก", "Select a member")}
          <select className="cl-input min-h-11 w-full" value={member?.id ?? ""} disabled={busy}
            onChange={event => { select(event.target.value); write.reset(); }}>
            <option value="">{tx("เลือกบัญชี", "Choose account")}</option>
            {members.map(m => <option key={m.id} value={m.id}>{m.name} · {m.id.slice(-8)}{m.team ? " · AI" : ""}</option>)}
          </select>
        </label>
        {member && owner && <label className="flex min-h-11 items-center gap-3">
          <input type="checkbox" checked={member.team} disabled={busy || (!member.eligible && !member.team)}
            onChange={() => write.mutate({ action: "team", target: member.id, enabled: !member.team })} />
          {tx("สมาชิกทีม AI มีสิทธิ์มอบหมายให้ผู้อื่น", "AI team member with assignment rights")}
        </label>}
        {member?.eligible && (member.baseline ? <fieldset disabled={busy}>
          <legend className="font-semibold">{tx("ผู้ช่วยและเครื่องมือเสริม", "Specialist assistants and tools")}</legend>
          {profiles.filter(p => p.approved || member.assigned.includes(p.id)).map(p => {
            const fixed = member.fixed.includes(p.id);
            const active = member.assigned.includes(p.id);
            return <label key={p.id} className="flex min-h-11 items-center gap-3">
              <input type="checkbox" checked={active || fixed} disabled={fixed}
                onChange={() => write.mutate({ action: "assign", target: member.id, profile: p.id, enabled: !active })} />
              <span className="break-words min-w-0">{tx(p.name_th, p.name_en)} · {[...p.bots, ...p.tools].join(", ")}
                {fixed && tx(" (สิทธิ์พื้นฐาน)", " (baseline)")}</span>
            </label>;
          })}
        </fieldset> : <p>{tx("ยังไม่มีบทบาทพื้นฐาน", "No baseline custom role yet.")}</p>)}
        {!profiles.length && <p>{tx("ยังไม่มีชุดผู้ช่วย", "No assistant profiles available.")}</p>}
        {write.isError && <p role="alert">{tx("บันทึกไม่ได้ โปรดตรวจสิทธิ์อีกครั้ง", "Could not save. Check current permissions.")}</p>}
        {write.isSuccess && <p role="status">{tx("บันทึกแล้ว", "Saved")}</p>}
      </div>
    </details>
  );
}
