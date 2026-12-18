(() => {
  "use strict";
  const $ = (id) => document.getElementById(id);
  const sidebar = $("sidebar"), backdrop = $("sidebar-backdrop"), menu = $("menu-btn"), main = $("main");
  if (!sidebar || !main) return;

  // The drawer: at phone width the sidebar opens over the page from the ☰
  // button; a tap on the backdrop, Esc or a pick closes it.
  function drawer(open) {
    sidebar.classList.toggle("open", open);
    if (backdrop) backdrop.classList.toggle("open", open);
    if (menu) menu.setAttribute("aria-expanded", String(open));
    if (open) {
      const first = sidebar.querySelector("a");
      if (first) first.focus();
    }
  }
  if (menu) menu.addEventListener("click", () => drawer(!sidebar.classList.contains("open")));
  if (backdrop) backdrop.addEventListener("click", () => drawer(false));
  sidebar.addEventListener("click", (event) => { if (event.target.closest("a")) drawer(false); });
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || !sidebar.classList.contains("open") || document.querySelector("dialog[open]")) return;
    drawer(false);
    if (menu) menu.focus();
  });

  // The skip link moves the focus to the content.
  const skip = document.querySelector(".skip-link");
  if (skip) skip.addEventListener("click", (event) => { event.preventDefault(); main.focus(); main.scrollIntoView(); });

  // "On this page": a link to each card of the page that has an id, by its
  // title. The page's refresh may add or take away a card, so the list is
  // made again when the content changes. The card in view is marked.
  const outline = $("page-outline"), outlineHead = $("page-outline-head");
  let watcher = null, made = "";
  function cards() {
    const out = [];
    for (const card of main.querySelectorAll("section.card[id], .card[id]")) {
      const title = card.querySelector(":scope > h2, :scope > .head h2, :scope > .head > h3, :scope > h3");
      if (!title || out.some((c) => c.card === card)) continue;
      // The title alone: a count beside it, or text for screen readers, is left out.
      const copy = title.cloneNode(true);
      for (const extra of copy.querySelectorAll(".count, .sr-only")) extra.remove();
      out.push({card, text: copy.textContent.trim()});
    }
    return out;
  }
  function mark(id) {
    for (const link of outline.querySelectorAll("a")) {
      if (link.hash === "#" + id) link.setAttribute("aria-current", "location");
      else link.removeAttribute("aria-current");
    }
  }
  function makeOutline() {
    if (!outline) return;
    const list = cards(), key = list.map((c) => c.card.id + "\u0000" + c.text).join("\u0001");
    if (key === made) return;
    made = key;
    outline.replaceChildren(...list.map(({card, text}) => {
      const link = document.createElement("a");
      link.href = "#" + card.id;
      link.textContent = text;
      return link;
    }));
    count = list.length;
    fit();
    if (watcher) watcher.disconnect();
    if (!("IntersectionObserver" in window) || list.length === 0) return;
    const seen = new Map();
    watcher = new IntersectionObserver((entries) => {
      for (const entry of entries) seen.set(entry.target.id, entry.isIntersecting);
      if (picked) return;
      const first = list.find((c) => seen.get(c.card.id));
      if (first) mark(first.card.id);
    }, {rootMargin: "-60px 0px -50% 0px"});
    for (const {card} of list) watcher.observe(card);
  }
  // A section picked in the outline stays marked, even when it is near the
  // page's end and cannot scroll to the top, until the reader scrolls.
  let picked = "";
  // The outline shows only where it helps: two sections or more, on a page
  // longer than the window; a page that fits has nothing to scroll to.
  let count = 0;
  function fit() {
    if (!outline) return;
    const hide = count < 2 || document.documentElement.scrollHeight <= innerHeight + 40;
    outline.hidden = hide;
    if (outlineHead) outlineHead.hidden = hide;
  }
  addEventListener("resize", fit);
  addEventListener("load", fit);
  if (outline) outline.addEventListener("click", (event) => {
    const link = event.target.closest("a");
    if (!link) return;
    picked = link.hash.slice(1);
    mark(picked);
  });
  const unpick = () => { picked = ""; };
  for (const type of ["wheel", "touchmove"]) addEventListener(type, unpick, {passive: true});
  addEventListener("keydown", (event) => { if (["ArrowUp", "ArrowDown", "PageUp", "PageDown", "Home", "End", " "].includes(event.key) && !event.target.closest("input, textarea, [role=combobox]")) unpick(); });
  makeOutline();
  let pending = 0;
  new MutationObserver(() => {
    if (pending) return;
    pending = requestAnimationFrame(() => { pending = 0; makeOutline(); fit(); });
  }).observe(main, {childList: true, subtree: true});

  // The command palette: ⌘K or Ctrl+K finds every page, view and endpoint
  // that the top bar and the sidebar link, as one types. ↑ and ↓ move,
  // Enter opens, Esc closes and gives the focus back.
  if (typeof HTMLDialogElement !== "function") return;
  const palette = document.createElement("dialog");
  palette.className = "palette";
  palette.setAttribute("aria-label", "Go to a page");
  const input = document.createElement("input");
  input.type = "search";
  input.placeholder = "Go to a page, a view or an endpoint";
  input.setAttribute("aria-label", "Go to a page, a view or an endpoint");
  input.setAttribute("role", "combobox");
  input.setAttribute("aria-controls", "palette-list");
  input.setAttribute("aria-expanded", "true");
  input.autocomplete = "off";
  input.spellcheck = false;
  const list = document.createElement("ul");
  list.id = "palette-list";
  list.setAttribute("role", "listbox");
  const foot = document.createElement("div");
  foot.className = "palette-foot";
  foot.textContent = "↑ ↓ to move, Enter to open, Esc to close";
  palette.append(input, list, foot);
  document.body.append(palette);
  let items = [], shown = [], at = 0;
  function gather() {
    const out = [];
    const add = (link, group) => {
      const text = link.textContent.trim();
      if (text && link.href && !out.some((i) => i.href === link.href)) out.push({text, href: link.href, group});
    };
    for (const link of document.querySelectorAll("header.top .chips a")) add(link, "Page");
    for (const block of sidebar.querySelectorAll("[data-group]")) {
      for (const link of block.querySelectorAll("a")) add(link, block.dataset.group);
    }
    for (const link of document.querySelectorAll("header.top .top-controls a")) add(link, "Link");
    return out;
  }
  function draw() {
    const needle = input.value.trim().toLowerCase();
    shown = items.filter((i) => (i.text + " " + i.group).toLowerCase().includes(needle));
    at = Math.min(at, Math.max(shown.length - 1, 0));
    list.replaceChildren(...shown.map((item, i) => {
      const li = document.createElement("li");
      li.id = "palette-" + i;
      li.setAttribute("role", "option");
      li.setAttribute("aria-selected", String(i === at));
      const name = document.createElement("span");
      name.textContent = item.text;
      const group = document.createElement("span");
      group.className = "group";
      group.textContent = item.group;
      li.append(name, group);
      li.addEventListener("click", () => go(item));
      return li;
    }));
    if (shown.length) input.setAttribute("aria-activedescendant", "palette-" + at);
    else input.removeAttribute("aria-activedescendant");
    const active = list.children[at];
    if (active) active.scrollIntoView({block: "nearest"});
  }
  function go(item) {
    palette.close();
    location.href = item.href;
  }
  function open() {
    items = gather();
    input.value = "";
    at = 0;
    draw();
    palette.showModal();
    input.focus();
  }
  input.addEventListener("input", () => { at = 0; draw(); });
  input.addEventListener("keydown", (event) => {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (shown.length) at = (at + (event.key === "ArrowDown" ? 1 : shown.length - 1)) % shown.length;
      draw();
    } else if (event.key === "Enter" && shown[at]) {
      event.preventDefault();
      go(shown[at]);
    }
  });
  palette.addEventListener("click", (event) => { if (event.target === palette) palette.close(); });
  document.addEventListener("keydown", (event) => {
    if (event.key.toLowerCase() !== "k" || !(event.metaKey || event.ctrlKey) || event.altKey) return;
    event.preventDefault();
    if (palette.open) palette.close();
    else if (!document.querySelector("dialog[open]")) open();
  });
})();
