  function localTimes(root) {
    const now = Date.now(), today = new Date(now).toDateString();
    const local = (ms) => {
      const d = new Date(ms);
      return d.toDateString() === today ? d.toLocaleTimeString() : d.toLocaleString();
    };
    const utc = (ms) => new Date(ms).toISOString().replace("T", " ").replace(/\.\d+Z$/, " UTC");
    const span = (ms) => {
      let s = Math.round(Math.abs(ms) / 1000), out = "";
      const h = Math.floor(s / 3600), m = Math.floor(s % 3600 / 60);
      s %= 60;
      if (h) out += h + "h";
      if (m) out += m + "m";
      if (s || !out) out += s + "s";
      return out;
    };
    const relative = (ms) => ms <= now ? span(now - ms) + " ago" : "in " + span(ms - now);
    for (const t of root.querySelectorAll("time[datetime]")) {
      const at = t.getAttribute("datetime"), ms = Date.parse(at);
      if (Number.isNaN(ms) || t.closest("#as-of")) continue;
      if (t.classList.contains("ago")) {
        t.title = (t.dataset.note ? t.dataset.note + "; " : "") + local(ms) + " (" + utc(ms) + ")";
      } else {
        t.textContent = local(ms);
        t.title = utc(ms) + ", " + relative(ms);
      }
    }
    for (const mark of root.querySelectorAll("[data-at]")) {
      const at = mark.getAttribute("data-at"), ms = Date.parse(at);
      // An SVG <title> is its parent's tooltip, as its text.
      const tip = mark.localName === "title" ? "textContent" : "title";
      if (Number.isNaN(ms) || !mark[tip].startsWith(at)) continue;
      mark[tip] = local(ms) + " (" + utc(ms) + ")" + mark[tip].slice(at.length);
    }
  }
