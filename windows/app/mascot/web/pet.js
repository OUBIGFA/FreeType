const CAPTURE_BACKGROUNDS = {
  green: "#00ff00",
  blue: "#0000ff",
  magenta: "#ff00ff",
};
const previewMode = document.documentElement.classList.contains("preview");

function callHost(method, ...args) {
  if (window.mygo && typeof window.mygo.call === "function") {
    return window.mygo.call("Mascot." + method, ...args);
  }
  return Promise.reject(new Error("FreeType bridge unavailable"));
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
    this.suspendTimer = 0;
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
    window.clearTimeout(this.suspendTimer);
    if (target <= 0.01 && this.ctx) {
      this.suspendTimer = window.setTimeout(() => {
        if (this.current <= 0.01) { this.source?.stop(); this.source = null; void this.ctx.suspend(); }
      }, 1000);
    }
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
    if (!chosen) { console.warn("No local reminder voice installed for " + this.language); return; }
    utterance.voice = chosen;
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

    catAudio.setEnabled(!previewMode && !!(settings.purrPet || settings.purrSleep));
    this.applyOptions(settings);
    this.api.setLayout(this.layout);
    this.clearInput();

    this.tick = () => {
      const state = this.api.state();
      const target = state === "petting" && this.settings.purrPet
        ? 0.85
        : state === "sleeping" && this.settings.purrSleep
          ? 0.4
          : 0;
      catAudio.setPurrIntensity(target);
      this.syncRegions(false);
    };
    this.purrTimer = window.setInterval(this.tick, 180);

    this.refreshHitRegions();
  }

  handleInput(ev) {
    if (!ev || !ev.kind) return;
    switch (ev.kind) {
      case "reset":
        this.clearInput();
        break;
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
      catAudio.setEnabled(!previewMode && nowEnabled);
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
    catAudio.setPurrIntensity(0);
    this.api.destroy();
  }

  setPaused(paused) {
    if (this.paused === paused) return;
    this.paused = paused;
    this.api.setPaused(paused);
    window.clearInterval(this.purrTimer);
    if (paused) { catAudio.setPurrIntensity(0); this.clearInput(); }
    else this.purrTimer = window.setInterval(this.tick, 180);
  }

  applyOptions(settings) {
    this.host.style.opacity = String(settings.opacity);
    const width = settings.outlineWidth ?? 1;
    this.host.style.setProperty("--mascot-outline", width > 0
      ? [[width, 0], [-width, 0], [0, width], [0, -width]]
        .map(([x, y]) => `drop-shadow(${x}px ${y}px 0 #f1eee2)`).join(" ")
      : "none");
    const options = {
      showKeyboard: true,
      showMouse: true,
      followKeys: true,
      leftMouse: !!settings.leftMouse,
      sleepMinutes: settings.sleepMinutes,
      showKeyLabels: settings.showKeyLabels !== false && !settings.privacyMode,
    };
    if (this.lastIdleActions !== settings.idleActions) {
      options.idleActions = settings.idleActions !== false;
      this.lastIdleActions = settings.idleActions;
    }
    const activeCat = this.cats.find((c) => c.id === settings.coat);
    if (!activeCat) options.coat = settings.coat;
    this.api.setOptions(options);
    if (activeCat) this.api.setCustomCoat(buildCoatPalette(activeCat));
  }
}

const stage = document.getElementById("stage");
const appearanceFactories = {
  "7paws": (...args) => new SevenPawsPet(...args),
  image: (host, options, cats, onRegions) => new ImagePet(host, options, onRegions),
};

class ImagePet {
  constructor(host, options, onRegions) {
    this.host = host;
    this.image = document.createElement("img");
    this.image.draggable = false;
    this.image.alt = "吉祥物";
    host.appendChild(this.image);
    this.onRegions = onRegions;
    this.api = {state: () => "idle", fastForwardToSleep() {}, mouseWheel() {}, tap() {}};
    this.applySettings(options);
  }
  applySettings(options) {
    this.host.style.opacity = String(options.opacity);
    const width = options.outlineWidth ?? 1;
    this.host.style.setProperty("--mascot-outline", width > 0
      ? [[width, 0], [-width, 0], [0, width], [0, -width]].map(([x, y]) => `drop-shadow(${x}px ${y}px 0 #f1eee2)`).join(" ") : "none");
    if (this.file !== options.imageFile || this.source !== options.imageSource) {
      this.file = options.imageFile;
      this.source = options.imageSource;
      if (previewMode) this.image.src = options.imageSource || "";
      else void callHost("GetImageSource", options.imageFile || "").then(source => {
        if (this.image.isConnected && this.file === options.imageFile) this.image.src = source;
      });
    }
    this.refreshHitRegions();
  }
  handleInput() {}
  clearInput() {}
  setPaused() {}
  pickHead() { return null; }
  refreshHitRegions() { this.onRegions?.([[0.1, 0.1, 0.8, 0.8]]); }
  destroy() { this.image.remove(); }
}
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
let presented = true;
let previewIntersecting = true;
let pendingInputs = [];
let lastReminderKey = "";

const reminder = new ReminderController((text) => {
  if (settings.reminderTextEnabled) {
    void callHost("ShowReminderBubble", text).catch(() => {});
  }
});

function syncReminder() {
  if (previewMode) return;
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
  const canvas = stage.querySelector("canvas, img");
  if (!canvas) return;

  canvas.addEventListener("pointerdown", (e) => {
    if (e.button !== 0 || previewMode) return;
    if (scene.pickHead(e.clientX, e.clientY)) return;
    void callHost("StartDrag").catch(() => {});
  });

  canvas.addEventListener("pointermove", (e) => {
    canvas.style.cursor = scene.pickHead(e.clientX, e.clientY) ? "pointer" : "default";
  });
}

async function boot() {
  if (!previewMode) {
    const loaded = await callHost("GetSettings");
    if (loaded) settings = { ...settings, ...loaded };
    const loadedCats = await callHost("GetCustomCats");
    if (Array.isArray(loadedCats)) customCats = loadedCats;
  }

  applyStreamBackdrop();
  createScene();
  syncReminder();

  document.addEventListener("contextmenu", (event) => {
    event.preventDefault();
    if (!previewMode) void callHost("OpenSettings");
  });

  onHost("cat-input", (payload) => {
    if (presented && settings.visible !== false) scene?.handleInput(payload);
    else {
      pendingInputs.push({ payload, at: performance.now() });
      if (pendingInputs.length > 16) pendingInputs.shift();
    }
  });
  if (previewMode) new IntersectionObserver(([entry]) => {
    previewIntersecting = entry.isIntersecting;
    scene?.setPaused(!entry.isIntersecting || document.hidden);
  }).observe(stage);
  document.addEventListener("visibilitychange", () => {
    if (previewMode) scene?.setPaused(document.hidden);
  });
  onHost("cat-visibility", (visible) => {
    presented = visible;
    if (!scene && visible) createScene();
    scene?.setPaused(!visible);
    if (visible) for (const input of pendingInputs) {
      if (performance.now() - input.at < 250) scene?.handleInput(input.payload);
    }
    pendingInputs = [];
  });
  onHost("cat-settings", (payload) => applySettings(payload, customCats));
  onHost("cat-cats", (payload) => {
    if (Array.isArray(payload)) applySettings(settings, payload);
  });
  window.addEventListener("resize", () => { sizeStage(); scene?.refreshHitRegions(); });
  window.addEventListener("pagehide", (event) => {
    if (!event.persisted) { reminder.stop(); scene?.destroy(); }
  });
  if (!previewMode) await callHost("Ready");
  window.mascotPreview = {
    update: applySettings,
    action: (action) => {
      if (!scene) return;
      if (action === "sleep") scene.api.fastForwardToSleep();
      else if (action === "mouse") scene.api.mouseWheel(120);
      else if (action === "wake") scene.clearInput();
      else if (settings.appearance !== "image") {
        const codes = ["KeyF", "KeyR", "KeyE", "KeyE", "KeyT", "KeyY", "KeyP", "KeyE"];
        codes.forEach((code, index) => setTimeout(() => {
          if (!scene) return;
          if (settings.privacyMode) scene.api.tap(index % 2 ? "Left" : "Right");
          else {
            scene.handleInput({kind: "keyDown", code});
            setTimeout(() => scene?.handleInput({kind: "keyUp", code}), 110);
          }
        }, index * 180));
      }
    },
    state: () => scene?.api.state(),
  };
}

function sizeStage() {
  const outline = settings.outlineWidth ?? 1;
  const padding = outline > 0 ? Math.ceil(outline) + 2 : 0;
  document.documentElement.style.setProperty("--outline-padding", `${padding}px`);
  const sizes = {"65": [660, 480], "98": [650, 520], "104": [740, 520]};
  const [width, height] = sizes[settings.keyboardLayout] || sizes["65"];
  if (!previewMode) {
    stage.style.width = `${Math.round(width * settings.scale)}px`;
    stage.style.height = `${Math.round(height * settings.scale)}px`;
    return;
  }
  const basis = Math.max(0.75, settings.scale);
  const fit = Math.min(Math.max(1, innerWidth - 2 * padding) / (width * basis), Math.max(1, innerHeight - 2 * padding) / (height * basis));
  stage.style.width = `${width * settings.scale * fit}px`;
  stage.style.height = `${height * settings.scale * fit}px`;
}

function createScene() {
  sizeStage();
  if (!previewMode && (!presented || settings.visible === false)) return;
  const create = appearanceFactories[settings.appearance || "7paws"];
  if (!create) throw new Error("Unknown mascot appearance");
  scene = create(stage, sceneSettings(), customCats, (regions) => {
    if (!previewMode) void callHost("SetHitRegions", regions);
  });
  bindPointer();
}

function applySettings(next, cats) {
  if (next.appearance && next.appearance !== settings.appearance) { scene?.destroy(); scene = null; }
  settings = { ...settings, ...next };
  customCats = cats;
  applyStreamBackdrop();
  sizeStage();
  if (scene) scene.applySettings(sceneSettings(), customCats);
  if (!previewMode && (!presented || settings.visible === false)) {
    scene?.setPaused(true);
  } else if (!scene) createScene();
  else scene.setPaused(previewMode && (!previewIntersecting || document.hidden));
  syncReminder();
}

void boot().catch((error) => {
  console.error(error);
  const message = document.createElement("div");
  message.id = "error";
  message.textContent = `吉祥物加载失败：${error.message}`;
  document.body.appendChild(message);
  if (!previewMode) void callHost("RendererFailed", error.message);
});
