const HIDE_AFTER_MS = 10_000;
const card = document.querySelector(".reminder-card");
const textEl = document.getElementById("reminderText");
let hideTimer = 0;

function callHost(method, ...args) {
  if (window.mygo && typeof window.mygo.call === "function") {
    return window.mygo.call("Mascot." + method, ...args);
  }
  return Promise.resolve(null);
}

function onHost(name, fn) {
  if (window.mygo && typeof window.mygo.on === "function") {
    return window.mygo.on(name, fn);
  }
  return () => {};
}

function render(text) {
  textEl.textContent = text || "";
  const height = Math.ceil(card.offsetHeight);
  void callHost("ShowReminderBubbleReady", height).catch(() => {});
  if (hideTimer) window.clearTimeout(hideTimer);
  hideTimer = window.setTimeout(() => {
    void callHost("CloseReminderBubble").catch(() => {});
  }, HIDE_AFTER_MS);
}

async function boot() {
  const text = await callHost("GetReminderText").catch(() => "");
  render(text || "");
  onHost("reminder-bubble", (payload) => render(payload));
}

void boot();
