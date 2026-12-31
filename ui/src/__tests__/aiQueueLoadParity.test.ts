import { describe, expect, it } from "vitest";
import cases from "../../../scripts/qa/ai-load/status-cases.json";
import { aiQueueLine } from "../components/ai/aiQueue";

// scripts/qa/ai-load/load.test.mjs runs the same rows through the load probe's queue poll.
describe("the load probe and the UI agree on when a queue read shows the user", () => {
  it.each(cases.queue)("$why", ({ queue, shows }) => {
    expect(aiQueueLine(queue, true) !== null).toBe(shows);
    expect(aiQueueLine(queue, false) !== null).toBe(shows);
  });
});
