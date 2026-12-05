const CAPTURE_BACKGROUNDS = {
  green: "#00ff00",
  blue: "#0000ff",
  magenta: "#ff00ff",
};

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

function mixHex(a, b, t) {
  const pa = parseInt(a.slice(1), 16);
  const pb = parseInt(b.slice(1), 16);
  const channel = (shift) =>
    Math.round(((pa >> shift) & 255) * (1 - t) + ((pb >> shift) & 255) * t);
  return `#${[channel(16), channel(8), channel(0)]
    .map((v) => v.toString(16).padStart(2, "0"))
    .join("")}`;
}

function luminance(hex) {
  const n = parseInt(hex.slice(1), 16);
  const r = (n >> 16) & 255;
  const g = (n >> 8) & 255;
  const b = n & 255;
  return (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;
}

function buildCoatPalette(cat) {
  const fur = cat.fur;
  const lum = luminance(fur);
  const pale = lum > 0.78;
  const line = lum < 0.2
    ? mixHex(fur, "#b5b1a2", 0.6)
    : lum > 0.8
      ? mixHex(fur, "#8a8676", 0.75)
      : mixHex(fur, "#1c1a16", 0.5);
  const stripe = mixHex(fur, "#1c1a16", 0.28);
  const whisker = lum > 0.7 ? "#b5b1a2" : "#f4f4ee";
  const inner = mixHex(fur, "#f2b9b0", pale ? 0.65 : 0.45);
  const base = {
    pattern: cat.pattern,
    fur,
    patch: cat.patch,
    line,
    eye: cat.eye,
    eye2: cat.eye2 || cat.eye,
    whisker,
    whiskerOut: line,
    stripe,
    inner,
    spots: Array.isArray(cat.spots) ? cat.spots : [],
  };
  switch (cat.pattern) {
    case "solid":
      return { ...base, patch: fur, stripe: fur };
    case "tabby":
      return { ...base, pattern: "tabby" };
    case "calico":
      return {
        ...base,
        patch: fur,
        patchA: cat.patch,
        patchB: cat.accent,
        tail: cat.accent,
        stripe: fur,
      };
    default:
      return { ...base, pattern: "bicolor" };
  }
}

class CatAudio {
  constructor() {
    this.ctx = null;
    this.enabled = true;
    this.graphReady = false;
    this.master = null;
    this.buffer = null;
    this.source = null;
    this.loading = null;
    this.current = 0;
  }

  setEnabled(enabled) {
    this.enabled = enabled;
    if (!enabled) this.setPurrIntensity(0);
  }

  ensureGraph() {
    if (!this.enabled) return false;
    if (!this.ctx) {
      const AC = window.AudioContext || window.webkitAudioContext;
      if (!AC) return false;
      this.ctx = new AC();
    }
    if (this.ctx.state === "suspended") {
      this.ctx.resume().catch(() => {});
    }
    if (this.graphReady) {
      if (!this.buffer && !this.loading) this.loading = this.loadBuffer();
      return true;
    }
    const master = this.ctx.createGain();
    master.gain.value = 0;
    master.connect(this.ctx.destination);
    this.master = master;
    this.graphReady = true;
    this.loading = this.loadBuffer();
    return true;
  }

  async loadBuffer() {
    const ctx = this.ctx;
    if (!ctx) return;
    try {
      const response = await fetch("/audio/purring-cat.mp3");
      if (!response.ok) throw new Error("purring audio unavailable");
      this.buffer = await ctx.decodeAudioData(await response.arrayBuffer());
      if (this.current > 0.01) this.startSource();
    } catch {
      this.buffer = null;
    } finally {
      this.loading = null;
    }
  }

  startSource() {
    if (this.source || !this.ctx || !this.master || !this.buffer) return;
    const source = this.ctx.createBufferSource();
    source.buffer = this.buffer;
    source.loop = true;
    source.connect(this.master);
    source.start();
    this.source = source;
  }

  setPurrIntensity(intensity) {
    const target = this.enabled ? Math.max(0, Math.min(1, intensity)) : 0;
    if (target <= 0.01 && !this.graphReady) return;
    if (Math.abs(target - this.current) < 0.005) return;
    this.current = target;
    if (target > 0.01 && !this.ensureGraph()) return;
    if (!this.ctx || !this.master) return;
    if (target > 0.01 && this.ctx.state === "suspended") {
      this.ctx.resume().catch(() => {});
    }
    if (target > 0.01) this.startSource();
    const now = this.ctx.currentTime;
    this.master.gain.setTargetAtTime(target * 0.55, now, target > 0.01 ? 0.14 : 0.22);
  }
}

const catAudio = new CatAudio();

function resolveSpeechLanguage(setting) {
  if (setting && setting !== "auto") return setting;
  const nav = (navigator.language || "zh-CN").toLowerCase();
  if (nav.startsWith("zh")) {
    return /hant|tw|hk|mo/.test(nav) ? "zh-TW" : "zh-CN";
  }
  return "en";
}

class ReminderController {
  constructor(onFire) {
    this.onFire = onFire;
    this.timer = null;
    this.language = "zh-CN";
  }

  configure(enabled, text, intervalMinutes, language) {
    this.stop();
    this.language = resolveSpeechLanguage(language);
    if (!enabled) return;
    const minutes = Number.isFinite(intervalMinutes) ? Math.max(1, Math.floor(intervalMinutes)) : 1;
    const trimmed = (text || "").trim();
    const intervalMs = minutes * 60_000;
    const schedule = () => {
      this.timer = window.setTimeout(() => {
        try {
          if (trimmed) {
            if (this.onFire) this.onFire(trimmed);
            this.speak(trimmed);
          }
        } finally {
          schedule();
        }
      }, intervalMs);
    };
    schedule();
  }

  stop() {
    if (this.timer !== null) {
      window.clearTimeout(this.timer);
      this.timer = null;
    }
  }

  speak(text) {
    if (!text || !window.speechSynthesis) return;
    const synth = window.speechSynthesis;
    const utterance = new SpeechSynthesisUtterance(text);
    utterance.lang = this.language;
    // Prefer local installed voices so reminder text never leaves the machine.
    const voices = synth.getVoices().filter((voice) => voice.localService);
    const exact = this.language.toLowerCase();
    const family = exact.slice(0, 2);
    const chosen = voices.find((v) => v.lang.toLowerCase().startsWith(exact))
      || voices.find((v) => v.lang.toLowerCase().startsWith(family))
      || null;
    if (chosen) utterance.voice = chosen;
    synth.cancel();
    synth.speak(utterance);
  }
}

class SevenPawsPet {
  constructor(host, settings, cats, onRegions) {
    if (!window.createCat) throw new Error("3D cat renderer is missing");
    const api = window.createCat(host, {
      coat: settings.coat,
      sleepMinutes: settings.sleepMinutes,
      idleActions: settings.idleActions,
    });
    if (!api) throw new Error("3D cat renderer failed to start");
    this.api = api;
    this.host = host;
    this.settings = settings;
    this.cats = cats;
    this.layout = settings.keyboardLayout || "65";
    this.onRegions = onRegions;
    this.keys = new Set();
    this.buttons = new Set();
    this.smoothX = 0.5;
    this.smoothY = 0.5;
    this.lastCursorAt = 0;
    this.rawX = 0.5;
    this.rawY = 0.5;
    this.hasRaw = false;
    this.regionsKey = "";

    catAudio.setEnabled(!!(settings.purrPet || settings.purrSleep));
    this.applyOptions(settings);
    this.api.setLayout(this.layout);
    this.clearInput();

    this.purrTimer = window.setInterval(() => {
      const state = this.api.state();
      const target = state === "petting" && this.settings.purrPet
        ? 0.85
        : state === "sleeping" && this.settings.purrSleep
          ? 0.4
          : 0;
      catAudio.setPurrIntensity(target);
      this.syncRegions(false);
    }, 180);

    this.refreshHitRegions();
  }

  handleInput(ev) {
    if (!ev || !ev.kind) return;
    switch (ev.kind) {
      case "keyDown":
        if (ev.repeat) return;
        this.keys.add(ev.code);
        this.api.setInput(this.keys, this.buttons);
        break;
      case "keyUp":
        this.keys.delete(ev.code);
        this.api.setInput(this.keys, this.buttons);
        break;
      case "mouseDown":
        this.buttons.add(ev.button);
        this.api.setInput(this.keys, this.buttons);
        this.api.setMouseActive();
        break;
      case "mouseUp":
        this.buttons.delete(ev.button);
        this.api.setInput(this.keys, this.buttons);
        break;
      case "mouseWheel":
        if (ev.delta) this.api.mouseWheel(ev.delta);
        break;
      case "mouseMoved": {
        const now = performance.now();
        const dt = this.lastCursorAt ? Math.min(0.1, (now - this.lastCursorAt) / 1000) : 0.016;
        this.lastCursorAt = now;
        const k = 1 - Math.exp(-dt * 14);
        this.smoothX += (ev.nx - this.smoothX) * k;
        this.smoothY += (ev.ny - this.smoothY) * k;
        const dx = this.smoothX - (this.layout === "104" ? 0.49 : 0.47);
        const dy = this.smoothY - 0.33;
        this.api.setPointerNdc(Math.tanh(dx * 1.1), Math.tanh(dy * 1.1));
        if (this.hasRaw) {
          const rawDx = (ev.nx - this.rawX) * this.host.clientWidth;
          const rawDy = (ev.ny - this.rawY) * this.host.clientHeight;
          this.api.nudgeMouse(
            Math.max(-0.16, Math.min(0.16, rawDx * 0.004)),
            Math.max(-0.12, Math.min(0.12, rawDy * 0.004)),
          );
        }
        this.hasRaw = true;
        this.rawX = ev.nx;
        this.rawY = ev.ny;
        this.api.setMouseActive();
        break;
      }
      case "privacyTap":
        this.api.tap(ev.side);
        break;
    }
  }

  pickHead(clientX, clientY) {
    const side = this.api.headSideAt(clientX, clientY);
    if (!side) return null;
    return side > 0 ? "R" : "L";
  }

  applySettings(next, cats) {
    const prev = this.settings;
    this.settings = next;
    this.cats = cats;
    this.applyOptions(next);
    if (next.keyboardLayout !== prev.keyboardLayout) {
      this.layout = next.keyboardLayout;
      this.api.setLayout(next.keyboardLayout);
      this.clearInput();
      this.refreshHitRegions();
    }
    if (next.leftMouse !== prev.leftMouse) {
      this.refreshHitRegions();
    }
    if (next.leftMouse !== prev.leftMouse || next.privacyMode !== prev.privacyMode) {
      this.clearInput();
    }
    if (next.purrPet !== prev.purrPet || next.purrSleep !== prev.purrSleep) {
      const nowEnabled = !!(next.purrPet || next.purrSleep);
      catAudio.setEnabled(nowEnabled);
      if (!nowEnabled) catAudio.setPurrIntensity(0);
    }
  }

  clearInput() {
    this.keys.clear();
    this.buttons.clear();
    this.api.clear();
  }

  syncRegions(force) {
    if (!this.onRegions) return;
    const regions = this.api.hitRegions();
    if (!regions || !regions.length) return;
    const key = regions.map((r) => r.map((v) => Math.round(v * 200)).join(",")).join("|");
    if (!force && key === this.regionsKey) return;
    this.regionsKey = key;
    this.onRegions(regions);
  }

  refreshHitRegions() {
    requestAnimationFrame(() => this.syncRegions(true));
  }

  destroy() {
    window.clearInterval(this.purrTimer);
    this.api.destroy();
  }

  applyOptions(settings) {
    this.host.style.opacity = String(settings.opacity);
    const options = {
      showKeyboard: true,
      showMouse: true,
      followKeys: true,
      leftMouse: !!settings.leftMouse,
      sleepMinutes: settings.sleepMinutes,
      idleActions: settings.idleActions !== false,
      showKeyLabels: settings.showKeyLabels !== false,
    };
    const activeCat = this.cats.find((c) => c.id === settings.coat);
    if (!activeCat) options.coat = settings.coat;
    this.api.setOptions(options);
    if (activeCat) this.api.setCustomCoat(buildCoatPalette(activeCat));
  }
}

const stage = document.getElementById("stage");
let settings = {
  scale: 0.6,
  opacity: 1,
  coat: "tuxedo",
  sleepMinutes: 5,
  idleActions: true,
  showKeyLabels: true,
  keyboardLayout: "65",
  language: "auto",
  captureBackground: "green",
  streamGreenScreen: false,
  purrPet: true,
  purrSleep: false,
  leftMouse: false,
  privacyMode: false,
  reminderEnabled: false,
  reminderTextEnabled: true,
  reminderText: "",
  reminderIntervalMinutes: 30,
};
let customCats = [];
let scene = null;
let lastReminderKey = "";

const reminder = new ReminderController((text) => {
  if (settings.reminderTextEnabled) {
    void callHost("ShowReminderBubble", text).catch(() => {});
  }
});

function syncReminder() {
  const key = `${settings.reminderEnabled}|${settings.reminderText}|${settings.reminderIntervalMinutes}|${settings.language}`;
  if (key === lastReminderKey) return;
  lastReminderKey = key;
  reminder.configure(
    !!settings.reminderEnabled,
    settings.reminderText || "",
    settings.reminderIntervalMinutes || 30,
    settings.language || "auto",
  );
}

function sceneSettings() {
  // Chroma key needs an opaque scene; normal desktop opacity resumes when disabled.
  return settings.streamGreenScreen ? { ...settings, opacity: 1 } : settings;
}

function applyStreamBackdrop() {
  const color = CAPTURE_BACKGROUNDS[settings.captureBackground] || CAPTURE_BACKGROUNDS.green;
  document.documentElement.style.setProperty("--capture-background", color);
  document.body.classList.toggle("stream-green-screen", !!settings.streamGreenScreen);
}

function bindPointer() {
  const canvas = stage.querySelector("canvas");
  if (!canvas) return;

  canvas.addEventListener("pointerdown", (e) => {
    if (e.button !== 0) return;
    if (scene.pickHead(e.clientX, e.clientY)) return;
    void callHost("StartDrag").catch(() => {});
  });

  canvas.addEventListener("pointermove", (e) => {
    canvas.style.cursor = scene.pickHead(e.clientX, e.clientY) ? "pointer" : "default";
  });
}

async function boot() {
  try {
    const loaded = await callHost("GetSettings");
    if (loaded) settings = { ...settings, ...loaded };
  } catch {}
  try {
    const loadedCats = await callHost("GetCustomCats");
    if (Array.isArray(loadedCats)) customCats = loadedCats;
  } catch {}

  applyStreamBackdrop();
  scene = new SevenPawsPet(stage, sceneSettings(), customCats, (regions) => {
    void callHost("SetHitRegions", regions).catch(() => {});
  });
  bindPointer();
  syncReminder();

  document.addEventListener("contextmenu", (event) => {
    event.preventDefault();
    void callHost("OpenSettings").catch(() => {});
  });

  onHost("cat-input", (payload) => scene.handleInput(payload));
  onHost("cat-settings", (payload) => {
    if (!payload) return;
    settings = { ...settings, ...payload };
    applyStreamBackdrop();
    scene.applySettings(sceneSettings(), customCats);
    syncReminder();
  });
  onHost("cat-cats", (payload) => {
    if (!Array.isArray(payload)) return;
    customCats = payload;
    scene.applySettings(sceneSettings(), customCats);
  });

  window.addEventListener("resize", () => scene.refreshHitRegions());
  window.addEventListener("pagehide", (event) => {
    if (!event.persisted) {
      reminder.stop();
      scene.destroy();
    }
  });

  scene.refreshHitRegions();
  void callHost("Ready").catch(() => {});
}

void boot();
