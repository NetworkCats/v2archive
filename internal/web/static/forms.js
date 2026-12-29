// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

const dialog = document.createElement("dialog");
dialog.className = "verification";
const progress = document.getElementById("search-progress");
let widget;
let pending;
let sourceForm;

function renderWidget() {
  const field = (dialog.open ? dialog : document).querySelector(".cf-turnstile");
  if (!field || widget !== undefined) return;
  const form = field.closest("form");
  if (!window.turnstile) {
    setTimeout(() => {
      if (field.isConnected && !window.turnstile) field.textContent = "无法加载验证，请检查网络后重试。";
    }, 12000);
    return;
  }

  field.replaceChildren();
  const { sitekey, action, theme } = field.dataset;
  widget = window.turnstile.render(field, {
    sitekey, action, theme, size: "flexible",
    callback(token) {
      if (!field.isConnected) return;
      const data = new URLSearchParams(new FormData(form));
      data.set("cf-turnstile-response", token);
      queueMicrotask(() => {
        if (field.isConnected) submit(form, data);
      });
    }
  });
}

function clearWidget() {
  if (widget !== undefined) window.turnstile.remove(widget);
  widget = undefined;
}

function showDialog(form, challenge) {
  clearWidget();
  // Only the server-rendered verification form arrives as HTML.
  if (challenge) dialog.innerHTML = challenge;
  else dialog.replaceChildren(progress.content.cloneNode(true));
  dialog.setAttribute("aria-label", dialog.querySelector("h1").textContent);
  if (!dialog.open) {
    sourceForm = form;
    document.body.append(dialog);
    dialog.showModal();
  }
  renderWidget();
}

function dismiss() {
  pending?.abort();
  clearWidget();
  dialog.close();
  dialog.remove();
  sourceForm = undefined;
}

function report(form, text) {
  if (form.getAttribute("action") === "/search") {
    form = sourceForm ?? form;
    dismiss();
  }
  const error = document.createElement("p");
  error.setAttribute("role", "alert");
  error.textContent = text;
  form.after(error);
  error.scrollIntoView({ block: "nearest" });
}

dialog.addEventListener("click", event => {
  if (!event.target.closest("[data-cancel]")) return;
  event.preventDefault();
  dismiss();
});
dialog.addEventListener("cancel", dismiss);
window.addEventListener("pagehide", dismiss);
window.addEventListener("pageshow", event => {
  if (event.persisted) renderWidget();
});
document.getElementById("turnstile-api")?.addEventListener("load", renderWidget);
renderWidget();

document.addEventListener("submit", event => {
  const form = event.target;
  if (event.defaultPrevented || form.method !== "post") return;
  event.preventDefault();
  submit(form, new URLSearchParams(new FormData(form, event.submitter)));
});

async function submit(form, data) {
  if (pending) return;
  const action = form.getAttribute("action");
  const search = action === "/search" && progress;
  if (form.nextElementSibling?.matches('[role="alert"]')) form.nextElementSibling.remove();
  form.ariaBusy = "true";
  pending = new AbortController();
  const { signal } = pending;
  // Avoid flashing the loader before a quick challenge response.
  const timer = search ? setTimeout(() => showDialog(form), data.has("verify") ? 0 : 200) : undefined;
  try {
    const result = await fetch(`/api${action}`, {
      method: "POST", body: data, cache: "no-store", redirect: "error", signal
    });
    const reply = await result.json();
    signal.throwIfAborted();
    if (reply.location) {
      if (action === "/go/flamewar" || action.startsWith("/t/")) {
        // A fragment-only navigation would leave the verification page in place.
        if (reply.location === location.pathname + location.search) location.reload();
        else location.replace(reply.location + location.hash);
      } else location.assign(reply.location);
    } else if (reply.challenge) {
      showDialog(form, reply.challenge);
    } else {
      report(form, reply.message || "请求失败，请稍后重试。");
    }
  } catch {
    if (!signal.aborted) report(form, "请求失败，请检查网络后重试。");
  } finally {
    clearTimeout(timer);
    pending = undefined;
    form.ariaBusy = null;
  }
}
