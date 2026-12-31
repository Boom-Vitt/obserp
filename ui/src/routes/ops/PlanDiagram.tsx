import { useEffect, useId, useRef, useState, type MouseEvent, type PointerEvent, type ReactNode } from "react";
import type { Edge, Person, Step } from "./Planner";
import { useI18n } from "../../lib/i18n";
import "./plan-diagram.css";

type Props = {
  steps: Step[];
  edges: Edge[];
  people: Person[];
  selected: string;
  editable: boolean;
  busy: boolean;
  personName: (step: Step) => string;
  teamName: (team: string) => string;
  onSelect: (id: string) => void;
  onConnect: (from: string, to: string) => void;
  onMove: (id: string, index: number) => void;
  onAssign: (id: string, person: string, team: string) => void;
  children: ReactNode;
};

type Drag = { kind: "link" | "step"; id: string; pointer: number; x: number; y: number; moved: boolean };
const stepTitle = (step: Step) => step.title || "ขั้นตอนใหม่";
const personKey = (p: Person) => p.person + "/" + p.team;

export function PlanDiagram({
  steps, edges, people, selected, editable, busy, personName, teamName,
  onSelect, onConnect, onMove, onAssign, children,
}: Props) {
  const id = useId();
  const board = useRef<HTMLElement>(null);
  const [source, setSource] = useState("");
  const [hover, setHover] = useState("");
  const drag = useRef<Drag | null>(null);
  const suppressClick = useRef(false);
  const canEdit = editable && !busy;
  const linking = canEdit && steps.some((step) => step.id === source) ? source : "";
  const titles = new Map(steps.map((step) => [step.id, stepTitle(step)]));

  useEffect(() => {
    if (!canEdit) {
      drag.current = null;
      setSource("");
      setHover("");
    }
  }, [canEdit]);

  function targetAt(e: PointerEvent<HTMLButtonElement>) {
    const target = document.elementFromPoint(e.clientX, e.clientY)
      ?.closest<HTMLElement>("[data-plan-step], [data-plan-person]");
    return target && board.current?.contains(target) ? target : null;
  }
  function start(e: PointerEvent<HTMLButtonElement>, kind: Drag["kind"], step: string) {
    if (!canEdit || e.button !== 0 || drag.current) return;
    suppressClick.current = false;
    drag.current = { kind, id: step, pointer: e.pointerId, x: e.clientX, y: e.clientY, moved: false };
    e.currentTarget.setPointerCapture(e.pointerId);
  }
  function track(e: PointerEvent<HTMLButtonElement>) {
    const active = drag.current;
    if (!active || active.pointer !== e.pointerId) return;
    if (!active.moved && Math.hypot(e.clientX - active.x, e.clientY - active.y) < 6) return;
    active.moved = true;
    const target = targetAt(e);
    setHover(target?.dataset.planStep ?? (active.kind === "step" ? target?.dataset.planPerson : "") ?? "");
  }
  function finish(e: PointerEvent<HTMLButtonElement>) {
    const active = drag.current;
    if (!active || active.pointer !== e.pointerId) return;
    drag.current = null;
    setHover("");
    if (!canEdit || !active.moved) return;
    suppressClick.current = true;
    setSource("");
    const target = targetAt(e);
    const to = target?.dataset.planStep;
    if (active.kind === "link" && to) {
      onConnect(active.id, to);
    } else if (active.kind === "step" && to) {
      onMove(active.id, steps.findIndex((step) => step.id === to));
    } else if (active.kind === "step" && target?.dataset.planPerson) {
      const person = people.find((p) => personKey(p) === target.dataset.planPerson);
      if (person) onAssign(active.id, person.person, person.team);
    }
  }
  function cancel() {
    if (drag.current?.moved) suppressClick.current = true;
    drag.current = null;
    setSource("");
    setHover("");
  }
  function handleClick(e: MouseEvent<HTMLButtonElement>, kind: Drag["kind"], step: string) {
    if (suppressClick.current && e.detail > 0) {
      suppressClick.current = false;
      return;
    }
    onSelect(step);
    setSource(kind === "link" && linking !== step ? step : "");
  }

  const { locale } = useI18n();
  const th = locale === "th";
  const focus = steps.findIndex((step) => step.id === (linking || selected));
  const { incoming, outgoing } = connections(steps, edges);
  const titleAt = (i: number) => th ? stepTitle(steps[i]) : steps[i].title || "New step";
  const describe = (neighbors: number[]) => neighbors.map((n, index) => (
    <span key={n}>
      {index > 0 && ", "}{n + 1}<span className={neighbors.length > 2 ? "plan-sr" : undefined}>. {titleAt(n)}</span>
    </span>
  ));
  return (
    <section
      lang={locale}
      className="pl-canvas plan-diagram"
      aria-labelledby={id + "-title"}
      ref={board}
      onKeyDown={(e) => {
        if (e.key === "Escape" && (linking || drag.current)) {
          e.stopPropagation();
          cancel();
        }
      }}
    >
      <div className="plan-diagram-heading">
        <h2 id={id + "-title"}>{th ? "เส้นทางการทำงาน" : "Workflow"}</h2>
        {children}
      </div>
      {editable && steps.length > 0 && (
        <>
          <p className="plan-diagram-hint" role="status">
            {linking
              ? (th ? `เลือกขั้นตอนปลายทางของ ${titles.get(linking)}` : `Choose the next step for ${titleAt(focus)}`)
              : (th ? "ลากเส้นเชื่อมหรือเลือกต้นทางแล้วเลือกปลายทาง" : "Drag a link or choose a source and then a destination.")}
          </p>
          {linking && <button className="plan-link-cancel" type="button" onClick={cancel}>{th ? "ยกเลิกการเชื่อม" : "Cancel link"}</button>}
          {people.length > 0 && (
            <details className="plan-people">
              <summary>{th ? "มอบหมายขั้นตอน" : "Assign a step"}</summary>
              <p>{th ? "ลากขั้นตอนมาที่ผู้รับผิดชอบ หรือเลือกขั้นตอนแล้วเลือกผู้รับผิดชอบ" : "Drag a step onto a name, or select a step and then a name."}</p>
              <div className="plan-people-options">
                {people.map((p) => {
                  const key = personKey(p);
                  const label = p.name + " · " + teamName(p.team);
                  return (
                    <button
                      type="button"
                      key={key}
                      aria-label={(th ? "มอบหมายให้ " : "Assign to ") + label}
                      disabled={!canEdit || !selected}
                      data-plan-person={key}
                      data-over={hover === key || undefined}
                      onClick={() => onAssign(selected, p.person, p.team)}
                    >
                      {label}
                    </button>
                  );
                })}
              </div>
            </details>
          )}
        </>
      )}
      {steps.length === 0 ? <p className="plan-diagram-empty">{th ? "ยังไม่มีขั้นตอน" : "No steps yet"}</p> : (
        <DiagramLinks steps={steps} incoming={incoming} outgoing={outgoing} selected={focus}>
          {steps.map((step, i) => {
            const title = titleAt(i);
            const info = id + "-" + step.id;
            const relation = i === focus ? "plan-relation" : "plan-sr";
            const handle = (kind: Drag["kind"], name: string, label: string) => (
              <button
                type="button"
                className="plan-handle"
                aria-label={name + " " + title}
                aria-pressed={kind === "link" ? linking === step.id : undefined}
                title={name}
                disabled={busy}
                onPointerDown={(e) => start(e, kind, step.id)}
                onPointerMove={track}
                onPointerUp={finish}
                onPointerCancel={cancel}
                onLostPointerCapture={() => { if (drag.current) cancel(); }}
                onClick={(e) => handleClick(e, kind, step.id)}
              >
                {label}
              </button>
            );
            return (
              <li
                key={step.id}
                className="plan-card"
                data-plan-step={step.id}
                data-selected={selected === step.id || undefined}
                data-over={hover === step.id || undefined}
              >
                <button
                  type="button"
                  className="plan-node"
                  aria-label={title}
                  aria-describedby={info}
                  aria-pressed={selected === step.id}
                  onClick={() => {
                    if (linking) onConnect(linking, step.id);
                    else onSelect(step.id);
                    setSource("");
                  }}
                >
                  <span className="plan-order" aria-hidden="true">{i + 1}</span>
                  <span className="plan-card-text">
                    <strong>{title}</strong>
                    <small id={info}>
                      {teamName(step.team)} · {personName(step)}
                      {incoming[i].length > 0 && <span className={relation}> {th ? "เชื่อมจาก" : "From"} {describe(incoming[i])}</span>}
                      {outgoing[i].length > 0 && <span className={relation}> {th ? "เชื่อมไป" : "To"} {describe(outgoing[i])}</span>}
                      {i === focus && !incoming[i].length && !outgoing[i].length && (
                        <span className={relation}> {th ? "ไม่มีเส้นเชื่อมโดยตรง" : "No direct links"}</span>
                      )}
                    </small>
                  </span>
                </button>
                {editable && (
                  <div className="plan-handles">
                    {handle("link", th ? "เชื่อมจาก" : "Link from", th ? "เชื่อม" : "Link")}
                    {handle("step", th ? "ย้าย" : "Move", "⠿")}
                  </div>
                )}
              </li>
            );
          })}
        </DiagramLinks>
      )}
    </section>
  );
}

// Follow the editor's forward-only rule. Text and paths must agree even on incomplete data.
function connections(steps: Step[], edges: Edge[]) {
  const order = new Map(steps.map((step, i) => [step.id, i]));
  const incoming = steps.map((): number[] => []);
  const outgoing = steps.map((): number[] => []);
  for (const { from, to } of edges) {
    const start = order.get(from);
    const end = order.get(to);
    if (!from || !to || start === undefined || end === undefined || start >= end || outgoing[start].includes(end)) continue;
    outgoing[start].push(end);
    incoming[end].push(start);
  }
  for (const neighbors of [...incoming, ...outgoing]) neighbors.sort((a, b) => a - b);
  return { incoming, outgoing };
}

function DiagramLinks({ steps, incoming, outgoing, selected, children }: {
  steps: Step[]; incoming: number[][]; outgoing: number[][]; selected: number; children: ReactNode;
}) {
  const list = useRef<HTMLOListElement>(null);
  const th = useI18n().locale === "th";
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
  }, [steps]);

  const occupied: number[] = [];
  const links = outgoing.flatMap((targets, start) => targets.map((end, port) => {
    let lane = occupied.findIndex((last) => last < start);
    if (lane === -1) lane = occupied.length;
    occupied[lane] = end;
    return { start, end, lane, port, active: start === selected || end === selected };
  }));
  // Six lanes fit the gutter and two ports fit each half of the smallest card.
  // Above either limit, join direct branches on one rail per direction.
  const dense = occupied.length > 6 || steps.some((_, i) => incoming[i].length > 2 || outgoing[i].length > 2);
  const shown = dense ? links.filter((link) => link.active) : links;

  return (
    <>
      {dense && (
        <p className="plan-diagram-hint" role="status">
          {selected < 0
            ? (th ? "เลือกขั้นตอนเพื่อดูเส้นเชื่อม" : "Select a step to see its links")
            : (th ? `แสดงเฉพาะเส้นที่เชื่อมกับขั้นตอนที่ ${selected + 1}` : `Showing direct links for step ${selected + 1}`)}
        </p>
      )}
      <div className="plan-links" data-linked={shown.length > 0 || undefined}>
        <ol role="list" ref={list}>{children}</ol>
        {height > 0 && shown.length > 0 && (
          <svg aria-hidden="true" viewBox={`0 0 64 ${height}`} preserveAspectRatio="none">
            {shown.sort((a, b) => Number(a.active) - Number(b.active)).map(({ start, end, lane, port, active }) => {
              if (centers[start] === undefined || centers[end] === undefined) return null;
              const y1 = centers[start] + (dense || port > 0 || outgoing[start].length === 1 ? 8 : 20);
              const y2 = centers[end] - (dense || incoming[end][0] === start ? 8 : 20);
              const x = dense ? 24 : 44 - lane * 8;
              const arrow = `H60 M52 ${y2 - 5} L60 ${y2} L52 ${y2 + 5}`;
              let route = `M64 ${y1} H${x} V${y2} ${arrow}`;
              if (dense && end === selected && start !== incoming[end][0]) route = `M64 ${y1} H${x}`;
              if (dense && start === selected && end !== outgoing[start].at(-1)) route = `M${x} ${y2} ${arrow}`;
              return (
                <path
                  key={start + "/" + end}
                  data-active={active || undefined}
                  vectorEffect="non-scaling-stroke"
                  d={route}
                />
              );
            })}
          </svg>
        )}
      </div>
    </>
  );
}
