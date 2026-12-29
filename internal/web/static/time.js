// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

const container = document.querySelector("[data-relative]");
const relative = container.dataset.relative === "true";
const units = [
  [31536000, "年"], [2592000, "个月"], [86400, "天"],
  [3600, "小时"], [60, "分钟"], [1, "秒"]
];
const pad = n => String(n).padStart(2, "0");

function localTime(d) {
  const day = [d.getFullYear(), pad(d.getMonth() + 1), pad(d.getDate())].join("-");
  return day + " " + [d.getHours(), d.getMinutes(), d.getSeconds()].map(pad).join(":");
}

function ago(d, now) {
  const seconds = Math.abs(now - d) / 1000;
  if (seconds < 10) return "刚刚";
  const [size, unit] = units.find(([size]) => seconds >= size);
  return `${Math.floor(seconds / size)} ${unit}${now >= d ? "前" : "后"}`;
}

export function formatTimes(root) {
  const now = Date.now();
  for (const el of root.querySelectorAll("time[datetime]")) {
    const date = new Date(el.dateTime);
    if (Number.isNaN(date.getTime())) continue;
    const full = localTime(date);
    el.title = full;
    const label = relative ? ago(date, now) : full;
    if (el.textContent !== label) el.textContent = label;
  }
}

formatTimes(container);
if (relative) {
  const updateVisible = () => {
    if (!document.hidden) formatTimes(container);
  };
  setInterval(updateVisible, 30_000);
  document.addEventListener("visibilitychange", updateVisible);
  window.addEventListener("pageshow", event => {
    if (event.persisted) formatTimes(container);
  });
}
