import { useEffect, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { fetchJSON, HttpError } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { PlanDiagram } from "./PlanDiagram";
import "./planner.css";

const endpoint = "/api/v2/ops/plans";
type Scope = {
  site: string;
  team: string;
  site_name: string;
  team_name: string;
  can_create: boolean;
  can_edit: boolean;
};
export type Person = { person: string; manager: string | null; name: string; site: string; team: string };
export type Step = { id: string; title: string; person: string; team: string };
export type Edge = { from: string; to: string };
type Plan = {
  id?: string;
  revision: number;
  title: string;
  site: string;
  team: string;
  shared: boolean;
  steps: Step[];
  edges: Edge[];
};
type Directory = {
  self: string;
  scopes: Scope[];
  people: Person[];
  plans: { id: string; title: string }[];
};
const fresh = (scope?: Scope): Plan => ({
  title: "",
  revision: 0,
  site: scope?.site ?? "",
  team: scope?.team ?? "",
  shared: true,
  steps: [],
  edges: [],
});
const scopeKey = (site: string, team: string) => site + "/" + team;
function message(err: unknown) {
  if (err instanceof HttpError && err.status === 409)
    return "แผนมีรุ่นใหม่แล้ว กรุณาเปิดแผนที่บันทึกอีกครั้ง";
  if (err instanceof HttpError && err.status === 403)
    return "บัญชีนี้ไม่มีสิทธิ์เข้าถึงแผนหรือการมอบหมายนี้";
  return "ดำเนินการไม่สำเร็จ กรุณาตรวจการเชื่อมต่อและลองอีกครั้ง";
}

export default function PlannerPage() {
  const { session } = useAuthSession();
  const key = [session?.org_id, session?.user_id, session?.session_id, ...(session?.operating_site ? [encodeURIComponent(session.operating_site)] : [])].join("/");
  const directory = useQuery({
    queryKey: ["planner", key],
    queryFn: () => fetchJSON<Directory>(endpoint),
    retry: false,
  });
  return (
    <main className="pl-workspace" lang="th">
      <h1>แผนงานผู้บริหาร</h1>
      {directory.isError ? (
        <p role="alert">{message(directory.error)}</p>
      ) : !directory.data ? (
        <p role="status">กำลังโหลดแผนงาน…</p>
      ) : (
        <Editor
          key={key}
          directory={directory.data}
          storageKey={"planner/" + key}
          refresh={() => void directory.refetch()}
        />
      )}
    </main>
  );
}

function Editor({
  directory,
  storageKey,
  refresh,
}: {
  directory: Directory;
  storageKey: string;
  refresh: () => void;
}) {
  const { scopes, people, plans } = directory;
  const [plan, setPlan] = useState<Plan>(() => fresh(scopes.find((s) => s.can_create) ?? scopes[0]));
  const [view, setView] = useState<"steps" | "org">("steps");
  const [selected, select] = useState("");
  const [target, setTarget] = useState("");
  const [history, setHistory] = useState<Plan[]>([]);
  const dirty = history.length > 0;
  const [busy, setBusy] = useState(true);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [archiving, setArchiving] = useState(false);
  const canArchive = useAccess().can("planner", "delete");
  useEffect(() => {
    const controller = new AbortController();
    const id = sessionStorage.getItem(storageKey);
    if (!id) {
      setBusy(false);
      return;
    }
    fetchJSON<Plan>(endpoint + "?id=" + encodeURIComponent(id), { signal: controller.signal })
      .then((p) => {
        setPlan(p);
        select(p.steps[0]?.id ?? "");
      })
      .catch((e) => {
        if (!controller.signal.aborted) setError(message(e));
      })
      .finally(() => {
        if (!controller.signal.aborted) setBusy(false);
      });
    return () => controller.abort();
  }, [storageKey]);

  const scope = scopes.find((s) => s.site === plan.site && s.team === plan.team);
  const writable = (s: Scope) => (plan.id ? s.can_edit : s.can_create);
  const teams = scopes.filter((s) => s.site === plan.site);
  const canWriteTeam = (team: string) => teams.some((s) => s.team === team && writable(s));
  const editable =
    !!scope &&
    writable(scope) &&
    plan.steps.every((n) => canWriteTeam(n.team));
  const sitePeople = people.filter((p) => p.site === plan.site);
  const assignable = sitePeople.filter((p) => canWriteTeam(p.team));
  const complete =
    plan.title.trim() && plan.steps.length && plan.steps.every(
      (s) => s.title.trim() && assignable.some((p) => p.team === s.team && p.person === s.person),
    );
  const step = plan.steps.find((s) => s.id === selected);
  const stepIndex = plan.steps.findIndex((s) => s.id === selected);
  const candidates = plan.steps
    .slice(stepIndex + 1)
    .filter((n) => !plan.edges.some((e) => e.from === selected && e.to === n.id));
  const personName = (n: Step) =>
    people.find((p) => p.site === plan.site && p.team === n.team && p.person === n.person)?.name ??
    "ไม่มีตำแหน่งที่ใช้งาน";
  const teamName = (code: string) => teams.find((s) => s.team === code)?.team_name ?? code;
  function change(next: Plan) {
    if (busy || !editable) return;
    setPlan(next);
    setHistory([...history, plan]);
    setNotice("");
    setError("");
  }
  function updateStep(patch: Partial<Step>) {
    change({ ...plan, steps: plan.steps.map((s) => (s.id === selected ? { ...s, ...patch } : s)) });
  }
  function choose(id: string) {
    select(id);
    setTarget("");
  }
  function undo() {
    const previous = history.at(-1);
    if (busy || !editable || !previous) return;
    setPlan(previous);
    setHistory(history.slice(0, -1));
    choose(previous.steps.some((s) => s.id === selected) ? selected : previous.steps[0]?.id ?? "");
    setError("");
  }
  function connect(from: string, to: string) {
    if (busy || !editable) return;
    const start = plan.steps.findIndex((s) => s.id === from);
    const end = plan.steps.findIndex((s) => s.id === to);
    // The server requires all edges to follow the stored step order.
    if (start < 0 || end <= start) {
      setError("เชื่อมได้เฉพาะขั้นตอนที่อยู่ถัดไป");
      return;
    }
    if (plan.edges.some((e) => e.from === from && e.to === to)) {
      setError("สองขั้นตอนนี้เชื่อมกันแล้ว");
      return;
    }
    if (plan.edges.length >= 320) {
      setError("เชื่อมได้สูงสุด 320 เส้น");
      return;
    }
    change({ ...plan, edges: [...plan.edges, { from, to }] });
    choose(from);
  }
  function move(from: string, index: number) {
    if (busy || !editable) return;
    const current = plan.steps.findIndex((s) => s.id === from);
    if (current < 0 || current === index || index < 0 || index >= plan.steps.length) return;
    const steps = plan.steps.slice();
    const [moved] = steps.splice(current, 1);
    steps.splice(index, 0, moved);
    const order = new Map(steps.map((s, i) => [s.id, i]));
    if (plan.edges.some((e) => order.get(e.from)! >= order.get(e.to)!)) {
      setError("ลำดับต้องอยู่หลังขั้นตอนที่เชื่อมเข้ามา");
      return;
    }
    change({ ...plan, steps });
    choose(from);
  }
  function assign(id: string, person: string, team: string) {
    if (busy || !editable) return;
    const current = plan.steps.find((s) => s.id === id);
    if (!current || (current.person === person && current.team === team)) return;
    if (!assignable.some((p) => p.person === person && p.team === team)) {
      setError("เลือกผู้รับผิดชอบในสาขาและทีมที่แก้ไขได้");
      return;
    }
    change({ ...plan, steps: plan.steps.map((s) => (s.id === id ? { ...s, person, team } : s)) });
    choose(id);
  }
  async function open(id: string) {
    if (dirty && !window.confirm("ละทิ้งการแก้ไขที่ยังไม่บันทึกหรือไม่")) return;
    setBusy(true);
    setError("");
    setArchiving(false);
    try {
      const p = id
        ? await fetchJSON<Plan>(endpoint + "?id=" + encodeURIComponent(id))
        : fresh(scopes.find((s) => s.can_create) ?? scopes[0]);
      setPlan(p);
      choose(p.steps[0]?.id ?? "");
      setHistory([]);
      setNotice("");
      if (id) sessionStorage.setItem(storageKey, id);
      else sessionStorage.removeItem(storageKey);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function save() {
    if (busy || !editable || !dirty || !complete) return;
    setBusy(true);
    setError("");
    try {
      const { title, site, team, shared, steps, edges, revision } = plan;
      const p = await fetchJSON<Plan>(endpoint + (plan.id ? "?id=" + plan.id : ""), {
        method: plan.id ? "PUT" : "POST",
        body: JSON.stringify({ title, site, team, shared, steps, edges, revision }),
      });
      setPlan(p);
      sessionStorage.setItem(storageKey, p.id!);
      setHistory([]);
      setNotice("บันทึกแล้ว · รุ่น " + p.revision);
      refresh();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  // Owners and admins archive a saved plan: it leaves the list and can no longer be opened or saved.
  async function archive() {
    if (busy || !canArchive || !plan.id || !archiving) return;
    setBusy(true);
    setError("");
    try {
      await fetchJSON(endpoint + "/archive", { method: "POST", body: JSON.stringify({ id: plan.id }) });
      const p = fresh(scopes.find((s) => s.can_create) ?? scopes[0]);
      setPlan(p);
      choose(p.steps[0]?.id ?? "");
      setHistory([]);
      setArchiving(false);
      setNotice("เก็บแผนเข้าคลังแล้ว");
      sessionStorage.removeItem(storageKey);
      refresh();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <fieldset disabled={busy} className="pl-controls">
        <label>
          แผนที่บันทึก
          <select value={plan.id ?? ""} onChange={(e) => void open(e.target.value)}>
            <option value="">แผนใหม่</option>
            {plans.map((p) => (
              <option key={p.id} value={p.id}>
                {p.title}
              </option>
            ))}
          </select>
        </label>
        {plan.id && (
          <button type="button" onClick={() => void open(plan.id!)}>
            เปิดรุ่นที่บันทึก
          </button>
        )}
        <button type="button" disabled={!editable || !dirty || !complete} onClick={save}>
          บันทึกแผน
        </button>
        {editable && dirty && (
          <button type="button" onClick={undo}>ย้อนการแก้ไข</button>
        )}
        {plan.id && canArchive && (archiving ? (
          <span role="group" aria-label="ยืนยันการเก็บแผนเข้าคลัง">
            เก็บแผนนี้เข้าคลัง? แผนจะหายจากรายการและเปิดหรือแก้ไขอีกไม่ได้{" "}
            <button type="button" autoFocus onClick={() => void archive()}>
              ยืนยันเก็บเข้าคลัง
            </button>{" "}
            <button type="button" onClick={() => setArchiving(false)}>
              ยกเลิก
            </button>
          </span>
        ) : (
          <button type="button" onClick={() => setArchiving(true)}>
            เก็บแผนเข้าคลัง
          </button>
        ))}
        <span role="status">
          {busy
            ? "กำลังโหลด…"
            : dirty
              ? "ยังไม่บันทึก"
              : notice || (plan.id ? "รุ่น " + plan.revision : "")}
        </span>
      </fieldset>
      {error && <p role="alert">{error}</p>}
      {!scopes.length && <p>บัญชีนี้ยังไม่มีขอบเขตสาขาและทีมที่ได้รับอนุมัติ</p>}
      <div className="pl-sheet">
        <fieldset disabled={busy} className="pl-meta">
          <label>
            ชื่อแผน
            <input
              value={plan.title}
              maxLength={120}
              readOnly={!editable}
              placeholder="ระบุชื่อแผนงาน"
              onChange={(e) => change({ ...plan, title: e.target.value })}
            />
          </label>
          <label>
            สาขาและทีมเจ้าของแผน
            <select
              value={scopeKey(plan.site, plan.team)}
              disabled={!editable || !!plan.id || plan.steps.length > 0}
              onChange={(e) => {
                const s = scopes.find((s) => scopeKey(s.site, s.team) === e.target.value);
                if (s?.can_create) change({ ...plan, site: s.site, team: s.team });
              }}
            >
              {scopes.filter((s) => s === scope || s.can_create).map((s) => (
                <option key={scopeKey(s.site, s.team)} value={scopeKey(s.site, s.team)}>
                  {s.site_name} · {s.team_name}
                </option>
              ))}
            </select>
          </label>
          <label>
            การมองเห็น
            <select
              disabled={!editable || !!plan.id}
              value={plan.shared ? "team" : "self"}
              onChange={(e) => change({ ...plan, shared: e.target.value === "team" })}
            >
              <option value="team">ทีมที่มีสิทธิ์</option>
              <option value="self">เฉพาะตัวเอง</option>
            </select>
          </label>
        </fieldset>
        <nav aria-label="มุมมองแผน" className="pl-tabs">
          <button aria-pressed={view === "steps"} onClick={() => setView("steps")}>
            ขั้นตอนงาน
          </button>
          <button aria-pressed={view === "org"} onClick={() => setView("org")}>
            ผังองค์กร
          </button>
        </nav>
        {!editable && <p className="pl-note">อ่านอย่างเดียว</p>}
        {view === "steps" ? (
          <div className="pl-body">
            <PlanDiagram
              key={plan.id ?? "draft"}
              steps={plan.steps}
              edges={plan.edges}
              people={assignable}
              selected={selected}
              editable={editable}
              busy={busy}
              personName={personName}
              teamName={teamName}
              onSelect={choose}
              onConnect={connect}
              onMove={move}
              onAssign={assign}
            >
              {editable && (
                <button
                  disabled={busy || plan.steps.length >= 80}
                  onClick={() => {
                    const id = crypto.randomUUID();
                    const p =
                      sitePeople.find((p) => p.team === plan.team && p.person === directory.self) ??
                      sitePeople.find((p) => p.team === plan.team);
                    change({
                      ...plan,
                      steps: [
                        ...plan.steps,
                        {
                          id,
                          title: "ขั้นตอนที่ " + (plan.steps.length + 1),
                          person: p?.person ?? "",
                          team: plan.team,
                        },
                      ],
                    });
                    choose(id);
                  }}
                >
                  + เพิ่มขั้นตอน
                </button>
              )}
            </PlanDiagram>
            <section className="pl-detail">
              <h2>รายละเอียดขั้นตอน</h2>
              {step ? (
                <fieldset disabled={!editable || busy}>
                  <label>
                    ชื่อขั้นตอน
                    <input
                      maxLength={120}
                      value={step.title}
                      onChange={(e) => updateStep({ title: e.target.value })}
                    />
                  </label>
                  <label>
                    ทีมที่รับผิดชอบ
                    <select
                      value={step.team}
                      onChange={(e) => {
                        const team = e.target.value;
                        if (canWriteTeam(team)) {
                          updateStep({ team, person: assignable.find((p) => p.team === team)?.person ?? "" });
                        }
                      }}
                    >
                      {teams
                        .filter((s) => !editable || writable(s))
                        .map((s) => (
                          <option key={s.team} value={s.team}>
                            {s.team_name}
                          </option>
                        ))}
                    </select>
                  </label>
                  <label>
                    ผู้รับผิดชอบ
                    <select value={step.person} onChange={(e) => {
                      if (e.target.value) assign(selected, e.target.value, step.team);
                      else updateStep({ person: "" });
                    }}>
                      <option value="">เลือกบุคคล</option>
                      {sitePeople
                        .filter((p) => p.team === step.team)
                        .map((p) => (
                          <option key={p.person} value={p.person}>
                            {p.name}
                          </option>
                        ))}
                    </select>
                  </label>
                  {editable && (
                    <>
                      <label>
                        เชื่อมไปยังขั้นตอน
                        <select value={target} onChange={(e) => setTarget(e.target.value)}>
                          <option value="">เลือกขั้นตอนถัดไป</option>
                          {candidates.map((s) => (
                            <option key={s.id} value={s.id}>
                              {s.title}
                            </option>
                          ))}
                        </select>
                      </label>
                      <button
                        disabled={!candidates.some((n) => n.id === target)}
                        onClick={() => connect(selected, target)}
                      >
                        เชื่อมขั้นตอน
                      </button>
                      <div className="plan-move" role="group" aria-label="ลำดับขั้นตอน">
                        <button type="button" disabled={stepIndex === 0} onClick={() => move(selected, stepIndex - 1)}>
                          เลื่อนขึ้น
                        </button>
                        <button type="button" disabled={stepIndex === plan.steps.length - 1} onClick={() => move(selected, stepIndex + 1)}>
                          เลื่อนลง
                        </button>
                      </div>
                      {plan.edges
                        .filter((e) => e.from === selected)
                        .map((edge) => (
                          <button
                            key={edge.to}
                            onClick={() => change({ ...plan, edges: plan.edges.filter((e) => e !== edge) })}
                          >
                            ยกเลิกเส้นไป {plan.steps.find((n) => n.id === edge.to)?.title}
                          </button>
                        ))}
                      <button
                        onClick={() => {
                          const steps = plan.steps.filter((n) => n.id !== selected);
                          change({
                            ...plan,
                            steps,
                            edges: plan.edges.filter((e) => e.from !== selected && e.to !== selected),
                          });
                          choose(steps[0]?.id ?? "");
                        }}
                      >
                        ลบขั้นตอน
                      </button>
                    </>
                  )}
                </fieldset>
              ) : (
                <p>เพิ่มหรือเลือกขั้นตอนเพื่อระบุทีมและผู้รับผิดชอบ</p>
              )}
            </section>
          </div>
        ) : (
          <OrgChart site={scope?.site_name} teams={teams} people={sitePeople} steps={plan.steps} />
        )}
      </div>
    </>
  );
}

function OrgChart({
  site,
  teams,
  people,
  steps,
}: {
  site?: string;
  teams: Scope[];
  people: Person[];
  steps: Step[];
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const seats = new Map(people.map((p) => [p.person, p]));
  const reports = new Map<string | null, Person[]>();
  for (const seat of seats.values()) {
    const manager = seat.manager && seats.has(seat.manager) ? seat.manager : null;
    const siblings = reports.get(manager) ?? [];
    siblings.push(seat);
    reports.set(manager, siblings);
  }
  // org_positions enforces acyclic reporting lines and one occupied seat per member.
  function branch(manager: string | null): ReactNode {
    const children = reports.get(manager);
    return (
      children && (
        <ul role="list">
          {children.map((p) => (
            <li key={p.person}>
              <div className="pl-seat">
                <strong>{p.name}</strong>
                <span>
                  {people
                    .filter((row) => row.person === p.person)
                    .map((row) => teams.find((t) => t.team === row.team)?.team_name)
                    .join(" · ")}
                </span>
                {manager ? (
                  <small className="pl-manager">{th ? "รายงานต่อ" : "Reports to"} {seats.get(manager)?.name}</small>
                ) : p.manager && (
                  <small>{th ? "ไม่พบผู้บังคับบัญชาในรายชื่อสาขานี้" : "Manager not listed at this site"}</small>
                )}
                {steps
                  .filter((s) => s.person === p.person)
                  .map((s) => (
                    <small key={s.id}>{th ? "รับผิดชอบ" : "Assigned step"} · {s.title}</small>
                  ))}
              </div>
              {branch(p.person)}
            </li>
          ))}
        </ul>
      )
    );
  }
  return (
    <section className="pl-org" lang={locale}>
      <h2>{th ? "สายบังคับบัญชา" : "Reporting lines"}{site && ` · ${site}`}</h2>
      {branch(null)}
      <table>
        <caption>{th ? "ขอบเขตของแต่ละทีม" : "Team scope"}{site && ` · ${site}`}</caption>
        <thead>
          <tr>
            <th scope="col">{th ? "ทีม" : "Team"}</th>
            <th scope="col">{th ? "การแก้ไขแผนที่บันทึกแล้ว" : "Saved plan editing"}</th>
          </tr>
        </thead>
        <tbody>
          {teams.map((s) => (
            <tr key={s.team}>
              <th scope="row">{s.team_name}</th>
              <td>{s.can_edit ? (th ? "แก้ไข" : "Edit") : (th ? "อ่านอย่างเดียว" : "Read only")}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p>{th
        ? "การแก้ไขแผนที่บันทึกแล้วในสาขานี้ขึ้นกับทีมเจ้าของแผนและทีมของทุกขั้นตอน การสร้างแผนใช้สิทธิ์แยกกัน"
        : "Editing a saved plan at this site depends on the owning team and every step’s team. Creating a plan is separate."}</p>
    </section>
  );
}
