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
