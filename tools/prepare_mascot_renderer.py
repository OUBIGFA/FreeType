"""Apply FreeType's small lifecycle adapter to the pinned 7paws renderer."""

import argparse
import hashlib
from pathlib import Path


UPSTREAM_SHA256 = "4cbc0e5c5edb862ea11133df57c4ffee1896c26ef5a317fa8e13f29a21fb4d04"
REPLACEMENTS = {
    "Math.min(1.5, devicePixelRatio || 1)": "Math.min(1, devicePixelRatio || 1)",
    "let pauseTimer = 0, paused = false,": "let suspended = false;\nlet pauseTimer = 0, paused = false,",
    "if (!paused || !pauseTimer) return;": "if (suspended || !paused || !pauseTimer) return;",
    "function frame() {\n": "function frame() {\n  if (dead || suspended) return;\n",
    "  if (busy && (refreshSamples < 6 || refreshMs >= 13.5)) { paused = false; lastDirectFrame = t; raf = requestAnimationFrame(frame); return; }\n": "",
    "const budgetMs = busy ? 16.7 : asleep ? 85 : 55;": "const budgetMs = busy ? 33.3 : asleep ? 500 : 166.7;",
    "const letGo = setInterval(() => { const t = performance.now();": "const releaseHeld = () => { const t = performance.now();",
    "S.mouseDown = false; }, 200);": "S.mouseDown = false; };\nlet letGo = setInterval(releaseHeld, 200);",
    "  fastForwardToSleep() {": "  setPaused(value) {\n    if (suspended === value) return;\n    suspended = value;\n    clearTimeout(pauseTimer); pauseTimer = 0;\n    cancelAnimationFrame(raf); raf = 0;\n    clearInterval(letGo);\n    if (!value && !dead) { S.last = performance.now(); letGo = setInterval(releaseHeld, 200); raf = requestAnimationFrame(frame); }\n  },\n  fastForwardToSleep() {",
    "renderer.dispose(); },": "renderer.dispose(); renderer.forceContextLoss(); },",
}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("upstream", type=Path)
    args = parser.parse_args()
    source = args.upstream.read_text(encoding="utf-8")
    if hashlib.sha256(source.encode("utf-8")).hexdigest() != UPSTREAM_SHA256:
        raise SystemExit("7paws renderer revision changed; review and update the adapter first")
    for before, after in REPLACEMENTS.items():
        if source.count(before) != 1:
            raise SystemExit(f"Expected exactly one adapter location: {before!r}")
        source = source.replace(before, after)
    root = Path(__file__).resolve().parents[1]
    (root / "windows/app/mascot/web/vendor/7paws.js").write_text(source, encoding="utf-8", newline="\n")


if __name__ == "__main__":
    main()
