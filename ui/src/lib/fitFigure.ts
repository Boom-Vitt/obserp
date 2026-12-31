/** Measure the rendered value, including currency glyphs, without changing its text. */
export function fitFigure(node: HTMLElement | null) {
  if (!node || typeof ResizeObserver === "undefined") return;
  node.setAttribute("data-fit-figure", "");
  const original = node.style.fontSize;
  let width = 0;
  let frame = 0;
  const fit = () => {
    if (!node.clientWidth) {
      width = 0;
      return;
    }
    node.style.fontSize = original;
    const font = parseFloat(getComputedStyle(node).fontSize);
    const range = document.createRange();
    range.selectNodeContents(node);
    const caption = node.querySelector("small");
    if (caption) range.setEndBefore(caption);
    const natural = range.getBoundingClientRect().width;
    // Reserve room for the value at a readable minimum before shrinking its font.
    const minimum = Math.ceil(natural * 14 / font) + 2;
    const card = node.closest<HTMLElement>(".cl-metric-card");
    card?.style.setProperty("--figure-width", minimum + "px");
    node.toggleAttribute("data-wide-figure", minimum > 125);
    width = node.clientWidth;
    const room = node.getBoundingClientRect().width;
    if (natural > room - 1) {
      const zoom = Math.max(1, room / width);
      node.style.fontSize = Math.max(14 / zoom, Math.floor(font * (room - 1) / natural * 10) / 10) + "px";
    }
  };
  const resize = new ResizeObserver(() => {
    if (node.clientWidth !== width) {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(fit);
    }
  });
  const text = new MutationObserver(fit);
  resize.observe(node);
  text.observe(node, { childList: true, characterData: true, subtree: true });
  document.fonts.addEventListener("loadingdone", fit);
  fit();
  return () => {
    node.removeAttribute("data-fit-figure");
    node.removeAttribute("data-wide-figure");
    cancelAnimationFrame(frame);
    resize.disconnect();
    text.disconnect();
    document.fonts.removeEventListener("loadingdone", fit);
    node.style.fontSize = original;
  };
}
