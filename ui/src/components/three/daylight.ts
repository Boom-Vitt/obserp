import { useEffect, useState } from "react";

/** Sky, sun and lights for one moment of the day; the 3D home follows the Mac's clock, not the UI theme. */
export type Daylight = {
  /** Sky gradient from the top down to the horizon, and the far and near hill colours. */
  sky: [string, string, string];
  hills: [string, string];
  ground: string;
  /** The land band behind the 3D ground, where the plot fades out. */
  land: string;
  /** Atmospheric distance fog color matching the horizon haze. */
  fog: string;
  /** Volumetric cloud sunlit top and shaded underside tints. */
  cloudTop: string;
  cloudBottom: string;
  /** Sun or moon core and atmospheric Mie halo tints. */
  sunColor: string;
  sunGlow: string;
  /** Warm interior architectural window glow tint. */
  windowGlow: string;
  /** Hemisphere light: sky colour, ground colour, intensity. */
  ambient: [string, string, number];
  /** Opposite sky bounce fill light for architectural depth. */
  fill: { color: string; intensity: number };
  /** The key light: the sun by day, the moon by night. Position in scene units, high above the grounds. */
  key: { color: string; intensity: number; at: [number, number, number] };
  /** The sun casts shadows; the moon is too faint to. */
  sunUp: boolean;
  /** Windows, lanterns and street lights are on. */
  lightsOn: boolean;
  stars: number;
  /** 0..1 progression across the current day/night sky arc, and 0..1 sine elevation. */
  arc: number;
  elevation: number;
  /** Where the sun or moon sits in the sky band, in percent of the window. */
  disc: { x: number; y: number; moon: boolean };
};

type Key = {
  h: number;
  sky: [string, string, string];
  hills: [string, string];
  ground: string;
  land: string;
  fog: string;
  cloudTop: string;
  cloudBottom: string;
  sunColor: string;
  sunGlow: string;
  windowGlow: string;
  ambient: [string, string, number];
  fill: [string, number];
  key: [string, number];
  stars: number;
};

// Hand-picked atmospheric moments; everything between them is blended smoothly minute by minute.
const KEYS: Key[] = [
  {
    h: 0,
    sky: ["#071026", "#112248", "#20365F"],
    hills: ["#1A2B48", "#182B36"],
    ground: "#2F483E",
    land: "#19292B",
    fog: "#1D3256",
    cloudTop: "#364B70",
    cloudBottom: "#17243F",
    sunColor: "#F4F0E0",
    sunGlow: "#6D8EC4",
    windowGlow: "#FFCE7A",
    ambient: ["#4C659A", "#151D2C", 0.92],
    fill: ["#3B5588", 0.48],
    key: ["#B8CEF8", 0.85],
    stars: 1,
  },
  {
    h: 5,
    sky: ["#0C1938", "#1E305C", "#36456F"],
    hills: ["#243356", "#1F303B"],
    ground: "#384E44",
    land: "#203030",
    fog: "#314168",
    cloudTop: "#54658A",
    cloudBottom: "#253252",
    sunColor: "#F4EFDF",
    sunGlow: "#7B92C4",
    windowGlow: "#FFD284",
    ambient: ["#5C72A6", "#1A2232", 0.98],
    fill: ["#4D6294", 0.48],
    key: ["#BACCF4", 0.78],
    stars: 0.8,
  },
  {
    h: 6.3,
    sky: ["#395384", "#C08DA2", "#F5BE8E"],
    hills: ["#6B7C9F", "#546E5D"],
    ground: "#789662",
    land: "#6B8560",
    fog: "#E4BFA0",
    cloudTop: "#FFF0DC",
    cloudBottom: "#C094A4",
    sunColor: "#FFE8BA",
    sunGlow: "#FFAF6E",
    windowGlow: "#FFD388",
    ambient: ["#DEC7D0", "#6B6054", 1.38],
    fill: ["#8FA7D4", 0.56],
    key: ["#FFB578", 1.35],
    stars: 0.1,
  },
  {
    h: 8,
    sky: ["#3D86D1", "#8CC4EA", "#E6F0F2"],
    hills: ["#7CA2B8", "#749B7B"],
    ground: "#7CA45E",
    land: "#7BA063",
    fog: "#D6E8EE",
    cloudTop: "#FFFFFF",
    cloudBottom: "#BDD2E3",
    sunColor: "#FFF9E8",
    sunGlow: "#FFE6B3",
    windowGlow: "#F8E3B8",
    ambient: ["#EEF6FF", "#9A8F7A", 1.72],
    fill: ["#9CC4EB", 0.62],
    key: ["#FFE9C8", 2.3],
    stars: 0,
  },
  {
    h: 12,
    sky: ["#2F7AC9", "#7DBBE8", "#DCEBF2"],
    hills: ["#789FB8", "#709A74"],
    ground: "#7EA85B",
    land: "#7AA162",
    fog: "#D2E5EE",
    cloudTop: "#FFFFFF",
    cloudBottom: "#B8CFE2",
    sunColor: "#FFFDF2",
    sunGlow: "#FFF0C8",
    windowGlow: "#F4E5C4",
    ambient: ["#F4F9FF", "#A2957E", 1.88],
    fill: ["#A2CAEE", 0.68],
    key: ["#FFF3DF", 2.6],
    stars: 0,
  },
  {
    h: 15.5,
    sky: ["#3B80C6", "#8FC0E3", "#ECE7D6"],
    hills: ["#829FB0", "#769873"],
    ground: "#7FA459",
    land: "#7B9C61",
    fog: "#E0E4D8",
    cloudTop: "#FFFDF6",
    cloudBottom: "#C3CED9",
    sunColor: "#FFF4D6",
    sunGlow: "#FFE0A3",
    windowGlow: "#F8DFAC",
    ambient: ["#F6F3EA", "#A49279", 1.8],
    fill: ["#99BEE2", 0.62],
    key: ["#FFE4BA", 2.38],
    stars: 0,
  },
  {
    h: 17.5,
    sky: ["#476BA2", "#E2A47C", "#FAD093"],
    hills: ["#8C839E", "#6E8466"],
    ground: "#788E56",
    land: "#6D7E52",
    fog: "#E8BA8E",
    cloudTop: "#FFE6C2",
    cloudBottom: "#B9858A",
    sunColor: "#FFD996",
    sunGlow: "#FF9F52",
    windowGlow: "#FFCC74",
    ambient: ["#FFD8AD", "#7F6D59", 1.48],
    fill: ["#889EC9", 0.56],
    key: ["#FFAD5C", 1.85],
    stars: 0,
  },
  {
    h: 18.8,
    sky: ["#192754", "#4E4775", "#C97462"],
    hills: ["#353B5E", "#26383D"],
    ground: "#3E5444",
    land: "#273530",
    fog: "#6A5670",
    cloudTop: "#C6837A",
    cloudBottom: "#3A375B",
    sunColor: "#F2E6CC",
    sunGlow: "#CC8270",
    windowGlow: "#FFCC74",
    ambient: ["#7C7AA8", "#222430", 1.05],
    fill: ["#5E6496", 0.46],
    key: ["#FF9E62", 0.72],
    stars: 0.4,
  },
  {
    h: 20.5,
    sky: ["#071026", "#112248", "#20365F"],
    hills: ["#1A2B48", "#182B36"],
    ground: "#2F483E",
    land: "#19292B",
    fog: "#1D3256",
    cloudTop: "#364B70",
    cloudBottom: "#17243F",
    sunColor: "#F4F0E0",
    sunGlow: "#6D8EC4",
    windowGlow: "#FFCE7A",
    ambient: ["#4C659A", "#151D2C", 0.92],
    fill: ["#3B5588", 0.48],
    key: ["#B8CEF8", 0.85],
    stars: 1,
  },
  {
    h: 24,
    sky: ["#071026", "#112248", "#20365F"],
    hills: ["#1A2B48", "#182B36"],
    ground: "#2F483E",
    land: "#19292B",
    fog: "#1D3256",
    cloudTop: "#364B70",
    cloudBottom: "#17243F",
    sunColor: "#F4F0E0",
    sunGlow: "#6D8EC4",
    windowGlow: "#FFCE7A",
    ambient: ["#4C659A", "#151D2C", 0.92],
    fill: ["#3B5588", 0.48],
    key: ["#B8CEF8", 0.85],
    stars: 1,
  },
];

const SUNRISE = 6;
const SUNSET = 18.5;

function mix(a: string, b: string, t: number) {
  const pa = parseInt(a.slice(1), 16);
  const pb = parseInt(b.slice(1), 16);
  const channel = (shift: number) => Math.round(((pa >> shift) & 255) * (1 - t) + ((pb >> shift) & 255) * t);
  return `#${((channel(16) << 16) | (channel(8) << 8) | channel(0)).toString(16).padStart(6, "0").toUpperCase()}`;
}
const lerp = (a: number, b: number, t: number) => a + (b - a) * t;

/** The light at `hour` (0–24, local time, fractions allowed). */
export function daylight(hour: number): Daylight {
  const h = ((hour % 24) + 24) % 24;
  const i = KEYS.findIndex((k, n) => n < KEYS.length - 1 && h >= k.h && h < KEYS[n + 1].h);
  const a = KEYS[i];
  const b = KEYS[i + 1];
  const t = (h - a.h) / (b.h - a.h);
  const sunUp = h >= SUNRISE && h < SUNSET;
  // The sun crosses from the right of the view at dawn to the left at dusk; the moon does the same by night.
  const arc = sunUp ? (h - SUNRISE) / (SUNSET - SUNRISE) : (((h - SUNSET + 24) % 24) / (24 - SUNSET + SUNRISE));
  const height = Math.sin(arc * Math.PI);
  return {
    sky: [mix(a.sky[0], b.sky[0], t), mix(a.sky[1], b.sky[1], t), mix(a.sky[2], b.sky[2], t)],
    hills: [mix(a.hills[0], b.hills[0], t), mix(a.hills[1], b.hills[1], t)],
    ground: mix(a.ground, b.ground, t),
    land: mix(a.land, b.land, t),
    fog: mix(a.fog, b.fog, t),
    cloudTop: mix(a.cloudTop, b.cloudTop, t),
    cloudBottom: mix(a.cloudBottom, b.cloudBottom, t),
    sunColor: mix(a.sunColor, b.sunColor, t),
    sunGlow: mix(a.sunGlow, b.sunGlow, t),
    windowGlow: mix(a.windowGlow, b.windowGlow, t),
    ambient: [mix(a.ambient[0], b.ambient[0], t), mix(a.ambient[1], b.ambient[1], t), lerp(a.ambient[2], b.ambient[2], t)],
    fill: { color: mix(a.fill[0], b.fill[0], t), intensity: lerp(a.fill[1], b.fill[1], t) },
    key: {
      color: mix(a.key[0], b.key[0], t),
      // Dim near the horizon, so the hand-over from sun to moon (they rise on opposite sides) is not a jump.
      intensity: lerp(a.key[1], b.key[1], t) * (0.35 + 0.65 * Math.min(1, height * 4)),
      at: [lerp(34, -34, arc), 8 + height * 26, 16],
    },
    sunUp,
    lightsOn: h < 6.5 || h >= 18,
    stars: lerp(a.stars, b.stars, t),
    arc,
    elevation: height,
    disc: { x: Math.round(lerp(88, 12, arc)), y: Math.round(26 - height * 18), moon: !sunUp },
  };
}

/** The limestone court reflects warm light into recessed bays by day while keeping dusk and night atmospheric. */
export function campusDaylight(hour: number): Daylight {
  const day = daylight(hour);
  const light = Math.min(1, Math.max(0, (day.ambient[2] - 0.92) / 0.96));
  day.ambient = [mix("#6984B6", "#DCEAFF", light), mix("#324360", "#E5D2BD", light), 0.86 + 0.62 * light];
  // An oblique sun keeps the arcade and pergola shadows visible around midday.
  day.key.at[0] += 14 * day.elevation;
  day.key.at[2] = 11;
  return day;
}

/** `?clock=HH:MM` pins the time for captures and tests. */
function pinnedHour(): number | null {
  const m = /^(\d{1,2}):(\d{2})$/.exec(new URLSearchParams(window.location.search).get("clock") ?? "");
  return m ? (Number(m[1]) % 24) + Math.min(59, Number(m[2])) / 60 : null;
}
const nowHour = () => {
  const d = new Date();
  return d.getHours() + d.getMinutes() / 60;
};

/** The local hour, refreshed every minute (or the pinned test hour). */
export function useClockHour(): number {
  const [pinned] = useState(pinnedHour);
  const [hour, setHour] = useState(() => pinned ?? nowHour());
  useEffect(() => {
    if (pinned !== null) return;
    const id = window.setInterval(() => setHour(nowHour()), 60_000);
    return () => window.clearInterval(id);
  }, [pinned]);
  return hour;
}
