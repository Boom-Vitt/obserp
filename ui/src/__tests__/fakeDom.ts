// shortcut: tiny DOM shim (no jsdom/happy-dom in this package); enough for react-dom/client to mount a panel.
export class FakeNode {
  parentNode: FakeNode | null = null;
  childNodes: FakeNode[] = [];
  nodeValue: string | null = null;
  constructor(
    public nodeType: number,
    public nodeName: string,
    public ownerDocument: FakeDocument | null,
  ) {}
  get firstChild() {
    return this.childNodes[0] ?? null;
  }
  get lastChild() {
    return this.childNodes[this.childNodes.length - 1] ?? null;
  }
  get nextSibling(): FakeNode | null {
    const siblings = this.parentNode?.childNodes ?? [];
    return siblings[siblings.indexOf(this) + 1] ?? null;
  }
  appendChild(child: FakeNode) {
    return this.insertBefore(child, null);
  }
  insertBefore(child: FakeNode, ref: FakeNode | null) {
    child.parentNode?.removeChild(child);
    const i = ref ? this.childNodes.indexOf(ref) : -1;
    this.childNodes.splice(i < 0 ? this.childNodes.length : i, 0, child);
    child.parentNode = this;
    return child;
  }
  removeChild(child: FakeNode) {
    this.childNodes.splice(this.childNodes.indexOf(child), 1);
    child.parentNode = null;
    return child;
  }
  contains(node: FakeNode | null) {
    for (let n = node; n; n = n.parentNode) if (n === this) return true;
    return false;
  }
  addEventListener() {}
  removeEventListener() {}
  get textContent(): string {
    return this.nodeType === 3 ? (this.nodeValue ?? "") : this.childNodes.map((c) => c.textContent).join("");
  }
  set textContent(text: string) {
    if (this.nodeType === 3) {
      this.nodeValue = text;
      return;
    }
    this.childNodes.forEach((c) => (c.parentNode = null));
    this.childNodes = [];
    if (text) this.appendChild(this.ownerDocument!.createTextNode(text));
  }
}

export class FakeElement extends FakeNode {
  attrs = new Map<string, string>();
  style: Record<string, unknown> = { setProperty() {}, removeProperty() {} };
  options: unknown[] = [];
  constructor(tag: string, doc: FakeDocument | null, public namespaceURI = "http://www.w3.org/1999/xhtml") {
    super(1, tag.toUpperCase(), doc);
  }
  get tagName() {
    return this.nodeName;
  }
  setAttribute(k: string, v: unknown) {
    this.attrs.set(k, String(v));
  }
  getAttribute(k: string) {
    return this.attrs.get(k) ?? null;
  }
  hasAttribute(k: string) {
    return this.attrs.has(k);
  }
  focus() {
    if (this.ownerDocument) this.ownerDocument.activeElement = this;
  }
  removeAttribute(k: string) {
    this.attrs.delete(k);
  }
}

export class FakeDocument extends FakeNode {
  documentElement: FakeElement;
  head: FakeElement;
  body: FakeElement;
  activeElement: FakeElement | null = null;
  defaultView: unknown = null;
  constructor() {
    super(9, "#document", null);
    this.documentElement = this.appendChild(new FakeElement("html", this)) as FakeElement;
    this.head = this.documentElement.appendChild(new FakeElement("head", this)) as FakeElement;
    this.body = this.documentElement.appendChild(new FakeElement("body", this)) as FakeElement;
  }
  createElement(tag: string) {
    return new FakeElement(tag, this);
  }
  createElementNS(ns: string, tag: string) {
    return new FakeElement(tag, this, ns);
  }
  createTextNode(text: string) {
    const node = new FakeNode(3, "#text", this);
    node.nodeValue = text;
    return node;
  }
}

export function byTestId(root: FakeNode, id: string): FakeElement | null {
  for (const child of root.childNodes) {
    if (child instanceof FakeElement && child.getAttribute("data-testid") === id) return child;
    const hit = byTestId(child, id);
    if (hit) return hit;
  }
  return null;
}

// Let queued React and React Query work run; under fake timers, run the zero-delay timers without moving the clock.
export async function settle() {
  const { act } = await import("react");
  const { vi } = await import("vitest");
  for (let i = 0; i < 5; i++) await act(async () => (vi.isFakeTimers() ? vi.advanceTimersByTimeAsync(0) : new Promise((r) => setTimeout(r, 0))));
}

// The fake DOM has no event dispatch, so call the handler React attached to the element.
export async function fire(el: FakeElement, handler: "onChange" | "onSubmit" | "onClick" | "onToggle" | "onScroll", event: Record<string, unknown> = {}) {
  const { act } = await import("react");
  const key = Object.keys(el).find((k) => k.startsWith("__reactProps$"))!;
  const props = (el as unknown as Record<string, Record<string, (e: unknown) => void>>)[key];
  await act(async () => props[handler](event));
  await settle();
}
