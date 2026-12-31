import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useMemo, useRef, useState, type CSSProperties, type MouseEvent, type PointerEvent, type ReactNode } from "react";
import { useAuthSession } from "../../components/AuthGate";
import { fetchJSON, type ModuleListResponse } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import "./org-diagram.css";

const endpoint = "/api/v2/ops/org-chart";
type Row = Record<string, unknown>;
type Unit = { id: string; name: string; manager: string; headcount: string; parent: string; depth: number; missing: boolean; cycle: boolean };
type Drag = { id: string; pointer: number; x: number; y: number; moved: boolean };
const text = (value: unknown) => (value === null || value === undefined ? "" : String(value));

/** Units in tree order from the returned rows only; a parent outside the rows is flagged, never looked up. */
export function buildUnits(rows: Row[], th: boolean): Unit[] {
  const byId = new Map<string, Row>();
  for (const row of rows) {
    const id = text(row.id);
    if (id && !byId.has(id)) byId.set(id, row);
  }
  const parentOf = (id: string) => text(byId.get(id)?.parent_id);
  const cycle = new Set<string>();
  const walked = new Set<string>();
  for (const start of byId.keys()) {
    const path: string[] = [];
    let id = start;
    while (byId.has(id) && !walked.has(id) && !path.includes(id)) {
      path.push(id);
      id = parentOf(id);
    }
    if (path.includes(id)) for (const member of path.slice(path.indexOf(id))) cycle.add(member);
    for (const member of path) walked.add(member);
  }
  const children = new Map<string, string[]>();
  for (const id of byId.keys()) {
    const parent = parentOf(id);
    if (parent !== id && byId.has(parent)) children.set(parent, [...(children.get(parent) ?? []), id]);
  }
  const units: Unit[] = [];
  const seen = new Set<string>();
  const walk = (root: string) => {
    const stack: [string, number][] = [[root, 0]];
    while (stack.length > 0) {
      const [id, depth] = stack.pop()!;
      if (seen.has(id)) continue;
      seen.add(id);
      const row = byId.get(id)!;
      const parent = parentOf(id);
      units.push({
        id,
        depth,
        name: text((th && row.name_th) || row.name) || (th ? "หน่วยงานไม่มีชื่อ" : "Unnamed unit"),
        manager: text(row.manager_name).trim(),
        headcount: text(row.headcount),
        parent: parent !== id && byId.has(parent) ? parent : "",
        missing: parent !== "" && !byId.has(parent),
        cycle: cycle.has(id),
      });
      const kids = children.get(id) ?? [];
      for (let i = kids.length - 1; i >= 0; i--) stack.push([kids[i], depth + 1]);
    }
  };
  for (const id of byId.keys()) if (!byId.has(parentOf(id))) walk(id);
  // Whatever is left hangs off a loop: enter each loop at its first unit in row order so layout stays finite.
  for (const id of byId.keys()) if (!seen.has(id) && cycle.has(id)) walk(id);
  return units;
}

export default function OrgDiagram() {
  const { locale } = useI18n();
  const th = locale === "th";
  const id = useId();
  const { ready } = useAuthSession();
  // Same key and options as SharedDomainPage, but disabled: this view only reads rows the page already loaded.
  const { data, isSuccess } = useQuery({
    queryKey: ["module", endpoint],
    queryFn: () => fetchJSON<ModuleListResponse | { data?: unknown }>(endpoint),
    enabled: false,
    staleTime: 30_000,
    retry: false,
  });
  // Show rows only while the list shows them: a failed refresh keeps the old data in the cache, but the page
  // replaces the list with an error (SharedDomainPage isLoading / isError), so the diagram must hide them too.
  const shown = ready && isSuccess && data && "items" in data && Array.isArray(data.items) ? data.items : null;
  const units = useMemo(() => buildUnits(shown ?? [], th), [shown, th]);
  const byId = new Map(units.map((unit) => [unit.id, unit]));
  const [history, setHistory] = useState<string[][]>([]);
  const arranged = history.at(-1);
  const placed = new Set(arranged);
  const ids = arranged
    ? [...arranged.filter((unit) => byId.has(unit)), ...units.map((unit) => unit.id).filter((unit) => !placed.has(unit))]
    : units.map((unit) => unit.id);
  const [chosen, setChosen] = useState("");
  const [search, setSearch] = useState("");
  const matchButton = useRef<HTMLButtonElement>(null);
  const [source, setSource] = useState("");
  const [hover, setHover] = useState("");
  const selected = byId.has(chosen) ? chosen : "";
  const moving = byId.has(source) ? source : "";
  const board = useRef<HTMLElement>(null);
  const drag = useRef<Drag | null>(null);
  const suppressClick = useRef(false);

  useEffect(() => () => { drag.current = null; }, []);

  if (units.length === 0) return null;

  // Local arrangement only: no request, no parent change (owner Decision 2 holds reporting-line edits).
  function move(unit: string, index: number) {
    const from = ids.indexOf(unit);
    if (from < 0 || index < 0 || index >= ids.length || from === index) return;
    const next = ids.filter((other) => other !== unit);
    next.splice(index, 0, unit);
    setHistory((past) => [...past, next]);
    setChosen(unit);
  }
  function targetAt(e: PointerEvent<HTMLButtonElement>) {
    const target = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>("[data-org-unit]");
    return target && board.current?.contains(target) ? target : null;
  }
  function start(e: PointerEvent<HTMLButtonElement>, unit: string) {
    if (e.button !== 0 || drag.current) return;
    suppressClick.current = false;
    drag.current = { id: unit, pointer: e.pointerId, x: e.clientX, y: e.clientY, moved: false };
    e.currentTarget.setPointerCapture(e.pointerId);
  }
  function track(e: PointerEvent<HTMLButtonElement>) {
    const active = drag.current;
    if (!active || active.pointer !== e.pointerId) return;
    if (!active.moved && Math.hypot(e.clientX - active.x, e.clientY - active.y) < 6) return;
    active.moved = true;
    setHover(targetAt(e)?.getAttribute("data-org-unit") ?? "");
  }
  function finish(e: PointerEvent<HTMLButtonElement>) {
    const active = drag.current;
    if (!active || active.pointer !== e.pointerId) return;
    drag.current = null;
    setHover("");
    if (!active.moved) return;
    suppressClick.current = true;
    setSource("");
    const to = targetAt(e)?.getAttribute("data-org-unit");
    if (to) move(active.id, ids.indexOf(to));
  }
  function cancel() {
    if (drag.current?.moved) suppressClick.current = true;
    drag.current = null;
    setSource("");
    setHover("");
  }
  function handleClick(e: MouseEvent<HTMLButtonElement>, unit: string) {
    if (suppressClick.current && e.detail > 0) {
      suppressClick.current = false;
      return;
    }
    setChosen(unit);
    setSource(moving === unit ? "" : unit);
  }

  const index = ids.indexOf(selected);
  const nameOf = (unit: string) => byId.get(unit)?.name ?? "";
  const query = search.trim().toLowerCase();
  const matches = query ? ids.filter((unit) => nameOf(unit).toLowerCase().includes(query)) : [];
  const nextMatch = matches[matches.indexOf(selected) + 1] ?? matches[0];
  function jump() {
    if (!nextMatch) return;
    cancel();
    setChosen(nextMatch);
    matchButton.current?.focus();
  }
  const hint = moving
    ? (th ? `เลือกตำแหน่งใหม่ของ ${nameOf(moving)}` : `Choose the new place for ${nameOf(moving)}`)
    : selected
      ? (th ? `เลือก ${nameOf(selected)} แล้ว · ใช้ปุ่มเลื่อนหรือที่จับ ⠿ เพื่อจัดวาง` : `${nameOf(selected)} chosen · use the move buttons or ⠿ to arrange`)
      : (th ? "เลือกหน่วยงาน หรือลากที่จับ ⠿ เพื่อจัดวาง" : "Choose a unit, or drag ⠿ to arrange");

  return (
    <section
      className="cl-card org-diagram"
      aria-labelledby={id + "-title"}
      ref={board}
      onKeyDown={(e) => {
        if (e.key === "Escape" && (moving || drag.current)) {
          e.stopPropagation();
          cancel();
        }
      }}
    >
      <div className="org-diagram-heading">
        <h2 id={id + "-title"}>{th ? "ผังหน่วยงาน" : "Organization diagram"}</h2>
        <p className="org-diagram-note">
          จัดวางบนหน้าจอนี้เท่านั้น ไม่บันทึก · Layout only, not saved
          <br />
          {th ? "การย้ายการ์ดไม่เปลี่ยนสายบังคับบัญชา" : "Reporting lines stay unchanged when you move cards."}
        </p>
      </div>
      <p className="org-diagram-hint" role="status">{hint}</p>
      <div className="org-diagram-search">
        <label htmlFor={id + "-search"}>{th ? "ค้นหาชื่อหน่วยงานในผัง" : "Find a unit in this diagram"}</label>
        <input
          id={id + "-search"}
          type="search"
          className="cl-input"
          value={search}
          aria-describedby={id + "-matches"}
          onChange={(e) => setSearch(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter" || e.nativeEvent.isComposing) return;
            e.preventDefault();
            jump();
          }}
        />
        <button type="button" className="cl-btn" disabled={!nextMatch} onClick={jump}>
          {th ? "ไปยังผลถัดไป" : "Next match"}
        </button>
        <span id={id + "-matches"} role="status">
          {query && (matches.length
            ? (th ? `พบ ${matches.length} หน่วยงาน` : `Matches: ${matches.length}`)
            : (th ? "ไม่พบหน่วยงานในผังนี้" : "No matches in this diagram"))}
        </span>
      </div>
      <div className="org-diagram-tools">
        {selected && (
          <>
            <button type="button" className="cl-btn" disabled={index <= 0} onClick={() => move(selected, index - 1)}>
              {th ? "เลื่อนขึ้น" : "Move up"}
            </button>
            <button type="button" className="cl-btn" disabled={index >= ids.length - 1} onClick={() => move(selected, index + 1)}>
              {th ? "เลื่อนลง" : "Move down"}
            </button>
          </>
        )}
        {moving && <button type="button" className="cl-btn" onClick={cancel}>{th ? "ยกเลิกการย้าย" : "Cancel move"}</button>}
        {history.length > 0 && (
          <button type="button" className="cl-btn" onClick={() => setHistory((past) => past.slice(0, -1))}>
            {th ? "ย้อนการจัดวาง" : "Undo layout"}
          </button>
        )}
      </div>
      <DiagramLinks ids={ids} units={units} selected={moving || selected}>
        {ids.map((unitId) => {
          const unit = byId.get(unitId)!;
          const info = id + "-" + unit.id;
          const headcount = unit.headcount.trim();
          return (
            <li
              key={unit.id}
              className="org-card"
              data-org-unit={unit.id}
              data-depth={unit.depth}
              data-vacant={!unit.manager || undefined}
              data-missing-parent={unit.missing || undefined}
              data-cycle={unit.cycle || undefined}
              data-selected={selected === unit.id || undefined}
              data-over={hover === unit.id || undefined}
              style={{ "--org-depth": Math.min(unit.depth, 4) } as CSSProperties}
            >
              <button
                type="button"
                className="org-node"
                ref={unitId === nextMatch ? matchButton : undefined}
                // A card, not a short label: a long unit name wraps inside it on a narrow phone.
                data-wrap-ok
                aria-label={unit.name}
                aria-describedby={info}
                aria-pressed={selected === unit.id}
                onClick={() => {
                  if (moving && moving !== unit.id) move(moving, ids.indexOf(unit.id));
                  else setChosen(unit.id);
                  setSource("");
                }}
              >
                <strong>{unit.name}</strong>
                <small id={info}>
                  {unit.parent && !unit.cycle && (
                    <strong>{th ? `ขึ้นกับ ${nameOf(unit.parent)}` : `Under ${nameOf(unit.parent)}`}</strong>
                  )}
                  {unit.missing && <span className="org-flag">{th ? "ขึ้นกับหน่วยที่ไม่อยู่ในรายการนี้" : "Under a unit not in this list"}</span>}
                  {unit.cycle && <span className="org-flag">{th ? "ข้อมูลสายงานวนซ้ำ" : "Circular reporting data"}</span>}
                  <span>{th ? `หัวหน้า ${unit.manager || "ไม่ระบุ"}` : `Manager ${unit.manager || "not listed"}`}</span>
                  <span>{th ? `จำนวนคน ${headcount ? headcount + " คน" : "ไม่ระบุ"}` : `Headcount ${headcount || "not listed"}`}</span>
                </small>
              </button>
              <button
                type="button"
                className="org-handle"
                aria-label={(th ? "ย้าย " : "Move ") + unit.name}
                aria-pressed={moving === unit.id}
                title={th ? "ย้าย" : "Move"}
                onPointerDown={(e) => start(e, unit.id)}
                onPointerMove={track}
                onPointerUp={finish}
                onPointerCancel={cancel}
                onLostPointerCapture={() => { if (drag.current) cancel(); }}
                onClick={(e) => handleClick(e, unit.id)}
              >
                ⠿
              </button>
            </li>
          );
        })}
      </DiagramLinks>
    </section>
  );
}

/** One link per unit whose parent is shown, by on-screen index, each in a lane that no overlapping link uses. */
export function linkPairs(ids: string[], units: Unit[], selected: string) {
  const order = new Map(ids.map((unit, index) => [unit, index]));
  const occupied: number[] = [];
  return units.flatMap((unit) => {
    const from = order.get(unit.parent);
    const to = order.get(unit.id);
    if (!unit.parent || from === undefined || to === undefined) return [];
    return [{ from, to, cycle: unit.cycle, active: unit.parent === selected || unit.id === selected }];
  }).sort((a, b) => Math.min(a.from, a.to) - Math.min(b.from, b.to)).map((link) => {
    const top = Math.min(link.from, link.to);
    let lane = occupied.findIndex((end) => end < top);
    if (lane === -1) lane = occupied.length;
    occupied[lane] = Math.max(link.from, link.to);
    return { ...link, lane };
  });
}

// Copied from the T8 PlanDiagram links, with parent-to-child links that may point up after a local move.
function DiagramLinks({ ids, units, selected, children }: {
  ids: string[]; units: Unit[]; selected: string; children: ReactNode;
}) {
  const list = useRef<HTMLOListElement>(null);
  const [height, setHeight] = useState(0);
  const [centers, setCenters] = useState<number[]>([]);
  useEffect(() => {
    const element = list.current;
    if (!element || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const bounds = element.getBoundingClientRect();
      setHeight(bounds.height);
      setCenters(Array.from(element.children, (child) => {
        const card = child.getBoundingClientRect();
        return card.top - bounds.top + card.height / 2;
      }));
    };
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    for (const child of element.children) observer.observe(child);
    measure();
    return () => observer.disconnect();
  }, [ids]);

  const links = linkPairs(ids, units, selected);

  return (
    <div className="org-links" data-linked={links.length > 0 || undefined}>
      <ol role="list" ref={list}>{children}</ol>
      {height > 0 && links.length > 0 && (
        <svg aria-hidden="true" viewBox={`0 0 40 ${height}`} preserveAspectRatio="none">
          {links.sort((a, b) => Number(a.active) - Number(b.active)).map(({ from, to, lane, active, cycle }) => {
            const y1 = centers[from];
            const y2 = centers[to];
            if (y1 === undefined || y2 === undefined) return null;
            const x = 32 - (lane % 7) * 4;
            return (
              <path
                key={from + "/" + to}
                data-active={active || undefined}
                data-cycle={cycle || undefined}
                vectorEffect="non-scaling-stroke"
                d={`M40 ${y1} H${x} V${y2} H39 M34 ${y2 - 4} L39 ${y2} L34 ${y2 + 4}`}
              />
            );
          })}
        </svg>
      )}
    </div>
  );
}
