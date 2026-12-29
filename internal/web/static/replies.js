// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

const box = document.querySelector("#replies .box");
const threaded = box.classList.contains("threaded");
const rows = [];

// A subtree occupies the next N rows, even beyond the indentation limit.
function collect(root) {
  for (const el of root.querySelectorAll(".reply")) {
    const button = el.querySelector(".branch-toggle");
    rows.push({ el, button, count: Number(el.dataset.descendants) });
    if (button) button.hidden = false;
  }
}

function update() {
  let end = -1;
  for (const [index, { el, button, count }] of rows.entries()) {
    el.hidden = index <= end;
    if (!button) continue;
    const collapsed = button.ariaExpanded === "false";
    if (collapsed) end = Math.max(end, index + count);
    button.ariaLabel = `${collapsed ? "展开" : "收起"} ${count} 条回复`;
  }
}

if (threaded) {
  collect(box);
  box.addEventListener("click", event => {
    const button = event.target.closest(".branch-toggle");
    if (!button) return;
    button.ariaExpanded = String(button.ariaExpanded === "false");
    update();
  });

  window.addEventListener("hashchange", () => {
    const target = rows.findIndex(row => `#${row.el.id}` === location.hash);
    if (target < 0 || !rows[target].el.hidden) return;
    for (let i = 0; i < target; i++) {
      const { button, count } = rows[i];
      if (button && i + count >= target) button.ariaExpanded = "true";
    }
    update();
    rows[target].el.scrollIntoView();
  });
}

export function appendReplies(pager, fragment) {
  if (threaded) collect(fragment);
  pager.replaceWith(fragment);
}
