import type { Locale } from "./i18n";

export function authRetryText(seconds: unknown, locale: Locale): string {
  const th = locale === "th";
  if (typeof seconds !== "number" || !Number.isSafeInteger(seconds) || seconds < 1) {
    return th ? "ลองหลายครั้งเกินไป กรุณารอสักครู่แล้วลองใหม่" : "Too many attempts. Please try again later.";
  }
  const minutes = seconds >= 60;
  const count = minutes ? Math.ceil(seconds / 60) : seconds;
  if (th) return `ลองหลายครั้งเกินไป กรุณารอ ${count} ${minutes ? "นาที" : "วินาที"}แล้วลองใหม่`;
  return `Too many attempts. Try again in ${count} ${minutes ? "minute" : "second"}${count === 1 ? "" : "s"}.`;
}
