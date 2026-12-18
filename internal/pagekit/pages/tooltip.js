// The pages' own tooltip, in OTEL SwissKnife's style, in place of the
// browser's: a small card above what the pointer rests on, or what the
// keyboard focuses, with its title, or an SVG shape's <title>. The title
// is taken off while the card shows, so the browser does not show its own
// as well, and put back when it hides. Without JavaScript, and on a touch
// screen, the browser's own tooltip stays.
(() => {
  "use strict";
  const tip = document.createElement("div");
  tip.className = "tooltip";
  tip.setAttribute("role", "tooltip");
  tip.id = "page-tooltip";
  tip.hidden = true;
  document.body.append(tip);
  let shown = null, timer = 0;

  const find = (start) => {
    for (let e = start; e instanceof Element && e !== document.body; e = e.parentElement) {
      if (e === tip || e.closest(".listbox, dialog.palette")) return null;
      if (e.getAttribute("title")) return { el: e, text: e.getAttribute("title") };
      if (e instanceof SVGElement) {
        const title = [...e.children].find((c) => c.localName === "title");
        if (title && title.textContent.trim()) return { el: e, title, text: title.textContent };
      }
    }
    return null;
  };
  const hide = () => {
    clearTimeout(timer);
    if (!shown) return;
    const { el, title, text } = shown;
    // A title a script changed while the card showed is kept.
    if (title) { if (title.textContent === "") title.textContent = text; }
    else if (!el.hasAttribute("title")) el.setAttribute("title", text);
    el.removeAttribute("aria-describedby");
    tip.hidden = true;
    shown = null;
  };
  const show = (found) => {
    hide();
    shown = found;
    if (found.title) found.title.textContent = "";
    else found.el.removeAttribute("title");
    found.el.setAttribute("aria-describedby", tip.id);
    tip.textContent = found.text;
    tip.hidden = false;
    const r = found.el.getBoundingClientRect(), w = tip.offsetWidth, h = tip.offsetHeight;
    tip.style.left = Math.max(8, Math.min(r.left + r.width / 2 - w / 2, innerWidth - w - 8)) + "px";
    tip.style.top = (r.top - h - 6 >= 8 ? r.top - h - 6 : r.bottom + 6) + "px";
  };

  document.addEventListener("pointerover", (event) => {
    if (event.pointerType !== "mouse") return;
    const found = find(event.target);
    if (!found || (shown && shown.el === found.el)) return;
    hide();
    timer = setTimeout(() => { if (found.el.isConnected) show(found); }, 350);
  });
  document.addEventListener("pointerout", (event) => {
    if (event.pointerType !== "mouse") return;
    const into = event.relatedTarget;
    if (shown && into instanceof Node && shown.el.contains(into)) return;
    if (!shown && into instanceof Node && find(into)) return;
    hide();
  });
  document.addEventListener("focusin", (event) => {
    const el = event.target;
    if (!(el instanceof Element) || !el.matches(":focus-visible")) return;
    const found = find(el);
    if (found && found.el === el) show(found);
  });
  document.addEventListener("focusout", hide);
  document.addEventListener("pointerdown", hide);
  document.addEventListener("keydown", (event) => { if (event.key === "Escape" && shown) hide(); });
  addEventListener("scroll", hide, true);
})();
