// Rerun this file in the canvas's frame to replace the API without reloading.
globalThis.input = (() => {
  const canvas = document.getElementsByClassName("emscripten fullscreencanvas")[0];
  if (!canvas) throw new Error("[brocli] Canvas not found in the current frame.");

  function log(...args) {
    console.log("[brocli]", ...args);
  }

  const win = canvas.ownerDocument.defaultView;
  const sleep = ms => new Promise(resolve => win.setTimeout(resolve, ms));

  function focus() {
    if (!canvas.hasAttribute("tabindex")) canvas.tabIndex = 0;
    canvas.focus();
  }

  function mouse(type, x, y, buttons = 0) {
    canvas.dispatchEvent(new win.MouseEvent(type, {
      bubbles: true,
      cancelable: true,
      view: win,
      clientX: x,
      clientY: y,
      button: 0,
      buttons,
    }));
  }

  function key(type, value, code = "") {
    canvas.dispatchEvent(new win.KeyboardEvent(type, {
      key: value,
      code,
      bubbles: true,
      cancelable: true,
    }));
  }

  async function press(value, holdMs = 100, code = "") {
    focus();
    if (!code && /^[a-z]$/i.test(value)) {
      code = `Key${value.toUpperCase()}`;
    }
    key("keydown", value, code);
    try {
      await sleep(holdMs);
    } finally {
      key("keyup", value, code);
    }
  }

  return {
    async click(x, y, holdMs = 100) {
      focus();
      mouse("mousemove", x, y);
      await sleep(50);
      mouse("mousedown", x, y, 1);
      try {
        await sleep(holdMs);
      } finally {
        mouse("mouseup", x, y);
        mouse("click", x, y);
      }
    },

    press,

    // Sends synthetic key events; does not perform native text insertion.
    async type(text, intervalMs = 50) {
      for (const character of text) {
        await press(character, 30);
        await sleep(intervalMs);
      }
    },

    async wait(ms) {
      await sleep(ms);
    },
  };
})();
