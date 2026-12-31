import { describe, expect, it } from "vitest";
import { daylight } from "../components/three/daylight";

describe("daylight follows the clock", () => {
  it("gives morning, noon, evening and night four different lights", () => {
    const [morning, noon, evening, night] = [7, 12, 17.5, 21].map(daylight);
    expect(new Set([morning, noon, evening, night].map((d) => d.sky[0])).size).toBe(4);
    expect(noon.key.at[1]).toBeGreaterThan(morning.key.at[1]);
    expect(noon.key.at[1]).toBeGreaterThan(evening.key.at[1]);
    expect(noon.key.intensity).toBeGreaterThan(night.key.intensity);
    // The sun moves across the sky: from one side in the morning to the other in the evening.
    expect(Math.sign(morning.key.at[0])).toBe(-Math.sign(evening.key.at[0]));
  });

  it("switches the lights on after dark and casts shadows only while the sun is up", () => {
    expect(daylight(12)).toMatchObject({ lightsOn: false, sunUp: true, stars: 0, disc: { moon: false } });
    expect(daylight(21)).toMatchObject({ lightsOn: true, sunUp: false, stars: 1, disc: { moon: true } });
    expect(daylight(17.5).lightsOn).toBe(false);
    expect(daylight(18.2).lightsOn).toBe(true);
    expect(daylight(3).sunUp).toBe(false);
  });

  it("changes smoothly, with no jump between neighbouring minutes, and wraps at midnight", () => {
    for (let minute = 0; minute < 24 * 60; minute += 1) {
      const a = daylight(minute / 60);
      const b = daylight((minute + 1) / 60);
      const red = (hex: string) => parseInt(hex.slice(1, 3), 16);
      expect(Math.abs(red(a.sky[0]) - red(b.sky[0]))).toBeLessThanOrEqual(3);
      expect(Math.abs(a.key.intensity - b.key.intensity)).toBeLessThan(0.05);
    }
    expect(daylight(24)).toEqual(daylight(0));
    expect(daylight(-1)).toEqual(daylight(23));
  });
});
