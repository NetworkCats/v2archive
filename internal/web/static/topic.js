// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

import { appendReplies } from "./replies.js";
import { formatTimes } from "./time.js";

const replies = document.querySelector("#replies .box");
const topPager = replies.querySelector(".pager");

function stopAppending(pager) {
  const notice = document.getElementById("replies-changed").content.cloneNode(true);
  notice.querySelector("button").addEventListener("click", () => location.reload());
  pager.replaceWith(notice);
}

function syncHeader(meta, following) {
  replies.dataset.count = meta.count;
  replies.querySelector("[data-reply-count]").textContent = meta.count + " 条回复";
  if (replies.dataset.pages === meta.pages) return;
  // Retain the starting page, its arrows and any in-progress jump input.
  const numbers = following.querySelector(".numbers").cloneNode(true);
  numbers.querySelector("[aria-current]").removeAttribute("aria-current");
  numbers.querySelectorAll("a")[Number(topPager.dataset.page) - 1].setAttribute("aria-current", "page");
  topPager.querySelector(".numbers").replaceWith(numbers);
  topPager.querySelector(".jump input").max = meta.pages;
  topPager.querySelector(".pages").textContent = following.querySelector(".pages").textContent;
  replies.dataset.pages = meta.pages;
}

const observer = new IntersectionObserver(async ([entry]) => {
  if (!entry.isIntersecting) return;
  observer.disconnect();
  const pager = entry.target;
  const next = pager.querySelector('a[rel="next"]');
  pager.setAttribute("aria-busy", "true");
  try {
    const response = await fetch(replies.dataset.replies + next.search);
    if (!response.ok) return;
    const template = document.createElement("template");
    template.innerHTML = await response.text();
    const fragment = template.content;
    if (fragment.querySelector(".cf-turnstile")) {
      location.assign(next.href);
      return;
    }
    const marker = fragment.querySelector("template[data-page]");
    if (!marker) {
      // The requested page may no longer exist.
      stopAppending(pager);
      return;
    }
    const meta = marker.dataset;
    marker.remove();
    if (Number(meta.page) !== Number(pager.dataset.page) + 1) return;
    if (meta.settings !== replies.dataset.settings ||
        Number(meta.count) < Number(replies.dataset.count) || Number(meta.pages) < Number(replies.dataset.pages)) {
      stopAppending(pager);
      return;
    }
    const following = fragment.querySelector(".pager");
    if (!following || following.dataset.page !== meta.page) return;
    syncHeader(meta, following);
    formatTimes(fragment);
    appendReplies(pager, fragment);
    if (meta.incomplete === undefined) observeNext();
  } catch {
    // Manual navigation remains usable on a failed request.
  } finally {
    pager.removeAttribute("aria-busy");
  }
}, { rootMargin: "250px 0px" });

function observeNext() {
  const last = replies.lastElementChild;
  if (last.matches(".pager") && last.querySelector('a[rel="next"]')) observer.observe(last);
}
observeNext();
