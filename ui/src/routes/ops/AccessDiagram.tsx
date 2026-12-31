import { useEffect, useId, useRef, useState, type MouseEvent, type PointerEvent } from "react";
import { groupAccessRoles, type AccessRole } from "../../lib/access-roles";
import { displayName, unnamed, type Member } from "../access";
import "./access-diagram.css";

type Props = { roles: AccessRole[]; members: Member[]; self: number; th: boolean };
type Order = { r: number[]; m: number[] };
type Drag = { id: string; pointer: number; x: number; y: number; moved: boolean };

// Graph ids are list positions ("r2", "m5"); a member's id, a role key or an email never becomes one.
// An edge exists only for a key the reply's roles list holds; the first role with that key takes it.
export function accessEdges(roles: AccessRole[], members: Member[]) {
  const index = new Map<string, number>();
  roles.forEach((role, i) => { if (!index.has(role.key)) index.set(role.key, i); });
  return members.flatMap((member, m) => [...new Set(member.roles)].flatMap((key) => {
    const r = index.get(key);
    return r === undefined ? [] : [{ m, r }];
  }));
}

export default function AccessDiagram({ roles, members, self, th }: Props) {
  const uid = useId();
  const board = useRef<HTMLDivElement>(null);
  const lines = useRef<HTMLDivElement>(null);
  const drag = useRef<Drag | null>(null);
  const suppressClick = useRef(false);
  const [data, setData] = useState({ roles, members });
  const [order, setOrder] = useState<Order | null>(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [moving, setMoving] = useState("");
  const [hover, setHover] = useState("");
  const [geo, setGeo] = useState<{ h: number; y: Record<string, number> }>({ h: 0, y: {} });
  // New data means new positions: drop the local view rather than point at the wrong node.
  if (data.roles !== roles || data.members !== members) {
    setData({ roles, members });
    setOrder(null);
    setSelected([]);
    setMoving("");
  }

  const grouped = groupAccessRoles(roles).flatMap((group) => group.items.map((role) => roles.indexOf(role)));
  const view = order ?? {
    r: [...grouped, ...roles.keys()].filter((i, n, list) => list.indexOf(i) === n),
    m: [...members.keys()],
  };
  const layout = view.r.join() + "/" + view.m.join();
  const edges = accessEdges(roles, members);
  const neighbors = (id: string) => new Set(edges.flatMap(({ m, r }) =>
    id === "m" + m ? ["r" + r] : id === "r" + r ? ["m" + m] : []));
  const marks = selected.map(neighbors);
  const mark = (id: string) => {
    const a = marks[0]?.has(id);
    const b = marks[1]?.has(id);
    return a && b ? "both" : a ? "a" : b ? "b" : undefined;
  };
  // The render that resets after a shorter refetch still reads the old positions; React discards it.
  const label = (id: string) => {
    const i = Number(id.slice(1));
    if (id[0] === "r") return roles[i]?.[th ? "th" : "en"];
    return displayName(members[i]?.name, th) + (i === self ? (th ? " (คุณ)" : " (you)") : "");
  };
  // Members without a display name all read the same, so their spoken name adds the roles they hold.
  const name = (id: string) => {
    const member = id[0] === "m" ? members[Number(id.slice(1))] : undefined;
    if (!member || !unnamed(member.name)) return label(id);
    const held = [...new Set([member.base_role, ...member.roles])]
      .flatMap((key) => roles.find((role) => role.key === key)?.[th ? "th" : "en"] ?? []);
    return label(id) + (held.length ? (th ? " · บทบาท " : " · roles: ") + held.join(", ") : "");
  };

  useEffect(() => {
    const element = board.current;
    const wrap = lines.current;
    if (!element || !wrap || typeof ResizeObserver === "undefined") return;
    const cards = () => element.querySelectorAll<HTMLElement>("[data-access-node]");
    const measure = () => {
      const box = wrap.getBoundingClientRect();
      const y: Record<string, number> = {};
      for (const card of cards()) {
        const at = card.getBoundingClientRect();
        y[card.getAttribute("data-access-node")!] = at.top - box.top + at.height / 2;
      }
      setGeo({ h: box.height, y });
    };
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    for (const card of cards()) observer.observe(card);
    measure();
    return () => observer.disconnect();
  }, [layout]);

  function place(from: string, to: string) {
    if (!to || to === from || to[0] !== from[0]) return;
    const kind = from[0] as keyof Order;
    const list = view[kind].filter((i) => i !== Number(from.slice(1)));
    list.splice(view[kind].indexOf(Number(to.slice(1))), 0, Number(from.slice(1)));
    setOrder({ ...view, [kind]: list });
  }
  function choose(id: string) {
    setMoving("");
    if (moving && moving[0] === id[0]) return place(moving, id);
    setSelected((list) => list.includes(id) ? list.filter((x) => x !== id) : [...list, id].slice(-2));
  }
  function targetAt(e: PointerEvent<HTMLButtonElement>) {
    const target = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>("[data-access-node]");
    return target && board.current?.contains(target) ? target.getAttribute("data-access-node") ?? "" : "";
  }
  function start(e: PointerEvent<HTMLButtonElement>, id: string) {
    if (e.button !== 0 || drag.current) return;
    suppressClick.current = false;
    drag.current = { id, pointer: e.pointerId, x: e.clientX, y: e.clientY, moved: false };
    e.currentTarget.setPointerCapture(e.pointerId);
  }
  function track(e: PointerEvent<HTMLButtonElement>) {
    const active = drag.current;
    if (!active || active.pointer !== e.pointerId) return;
    if (!active.moved && Math.hypot(e.clientX - active.x, e.clientY - active.y) < 6) return;
    active.moved = true;
    const to = targetAt(e);
    setHover(to[0] === active.id[0] ? to : "");
  }
  function finish(e: PointerEvent<HTMLButtonElement>) {
    const active = drag.current;
    if (!active || active.pointer !== e.pointerId) return;
    drag.current = null;
    setHover("");
    if (!active.moved) return;
    suppressClick.current = true;
    setMoving("");
    place(active.id, targetAt(e));
  }
  function cancel() {
    if (drag.current?.moved) suppressClick.current = true;
    drag.current = null;
    setMoving("");
    setHover("");
  }
  function pick(e: MouseEvent<HTMLButtonElement>, id: string) {
    if (suppressClick.current && e.detail > 0) {
      suppressClick.current = false;
      return;
    }
    setMoving(moving === id ? "" : id);
  }

  const names = selected.map(name);
  const shared = marks.length === 2 ? [...marks[0]].filter((id) => marks[1].has(id)).length : 0;
  const selection = moving
    ? (th ? `เลือกตำแหน่งใหม่ของ ${name(moving)}` : `Choose a new place for ${name(moving)}`)
    : selected.length === 0
      ? (th ? "เลือกหนึ่งรายการเพื่อดูเส้นเชื่อม เลือกสองรายการเพื่อเปรียบเทียบ เลือกซ้ำเพื่อยกเลิก"
        : "Select one item to highlight links or two to compare. Select again to deselect.")
      : selected.length === 1
        ? `${names[0]} · ${th ? `เชื่อม ${marks[0].size} รายการ` : `${marks[0].size} links`}`
        : `${names[0]} · ${names[1]} · ` + (selected[0][0] === selected[1][0]
          ? (th ? `ร่วมกัน ${shared} รายการ` : `${shared} in common`)
          : marks[0].has(selected[1]) ? (th ? "เชื่อมกัน" : "Linked") : (th ? "ไม่เชื่อมกัน" : "Not linked"));
  const status = (
    <>
      <strong className="block">{th
        ? `${roles.length} บทบาท · ${members.length} สมาชิก · ${edges.length} เส้นเชื่อม`
        : `${roles.length} roles · ${members.length} members · ${edges.length} links`}</strong>
      <span className="block text-sm">{th
        ? "แต่ละเส้นนับคู่สมาชิกกับบทบาทที่แสดงเพียงครั้งเดียว รวมเส้นประของสมาชิกที่ถูกระงับ ป้ายระดับบัญชีหลักไม่นับเป็นเส้นเพิ่ม"
        : "Each listed member–role pair counts once. Dashed lines include deactivated members. Base role badges add no links."}</span>
      <span className="block">{selection}</span>
    </>
  );

  const deactivated = th ? "ระงับสิทธิ์" : "Deactivated";
  const node = (id: string) => {
    const i = Number(id.slice(1));
    const member = id[0] === "m" ? members[i] : undefined;
    const chosen = selected.includes(id);
    const links = [...neighbors(id)].map(peer => {
      const inactive = chosen && peer[0] === "m" && !members[Number(peer.slice(1))].active;
      return inactive ? `${label(peer)} (${deactivated})` : label(peer);
    });
    const connections = links.length ? `${th ? "เชื่อมกับ" : "Linked to"} ${links.join(", ")}` : null;
    const badge = member && roles.find((role) => role.key === member.base_role)?.[th ? "th" : "en"];
    const linked = mark(id);
    const info = uid + "-" + id;
    return (
      <li
        key={id}
        className="access-card"
        data-access-node={id}
        data-selected={chosen || undefined}
        data-linked={linked}
        data-over={hover === id || undefined}
        data-inactive={(member && !member.active) || undefined}
      >
        <button type="button" className="access-node" aria-label={name(id)} aria-describedby={info} aria-pressed={chosen} onClick={() => choose(id)}>
          <strong>{label(id)}</strong>
          <small id={info}>
            {badge && <span className="cl-badge">{badge}</span>}
            {member && !member.active && <span className="access-inactive">{deactivated}</span>}
            {linked === "both" && <span className="cl-badge">{th ? "ร่วมกัน" : "Shared"}</span>}
            <span>
              {links.length
                ? member ? (th ? `${links.length} บทบาท` : `${links.length} roles`) : (th ? `${links.length} คน` : `${links.length} members`)
                : !member ? (th ? "ยังไม่มีผู้รับบทบาท" : "Unassigned")
                : th ? "ไม่มีเส้นเชื่อมที่แสดง" : "No listed links"}
            </span>
            {!chosen && connections && <span className="access-sr"> · {connections}</span>}
          </small>
        </button>
        <button
          type="button"
          className="access-handle"
          aria-label={(th ? "ย้าย " : "Move ") + name(id)}
          aria-pressed={moving === id}
          title={th ? "ย้าย" : "Move"}
          onPointerDown={(e) => start(e, id)}
          onPointerMove={track}
          onPointerUp={finish}
          onPointerCancel={cancel}
          onLostPointerCapture={() => { if (drag.current) cancel(); }}
          onClick={(e) => pick(e, id)}
        >
          ⠿
        </button>
        {chosen && connections && (
          <div className="access-connections" role="group" tabIndex={0} aria-label={th ? `เส้นเชื่อมของ ${label(id)}` : `Links for ${label(id)}`}>
            {connections}
          </div>
        )}
      </li>
    );
  };

  return (
    <section
      className="access-diagram"
      data-testid="access-diagram"
      aria-label={th ? "แผนภาพบทบาทและสมาชิก" : "Roles and members diagram"}
      onKeyDown={(e) => {
        if (e.key === "Escape" && (moving || drag.current)) {
          e.stopPropagation();
          cancel();
        }
      }}
    >
      <div className="access-diagram-heading">
        <p role="status">{status}</p>
        <button type="button" className="cl-btn" disabled={!order && !selected.length && !moving} onClick={() => {
          setOrder(null);
          setSelected([]);
          setMoving("");
        }}>
          {th ? "คืนค่าเริ่มต้น" : "Reset view"}
        </button>
      </div>
      <div className="access-board" ref={board}>
        <section aria-labelledby={uid + "-roles"}>
          <h3 id={uid + "-roles"}>{th ? "บทบาท" : "Roles"}</h3>
          <ol role="list" data-access-list="roles">{view.r.map((i) => node("r" + i))}</ol>
        </section>
        <div className="access-links" ref={lines} aria-hidden="true" data-focus={selected.length > 0 || undefined}>
          {geo.h > 0 && (
            <svg viewBox={`0 0 100 ${geo.h}`} preserveAspectRatio="none">
              {edges.map(({ m, r }) => ({ m, r, active: selected.includes("m" + m) || selected.includes("r" + r) }))
                .sort((a, b) => Number(a.active) - Number(b.active))
                .map(({ m, r, active }) => {
                  const y1 = geo.y["r" + r];
                  const y2 = geo.y["m" + m];
                  if (y1 === undefined || y2 === undefined) return null;
                  return (
                    <path
                      key={m + "-" + r}
                      d={`M0 ${y1} C50 ${y1} 50 ${y2} 100 ${y2}`}
                      vectorEffect="non-scaling-stroke"
                      data-active={active || undefined}
                      data-inactive={!members[m].active || undefined}
                    />
                  );
                })}
            </svg>
          )}
        </div>
        <section aria-labelledby={uid + "-members"}>
          <h3 id={uid + "-members"}>{th ? "สมาชิก" : "Members"}</h3>
          <ol role="list" data-access-list="members">{view.m.map((i) => node("m" + i))}</ol>
        </section>
      </div>
    </section>
  );
}
