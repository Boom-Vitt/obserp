import { afterEach, expect, it, vi } from "vitest";
import { fetchJSON, HttpError } from "../lib/api";
import { authRetryText } from "../lib/authRetry";

afterEach(() => vi.unstubAllGlobals());

it("shows a wait without account details and rounds up to the next minute", () => {
  expect(authRetryText(61, "th")).toBe("ลองหลายครั้งเกินไป กรุณารอ 2 นาทีแล้วลองใหม่");
  expect(authRetryText(900, "en")).toBe("Too many attempts. Try again in 15 minutes.");
  expect(authRetryText(1, "th")).toContain("1 วินาที");
  expect(authRetryText(60, "en")).toContain("1 minute.");
  expect(authRetryText("unknown", "th")).toBe("ลองหลายครั้งเกินไป กรุณารอสักครู่แล้วลองใหม่");
});

it("retains the retry delay for mobile linking and password changes without altering other errors", async () => {
  const response = (status: number, seconds?: number) =>
    new Response(JSON.stringify({ error: "too_many_attempts", retry_after: seconds }), { status, headers: { "Retry-After": "90" } });
  vi.stubGlobal("fetch", vi.fn()
    .mockResolvedValueOnce(response(429, 120))
    .mockResolvedValueOnce(response(429))
    .mockResolvedValueOnce(response(400, 120)));
  const result = () => fetchJSON<never>("/mock").catch((err: HttpError) => err);
  expect((await result()).retryAfterSeconds).toBe(120);
  expect((await result()).retryAfterSeconds).toBe(90);
  expect((await result()).retryAfterSeconds).toBeUndefined();
});
