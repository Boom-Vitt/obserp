import { act, type ReactNode } from "react";
import { afterEach, vi } from "vitest";
import { resetChatStreamStore } from "../components/ai/chatStreamStore";
import { FakeElement, fire } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useNavigate: () => async () => {},
  useSearch: () => ({}),
}));

afterEach(async () => {
  await act(async () => resetChatStreamStore());
});

export async function mountBotUi(
  view: ReactNode,
  api: (url: string, init: RequestInit) => Response | undefined = () => undefined,
  setup?: () => void,
) {
  const ui = await mountAiPage(
    view,
    (url, init) => api(url, init ?? {}) ?? json(url.includes("kb/") ? [] : { items: [] }),
    () => {
      Object.assign(FakeElement.prototype, { scrollTo() {} });
      setup?.();
    },
  );
  const doc = ui.container.ownerDocument!;
  const tags = (name: string) => elements(ui.container).filter((n) => n.tagName === name);
  const change = (id: string, value: string) => fire(ui.get(id), "onChange", { target: { value } });
  return { ...ui, doc, tags, change };
}

export function microphone() {
  Object.assign(navigator, { mediaDevices: { getUserMedia: async () => ({ getTracks: () => [] }) } });
  vi.stubGlobal(
    "MediaRecorder",
    class {
      static isTypeSupported() {
        return true;
      }
      state = "recording";
      onstop = () => {};
      ondataavailable = (_e: { data: Blob }) => {};
      start() {
        this.ondataavailable({ data: new Blob(["a".repeat(2048)]) });
      }
      stop() {
        this.state = "inactive";
        this.onstop();
      }
    },
  );
}
