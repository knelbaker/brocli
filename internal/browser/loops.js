(() => {
    if (location.origin !== "https://play.roblox.com") return;

    // A port pair made in this page and not seen leaving it is a same-thread
    // scheduler loop. Its messages are held until a deadline, then all are
    // delivered in order and the next deadline is 16 ms later, so a
    // ping-pong runs at most about 60 turns a second while a burst still
    // arrives together. Watching leaves the cap on: 60 turns a second already
    // exceeds the watched frame rate.
    //
    // Hand-offs this script sees (port, window, worker and service worker
    // postMessage, structuredClone) first post what is queued, in order, and
    // then leave the pair alone. Known limits:
    // - same-origin frames share one pair map only when the top window is
    //   same-origin too (the launcher always loads Web Play as the top page);
    // - a hand-off through a window that does not run this script
    //   (cross-origin, about:blank, srcdoc, a popup) is not seen: the
    //   messages still waiting on that port are lost, and calling a clean
    //   copy of a native method taken from such a frame can reorder them;
    // - a port posted through a same-origin frame's copy of these hooks
    //   keeps its waiting messages until the next post on that pair if that
    //   frame is removed first;
    // - a message still waiting when the receiving port is closed, or when
    //   the frame that queued it unloads, is dropped;
    // - a queued message is copied when it is posted, which roughly doubles
    //   the posting cost of very large messages;
    // - without scheduler.postTask (current Chrome has it) deliveries use
    //   timers, and a page that clears every timer then stalls its capped
    //   loops;
    // - loops on window.postMessage, timers, or a new channel per turn are
    //   not capped.
    const interval = 16;
    const overdue = 250; // a delivery this late is made by the next post
    const key = Symbol.for("brocli.loopPairs");
    let pairs; // port -> state shared by both ends
    try {
        pairs = top[key];
        if (!pairs) Object.defineProperty(top, key, {value: pairs = new WeakMap()});
    } catch {
        pairs = new WeakMap();
    }

    // Everything used after start-up is taken now, so later page changes to
    // these globals and prototypes do not reach the script.
    const apply = Reflect.apply;
    const construct = Reflect.construct;
    const get = Reflect.get;
    const NativeProxy = Proxy;
    const arrayFrom = Array.from;
    const slice = Array.prototype.slice;
    const mapGet = WeakMap.prototype.get;
    const mapSet = WeakMap.prototype.set;
    const NativeChannel = window.MessageChannel;
    const nativePost = MessagePort.prototype.postMessage;
    const nativeClose = MessagePort.prototype.close;
    const nativeClone = window.structuredClone;
    const perf = performance;
    const perfNow = perf.now;
    const timeOrigin = perf.timeOrigin;
    const setTimer = window.setTimeout;
    const clearTimer = window.clearTimeout;
    const tasks = window.scheduler;
    const postTask = tasks && tasks.postTask;
    const iterator = Symbol.iterator;
    const port1Of = Object.getOwnPropertyDescriptor(MessageChannel.prototype, "port1").get;
    const port2Of = Object.getOwnPropertyDescriptor(MessageChannel.prototype, "port2").get;

    // Frames have their own clocks; the shared state uses one.
    const now = () => timeOrigin + apply(perfNow, perf, []);

    // Post what is queued at once, in order.
    function flush(state) {
        if (state.cancel) state.cancel();
        state.cancel = null;
        const queue = state.queue;
        state.queue = [];
        for (let i = 0; i < queue.length; i++) {
            const entry = queue[i];
            apply(nativePost, entry[0], [entry[1], entry[2]]);
        }
    }

    function deliver(state) {
        state.cancel = null;
        state.next = now() + interval;
        flush(state);
    }

    // The page cannot guess or cancel a postTask; timers are the fallback.
    function schedule(state, delay) {
        delay = delay > 0 ? delay : 0;
        let id;
        const cancel = () => { if (!postTask) clearTimer(id); };
        const run = () => { if (state.cancel === cancel) deliver(state); };
        if (postTask) apply(postTask, tasks, [run, {__proto__: null, delay}]);
        else id = setTimer(run, delay);
        state.cancel = cancel;
    }

    function isObject(value) {
        return value !== null && (typeof value === "object" || typeof value === "function");
    }

    // The items of an iterable, read once, or null if it is not iterable.
    function items(value) {
        const method = value[iterator];
        if (method === undefined || method === null) return null;
        return arrayFrom({__proto__: null, [iterator]: () => apply(method, value, [])});
    }

    // Reads the transfer list at args[index] once and rewrites args so the
    // browser reads that same list. form is "sequence", "options" or
    // "either". Returns the list, or null when the browser will reject it.
    function takeTransfer(args, index, form) {
        if (args.length <= index || args[index] === undefined) return [];
        const value = args[index];
        if (form !== "options" && isObject(value)) {
            const list = items(value);
            if (list) {
                args[index] = list;
                return list;
            }
        }
        if (form === "sequence" || (value !== null && !isObject(value))) return null;
        if (value === null) return [];
        const transfer = value.transfer;
        const list = transfer === undefined ? [] : isObject(transfer) ? items(transfer) : null;
        // Getters run on the caller's object; transfer gives the list read.
        const given = list || transfer;
        args[index] = new NativeProxy({__proto__: null}, {
            __proto__: null,
            get: (target, name) => name === "transfer" ? given : name === iterator ? undefined : get(value, name),
        });
        return list;
    }

    // A transferred port may leave this thread, so its pair is no longer
    // capped. Queued messages go first to keep their order.
    function handOff(list) {
        for (let i = 0; i < list.length; i++) {
            const state = apply(mapGet, pairs, [list[i]]);
            if (state && !state.remote) {
                flush(state);
                state.remote = true;
            }
        }
    }

    const Channel = new NativeProxy(NativeChannel, {
        __proto__: null,
        construct(target, args, newTarget) {
            const channel = construct(target, args, newTarget);
            const state = {next: 0, queue: [], cancel: null, remote: false};
            apply(mapSet, pairs, [apply(port1Of, channel, []), state]);
            apply(mapSet, pairs, [apply(port2Of, channel, []), state]);
            return channel;
        },
    });
    NativeChannel.prototype.constructor = Channel;
    window.MessageChannel = Channel;

    MessagePort.prototype.postMessage = {postMessage(message) {
        const args = apply(slice, arguments, []);
        if (!args.length) return apply(nativePost, this, args);
        const list = takeTransfer(args, 1, "either");
        if (list) handOff(list);
        const state = apply(mapGet, pairs, [this]);
        if (!state || state.remote || !list) {
            if (state && !state.remote) flush(state);
            return apply(nativePost, this, args);
        }
        const time = now();
        // A lost or stalled delivery cannot hold a pair that is still in use.
        if (state.queue.length && time > state.next + overdue) deliver(state);
        // The slot is taken once the post returns, so a post made while the
        // message is read goes first, as in the browser.
        if (!state.queue.length && time >= state.next) {
            apply(nativePost, this, args);
            state.next = time + interval;
            return;
        }
        // Copy now as the browser would: clone errors reach the caller,
        // transferred objects are detached and later changes are not sent.
        const copy = nativeClone({message, list}, {transfer: list});
        state.queue[state.queue.length] = [this, copy.message, copy.list];
        if (!state.cancel) schedule(state, state.next - time);
    }}.postMessage;

    // Messages posted before close are still delivered.
    MessagePort.prototype.close = {close() {
        const state = apply(mapGet, pairs, [this]);
        if (state) flush(state);
        return apply(nativeClose, this, arguments);
    }}.close;

    // where(args) gives the index and form of the transfer list, or null.
    function watchTransfers(owner, name, where) {
        const native = owner[name];
        owner[name] = {[name](message) {
            const args = apply(slice, arguments, []);
            const at = where(args);
            const list = at && takeTransfer(args, at[0], at[1]);
            if (list) handOff(list);
            return apply(native, this, args);
        }}[name];
    }
    const either = () => [1, "either"];
    watchTransfers(Worker.prototype, "postMessage", either);
    if (window.ServiceWorker) watchTransfers(ServiceWorker.prototype, "postMessage", either);
    watchTransfers(window, "postMessage", args =>
        args.length >= 3 ? [2, "sequence"] : args[1] == null || isObject(args[1]) ? [1, "options"] : null);
    watchTransfers(window, "structuredClone", () => [1, "options"]);
})();
