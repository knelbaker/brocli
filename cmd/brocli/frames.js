(() => {
    if (location.origin !== "https://play.roblox.com") return;

    // Keep native timestamps and batch callbacks for the same frame. A timer
    // avoids waking the page at display frequency between requested frames.
    const frame = window.requestAnimationFrame.bind(window);
    const pending = new Map();
    let nextID = 0;
    let scheduled = false;
    let nextTime = 0;

    function draw(time) {
        scheduled = false;
        nextTime = time + 200;
        // New requests during callbacks belong to the following frame.
        for (const id of Array.from(pending.keys())) {
            const callback = pending.get(id);
            if (!callback) continue;
            pending.delete(id);
            try {
                callback.call(window, time);
            } catch (error) {
                window.reportError(error);
            }
        }
    }

    window.requestAnimationFrame = function (callback) {
        if (typeof callback !== "function") throw new TypeError("Expected a callback");
        const id = ++nextID;
        pending.set(id, callback);
        if (!scheduled) {
            scheduled = true;
            const delay = nextTime - performance.now();
            if (delay > 0) setTimeout(() => frame(draw), delay);
            else frame(draw);
        }
        return id;
    };
    window.cancelAnimationFrame = id => { pending.delete(Number(id)); };
})();
