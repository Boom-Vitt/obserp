import { act } from "react";
import { expect, it, vi } from "vitest";
import { AuthGate } from "../components/AuthGate";
import { FakeNode, fire, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));

async function signInScreen() {
  const ui = await mountAiPage(<AuthGate><span data-testid="protected" /></AuthGate>, url => {
    if (url === "/api/auth/session") return json({ authenticated: false });
    if (url === "/api/auth/signup-status") return json({ open: false });
    throw new Error("Unexpected request");
  });
  const all = () => elements(ui.container);
  const byId = (id: string) => all().find(el => el.getAttribute("id") === id)!;
  const email = byId("auth-email");
  const password = byId("auth-password");
  const submit = vi.fn();
  Object.assign(all().find(el => el.tagName === "FORM")!, { submit, requestSubmit: submit });
  const toggle = () => ui.click(all().find(el => el.tagName === "BUTTON" && ["TH", "EN"].includes(el.textContent))!);
  function feedback(field: FakeElement, text: string) {
    const id = field.getAttribute("aria-describedby");
    expect(id).toBeTruthy();
    const message = byId(id!);
    expect(message.textContent).toBe(text);
    expect(message.getAttribute("role")).toBe("alert");
    expect(field.getAttribute("aria-invalid")).toBe("true");
  }
  function noSubmission() {
    expect(submit).not.toHaveBeenCalled();
    expect(email).toHaveProperty("value", "");
    expect(password).toHaveProperty("value", "");
    expect(ui.fetcher.mock.calls.every(([, init]) => init?.body == null)).toBe(true);
    expect(ui.fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([
      ["/api/auth/session", "GET"], ["/api/auth/signup-status", "GET"],
    ]);
    expect(ui.find("protected")).toBeNull();
  }
  return { ...ui, all, byId, email, password, toggle, feedback, noSubmission };
}

// The DOM shim has no constraint validation. Keep values blank and supply only browser validity flags.
function validity(el: FakeElement, reason?: "valueMissing" | "typeMismatch" | "customError") {
  return Object.assign(el, { value: "", validity: {
    valid: !reason, valueMissing: reason === "valueMissing", typeMismatch: reason === "typeMismatch", customError: reason === "customError",
  } });
}

function inputProps(el: FakeElement) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, { onInvalid?: (event: unknown) => void; autoComplete: string }>)[key];
}

async function invalid(el: FakeElement, reason: Parameters<typeof validity>[1]) {
  const preventDefault = vi.fn();
  const target = validity(el, reason);
  await act(async () => inputProps(el).onInvalid?.({ target, currentTarget: target, preventDefault }));
  return preventDefault;
}

async function change(el: FakeElement, reason?: "typeMismatch") {
  const target = validity(el, reason);
  await fire(el, "onChange", { target, currentTarget: target });
}

it("keeps native email errors in focus while repeated password errors stay linked", async () => {
  // The shim has no dispatch. React listens for non-bubbling invalid events on each input.
  const listeners = new Map<FakeNode, EventListener>();
  const spy = vi.spyOn(FakeNode.prototype, "addEventListener").mockImplementation(function (
    this: FakeNode, type?: string, listener?: EventListener,
  ) {
    if (type === "invalid" && listener) listeners.set(this, listener);
  });
  const ui = await signInScreen().finally(() => spy.mockRestore());
  const { email, password } = ui;
  async function dispatchInvalid(field: FakeElement, reason: "customError" | "valueMissing") {
    const event = new Event("invalid", { bubbles: false, cancelable: true });
    Object.defineProperty(event, "target", { value: validity(field, reason) });
    await act(async () => listeners.get(field)!(event));
    return event.defaultPrevented;
  }

  email.focus();
  for (let attempt = 0; attempt < 2; attempt++) {
    expect(await dispatchInvalid(email, "customError")).toBe(false);
    expect(email.hasAttribute("aria-invalid")).toBe(false);
    expect(email.hasAttribute("aria-describedby")).toBe(false);
    expect(await dispatchInvalid(password, "valueMissing")).toBe(true);
    expect(document.activeElement?.getAttribute("id")).toBe("auth-email");
    ui.feedback(password, "กรุณากรอกรหัสผ่าน");
    expect(password.getAttribute("aria-describedby")).toBe("auth-password-error");
    expect(ui.all().filter(el => el.getAttribute("role") === "alert")).toHaveLength(1);
  }
  await ui.toggle();
  ui.feedback(password, "Enter your password.");
  await change(password);
  expect(password.hasAttribute("aria-invalid")).toBe(false);
  expect(password.hasAttribute("aria-describedby")).toBe(false);
  expect(ui.all().some(el => el.getAttribute("role") === "alert")).toBe(false);
  ui.noSubmission();
});

it("links both missing fields in the current language and keeps focus on the first invalid control", async () => {
  const ui = await signInScreen();
  const { email, password } = ui;
  const emailPopup = await invalid(email, "valueMissing");
  const passwordPopup = await invalid(password, "valueMissing");
  ui.feedback(email, "กรุณากรอกอีเมล");
  ui.feedback(password, "กรุณากรอกรหัสผ่าน");
  expect(emailPopup).toHaveBeenCalledOnce();
  expect(passwordPopup).toHaveBeenCalledOnce();
  expect(document.activeElement).toBe(email);
  await ui.toggle();
  ui.feedback(email, "Enter your email address.");
  ui.feedback(password, "Enter your password.");
  await change(email, "typeMismatch");
  ui.feedback(email, "Enter a valid email address.");
  await change(email);
  expect(email.hasAttribute("aria-describedby")).toBe(false);
  expect(email.hasAttribute("aria-invalid")).toBe(false);
  ui.feedback(password, "Enter your password.");
  await invalid(password, "valueMissing");
  expect(document.activeElement).toBe(password);
  await change(password);
  expect(password.hasAttribute("aria-invalid")).toBe(false);
  expect(password.hasAttribute("aria-describedby")).toBe(false);
  expect(ui.all().some(el => el.getAttribute("role") === "alert")).toBe(false);
  ui.noSubmission();
});

it("handles native email format feedback, leaves unknown failures native and clears on mode switch", async () => {
  const ui = await signInScreen();
  expect(await invalid(ui.email, "customError")).not.toHaveBeenCalled();
  expect(ui.email.hasAttribute("aria-invalid")).toBe(false);
  const popup = await invalid(ui.email, "typeMismatch");
  ui.feedback(ui.email, "กรุณากรอกอีเมลให้ถูกต้อง");
  expect(popup).toHaveBeenCalledOnce();
  await ui.toggle();
  ui.feedback(ui.email, "Enter a valid email address.");
  await invalid(ui.password, "valueMissing");
  await ui.click("auth-tab-signup");
  const notice = ui.get("signup-closed-notice");
  expect(notice.textContent).toContain("Invite-only installation");
  expect(ui.all().some(el => ["FORM", "INPUT"].includes(el.tagName))).toBe(false);
  await ui.toggle();
  expect(notice.textContent).toContain("เปิดรับเฉพาะผู้ได้รับเชิญ");
  const heading = ui.byId("auth-login-title");
  expect(heading.getAttribute("class")).toContain("text-balance");
  expect(heading.getAttribute("class")).toContain("wrap-anywhere");
  expect(elements(notice).find(el => el.tagName === "P")?.getAttribute("class")).toContain("text-[var(--ink)]!");
  await ui.click(elements(notice).find(el => el.tagName === "BUTTON")!);
  for (const id of ["auth-email", "auth-password"]) {
    expect(ui.byId(id).hasAttribute("aria-invalid")).toBe(false);
    expect(ui.byId(id).hasAttribute("aria-describedby")).toBe(false);
  }
  expect(ui.all().some(el => el.getAttribute("role") === "alert")).toBe(false);
  ui.noSubmission();
});

it("retains labeled native fields and keyboard submission semantics with scoped contrast and alignment", async () => {
  const ui = await signInScreen();
  const form = ui.all().find(el => el.tagName === "FORM")!;
  expect(form.hasAttribute("noValidate")).toBe(false);
  expect(form.hasAttribute("novalidate")).toBe(false);
  for (const [field, type, complete] of [[ui.email, "email", "username"], [ui.password, "password", "current-password"]] as const) {
    expect(field).toMatchObject({ type, name: type, value: "" });
    expect(field.hasAttribute("required")).toBe(true);
    expect(inputProps(field).autoComplete).toBe(complete);
    expect(ui.all().some(el => el.tagName === "LABEL" && el.getAttribute("for") === field.getAttribute("id"))).toBe(true);
    expect(field.getAttribute("class")).toContain("border-[var(--muted-ink)]!");
  }
  const button = ui.get("login-submit");
  expect(elements(form).filter(el => ["INPUT", "BUTTON"].includes(el.tagName))).toEqual([ui.email, ui.password, button]);
  expect(button.getAttribute("type")).toBe("submit");
  expect(button.hasAttribute("disabled")).toBe(false);
  expect(button.getAttribute("class")).toContain("justify-center");
  expect(ui.get("signin-session-note").getAttribute("class")).toContain("text-[var(--ink)]!");
  ui.noSubmission();
});
