import { describe, expect, it, vi } from "vitest";
import type { BranchView } from "../components/OrganizationBranches";
import { otherBranches } from "../components/three/shared/Branches";
import { BRANCH_PLOTS, branchParts } from "../components/three/shared/branch-parts";
import { H } from "../components/three/shared/palette";

const view = (over: Partial<BranchView> = {}): BranchView => ({
  roots: [],
  selectedId: null,
  switching: false,
  select: vi.fn(),
  sites: [
    { code: "00000", name: "สำนักงานใหญ่", selectable: true },
    { code: "00001", name: "สาขาบางนา", selectable: true },
    { code: "00002", name: "สาขาเชียงใหม่", selectable: false },
  ],
  ...over,
});

describe("branch buildings", () => {
  it("draws nothing without the branch picker's list, or with an empty one", () => {
    expect(otherBranches(undefined)).toEqual([]);
    expect(otherBranches(view({ sites: undefined }))).toEqual([]);
    expect(otherBranches(view({ sites: [] }))).toEqual([]);
    expect(branchParts(0)).toEqual({ boxes: [], rounds: [], leaves: [], glow: [] });
  });

  it("is the picker's list without the branch in view, by name, and a click calls the picker's own switch as it is", () => {
    const all = view();
    const sites = otherBranches(all);
    expect(sites.map(({ code, name }) => [code, name])).toEqual([
      ["00000", "สำนักงานใหญ่"],
      ["00001", "สาขาบางนา"],
      ["00002", "สาขาเชียงใหม่"],
    ]);
    sites[1].open?.();
    expect(vi.mocked(all.select).mock.calls).toEqual([["00001"]]);
    // Listed by the picker but not one the viewer may switch to: no click.
    expect(sites[2].open).toBeUndefined();
    expect(otherBranches(view({ selectedId: "00001" })).map((site) => site.code)).toEqual(["00000", "00002"]);
  });

  it("builds one building per branch up to the six plots, a plain teal panel on each, windows dark at night", () => {
    const one = branchParts(1);
    expect(branchParts(3).boxes).toHaveLength(3 * one.boxes.length);
    expect(branchParts(3).glow).toHaveLength(3 * one.glow.length);
    expect(branchParts(9).boxes).toHaveLength(BRANCH_PLOTS.length * one.boxes.length);
    // A teal roof band and a plain teal panel: every light on it is a window.
    expect(one.boxes.filter((part) => part.color === H.teal)).toHaveLength(2);
    expect(one.glow.length).toBeGreaterThan(0);
    expect(one.glow.every((part) => part.color === H.glass && part.night === H.unlit)).toBe(true);
  });
});
