// Helpers for action scripts. This runs in an isolated world: it shares the
// page's DOM (and so its canvas and event listeners) but not its JavaScript
// globals, so the page cannot see these functions or the script's variables.
// Input is dispatched as ordinary DOM events (isTrusted is false).
(() => {
  const KEYS = { space: [" ", "Space", 32], enter: ["Enter", "Enter", 13], tab: ["Tab", "Tab", 9],
    escape: ["Escape", "Escape", 27], backspace: ["Backspace", "Backspace", 8],
    shift: ["Shift", "ShiftLeft", 16], ctrl: ["Control", "ControlLeft", 17], alt: ["Alt", "AltLeft", 18],
    up: ["ArrowUp", "ArrowUp", 38], down: ["ArrowDown", "ArrowDown", 40],
    left: ["ArrowLeft", "ArrowLeft", 37], right: ["ArrowRight", "ArrowRight", 39],
    "-": ["-", "Minus", 189], "=": ["=", "Equal", 187], "[": ["[", "BracketLeft", 219],
    "]": ["]", "BracketRight", 221], ";": [";", "Semicolon", 186], "'": ["'", "Quote", 222],
    ",": [",", "Comma", 188], ".": [".", "Period", 190], "/": ["/", "Slash", 191], "`": ["`", "Backquote", 192] };
  for (let i = 0; i < 26; i++) {
    const c = String.fromCharCode(97 + i);
    KEYS[c] = [c, "Key" + c.toUpperCase(), 65 + i];
  }
  for (let i = 0; i <= 9; i++) KEYS[String(i)] = [String(i), "Digit" + i, 48 + i];
  for (let i = 1; i <= 12; i++) KEYS["f" + i] = ["F" + i, "F" + i, 111 + i];

  const held = new Map(); // code -> key info, released when the script ends
  const timers = new Set();
  let cancelled = false;
  const check = () => { if (cancelled) throw new Error("brocli: cancelled"); };

  const key = (name) => {
    if (name && typeof name === "object") return [name.key, name.code, name.keyCode || 0];
    const k = KEYS[String(name).toLowerCase()];
    if (!k) throw new Error(`unknown key ${JSON.stringify(String(name)).slice(0, 24)}`);
    return k;
  };
  const canvas = () => document.querySelector("canvas");
  const keyTarget = () => {
    const a = document.activeElement;
    return a && a !== document.body ? a : canvas() || document.body;
  };
  const modifiers = () => ({ shiftKey: held.has("ShiftLeft"), ctrlKey: held.has("ControlLeft"), altKey: held.has("AltLeft") });

  function sendKey(type, [k, code, keyCode]) {
    // keyCode and which are legacy, but Chrome accepts them here and some code
    // still reads them. (Properties defined on the event in this world would
    // be invisible to the page.)
    const charCode = type === "keypress" ? k.charCodeAt(0) : 0;
    keyTarget().dispatchEvent(new KeyboardEvent(type, {
      key: k, code, keyCode, which: keyCode, charCode,
      bubbles: true, cancelable: true, composed: true, ...modifiers(),
    }));
  }

  function wait(ms) {
    check();
    ms = Number(ms);
    if (!(ms >= 0)) throw new Error("wait needs a number of milliseconds");
    return new Promise((resolve, reject) => {
      const t = { reject };
      t.id = setTimeout(() => { timers.delete(t); resolve(); }, ms);
      timers.add(t);
    });
  }

  function down(name) { check(); const k = key(name); held.set(k[1], k); sendKey("keydown", k); }
  function up(name) { check(); const k = key(name); held.delete(k[1]); sendKey("keyup", k); }
  function press(...names) {
    if (!names.length) throw new Error("press needs at least one key");
    for (const n of names) { down(n); up(n); }
  }
  async function hold(name, ms) { down(name); try { await wait(ms); } finally { if (!cancelled) up(name); } }

  function type(text) {
    for (const ch of String(text)) {
      check();
      const k = ch === " " ? KEYS.space
        : KEYS[ch] || (/^[A-Z]$/.test(ch) ? [ch, "Key" + ch, ch.charCodeAt(0)] : [ch, "", 0]);
      sendKey("keydown", k);
      sendKey("keypress", k);
      sendKey("keyup", k);
    }
  }

  function size() { return { width: innerWidth, height: innerHeight }; }

  function click(x, y, button = "left") {
    check();
    if (x === undefined) { x = innerWidth / 2; y = innerHeight / 2; }
    if (!(x >= 0 && y >= 0 && x < innerWidth && y < innerHeight)) {
      throw new Error(`click (${x}, ${y}) is outside the ${innerWidth}x${innerHeight} window`);
    }
    const b = { left: 0, middle: 1, right: 2 }[button];
    if (b === undefined) throw new Error('button must be "left", "middle" or "right"');
    const target = document.elementFromPoint(x, y) || canvas() || document.body;
    const base = { clientX: x, clientY: y, screenX: x, screenY: y, button: b, bubbles: true, cancelable: true, composed: true, view: window, ...modifiers() };
    const pointer = { ...base, pointerId: 1, pointerType: "mouse", isPrimary: true };
    target.dispatchEvent(new PointerEvent("pointermove", { ...pointer, buttons: 0 }));
    target.dispatchEvent(new PointerEvent("pointerdown", { ...pointer, buttons: 1 << [0, 2, 1][b] }));
    target.dispatchEvent(new MouseEvent("mousedown", { ...base, buttons: 1 << [0, 2, 1][b] }));
    target.dispatchEvent(new PointerEvent("pointerup", { ...pointer, buttons: 0 }));
    target.dispatchEvent(new MouseEvent("mouseup", { ...base, buttons: 0 }));
    target.dispatchEvent(new MouseEvent(b === 2 ? "contextmenu" : "click", { ...base, buttons: 0 }));
  }

  // WebGPU canvases are only readable inside an animation frame, so copy the
  // game canvas then. Coordinates are CSS pixels of the window, like click.
  function screenshot() {
    check();
    const c = canvas();
    if (!c) throw new Error("no canvas on the page");
    return new Promise((resolve, reject) => requestAnimationFrame(() => {
      try {
        const rect = c.getBoundingClientRect();
        const copy = new OffscreenCanvas(c.width, c.height);
        const g = copy.getContext("2d", { willReadFrequently: true });
        g.drawImage(c, 0, 0);
        const data = g.getImageData(0, 0, c.width, c.height).data;
        const sx = c.width / rect.width, sy = c.height / rect.height;
        resolve({
          width: innerWidth, height: innerHeight, canvas: copy,
          pixel(x, y) {
            const px = Math.floor((x - rect.left) * sx), py = Math.floor((y - rect.top) * sy);
            if (!(px >= 0 && py >= 0 && px < c.width && py < c.height)) throw new Error(`pixel (${x}, ${y}) is outside the canvas`);
            const i = (py * c.width + px) * 4;
            return { r: data[i], g: data[i + 1], b: data[i + 2], a: data[i + 3] };
          },
        });
      } catch (err) { reject(err); }
    }));
  }
  async function pixel(x, y) { return (await screenshot()).pixel(x, y); }

  function log(...values) {
    const text = values.map((v) => typeof v === "string" ? v : JSON.stringify(v) ?? String(v)).join(" ");
    try { globalThis[__LOG__](text.slice(0, 20000)); } catch {}
  }

  function release() {
    for (const k of held.values()) sendKey("keyup", k);
    held.clear();
  }

  Object.assign(globalThis, { wait, press, down, up, hold, type, click, size, screenshot, pixel, log });
  globalThis.__brocli = {
    // The script receives the game's <canvas> element (or null) as canvas.
    async run(main) {
      try { await main(canvas()); } finally { release(); }
    },
    cancel() {
      cancelled = true;
      for (const t of timers) { clearTimeout(t.id); t.reject(new Error("brocli: cancelled")); }
      timers.clear();
      release();
    },
  };
})();
