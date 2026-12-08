// @concord-file
// @concord-implements docs/feature/interface-interactions/ui.md#soft-keyboard
//
// Soft-keyboard support for touch devices. Chrome honours
// `interactive-widget=resizes-content` and shrinks the layout viewport, but iOS
// Safari keeps it and only shrinks the visual viewport. This module covers both:
// it publishes the visual viewport as CSS variables (dialogs centre in it), marks
// the document while a text field is focused (the fixed player steps aside) and
// scrolls the focused field — and its form's submit button when both fit — into
// the visible area.

const TEXT_INPUT_EXCLUDED = new Set([
  "button",
  "checkbox",
  "color",
  "file",
  "hidden",
  "image",
  "radio",
  "range",
  "reset",
  "submit",
]);

export function isTextEntry(element: Element | null): element is HTMLElement {
  if (!(element instanceof HTMLElement)) return false;
  if (element instanceof HTMLInputElement) return !TEXT_INPUT_EXCLUDED.has(element.type);
  if (element instanceof HTMLTextAreaElement || element instanceof HTMLSelectElement) return true;
  return element.isContentEditable;
}

function scrollParent(element: HTMLElement): HTMLElement | null {
  for (let node = element.parentElement; node; node = node.parentElement) {
    const { overflowY } = getComputedStyle(node);
    if ((overflowY === "auto" || overflowY === "scroll") && node.scrollHeight > node.clientHeight)
      return node;
  }
  return null;
}

// Positive when `rect` reaches below `bottom`, negative when above `top`, else 0.
function overshoot(rect: DOMRect, top: number, bottom: number, gap: number) {
  if (rect.bottom + gap > bottom) return rect.bottom + gap - bottom;
  if (rect.top - gap < top) return rect.top - gap - top;
  return 0;
}

// Keeps the focused field visible; when the form's submit button fits on the same
// screen it is revealed too, so the user can finish without dismissing the keyboard.
export function revealFocusedField(field: HTMLElement, viewport = window.visualViewport) {
  if (!viewport) return;
  const gap = 12;
  let top = viewport.offsetTop;
  let bottom = viewport.offsetTop + viewport.height;
  const container = scrollParent(field);
  if (container) {
    const box = container.getBoundingClientRect();
    top = Math.max(top, box.top);
    bottom = Math.min(bottom, box.bottom);
  }
  const fieldRect = field.getBoundingClientRect();
  const submit = field
    .closest("form")
    ?.querySelector<HTMLElement>('button[type="submit"], input[type="submit"]');
  const submitRect = submit?.getBoundingClientRect();
  const target =
    submitRect &&
    submitRect.bottom >= fieldRect.top &&
    submitRect.bottom - fieldRect.top + gap * 2 <= bottom - top
      ? new DOMRect(
          fieldRect.left,
          fieldRect.top,
          fieldRect.width,
          submitRect.bottom - fieldRect.top,
        )
      : fieldRect;
  const delta = overshoot(target, top, bottom, gap);
  if (!delta) return;
  if (container) container.scrollBy({ top: delta, behavior: "instant" });
  else window.scrollBy({ top: delta, behavior: "instant" });
}

export function installMobileViewport(win: Window = window) {
  const root = win.document.documentElement;
  const viewport = win.visualViewport;
  const coarse = win.matchMedia("(pointer: coarse)");
  let frame = 0;
  let settle = 0;

  const focused = () => {
    const active = win.document.activeElement;
    return coarse.matches && isTextEntry(active) ? active : null;
  };
  const publish = () => {
    frame = 0;
    const field = focused();
    if (!field || !viewport) {
      delete root.dataset.keyboard;
      root.style.removeProperty("--visual-viewport-top");
      root.style.removeProperty("--visual-viewport-height");
      return;
    }
    root.dataset.keyboard = "open";
    root.style.setProperty("--visual-viewport-top", `${viewport.offsetTop}px`);
    root.style.setProperty("--visual-viewport-height", `${viewport.height}px`);
  };
  const schedule = () => {
    if (!frame) frame = win.requestAnimationFrame(publish);
  };
  const reveal = () => {
    win.clearTimeout(settle);
    // Wait for the keyboard animation and the browser's own focus scrolling.
    settle = win.setTimeout(() => {
      const field = focused();
      if (field) revealFocusedField(field, viewport);
    }, 120);
  };
  const onFocusIn = () => {
    schedule();
    if (focused()) reveal();
  };
  const onFocusOut = () => {
    // Focus may be moving to another field; read the result after the move.
    win.setTimeout(schedule, 0);
  };
  const onResize = () => {
    schedule();
    if (focused()) reveal();
  };

  win.document.addEventListener("focusin", onFocusIn);
  win.document.addEventListener("focusout", onFocusOut);
  viewport?.addEventListener("resize", onResize);
  viewport?.addEventListener("scroll", schedule);
  return () => {
    win.document.removeEventListener("focusin", onFocusIn);
    win.document.removeEventListener("focusout", onFocusOut);
    viewport?.removeEventListener("resize", onResize);
    viewport?.removeEventListener("scroll", schedule);
    if (frame) win.cancelAnimationFrame(frame);
    win.clearTimeout(settle);
    delete root.dataset.keyboard;
    root.style.removeProperty("--visual-viewport-top");
    root.style.removeProperty("--visual-viewport-height");
  };
}
