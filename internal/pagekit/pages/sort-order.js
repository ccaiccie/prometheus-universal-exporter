  const textOrder = new Intl.Collator(undefined, {numeric: true, sensitivity: "base"}).compare;
  function markSorted(heads, sorted, down) {
    for (const head of heads) head.setAttribute("aria-sort", head === sorted ? (down ? "descending" : "ascending") : "none");
  }
