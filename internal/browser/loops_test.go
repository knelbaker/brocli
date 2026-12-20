package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// Both low-power page scripts act only on the Web Play origin.
func TestLowPowerScriptsScoped(t *testing.T) {
	guard := "(() => {\n    if (location.origin !== \"https://play.roblox.com\") return;\n"
	for name, source := range map[string]string{"frames.js": limitFrames, "loops.js": limitLoops} {
		if !strings.HasPrefix(source, guard) || strings.Count(source, "https://play.roblox.com") != 1 {
			t.Errorf("%s does not start with the Web Play origin guard", name)
		}
	}
}

// loopHelpers starts MessageChannel loops in a window and checks how a
// channel delivers messages.
const loopHelpers = `
window.startLoop = w => {
	const loop = {turns: 0, on: true}, channel = new w.MessageChannel();
	channel.port1.onmessage = () => { loop.turns++; if (loop.on) channel.port2.postMessage(0); };
	channel.port2.postMessage(0);
	return loop;
};
// addFrame loads another same-origin frame and gives its window.
window.addFrame = () => new Promise(resolve => {
	const frame = document.createElement("iframe");
	frame.onload = () => resolve(frame.contentWindow);
	frame.src = "/frame";
	document.body.append(frame);
});
// wrapTimers replaces setTimeout in w with a wrapper that drops extra arguments.
window.wrapTimers = w => {
	const original = w.setTimeout;
	w.setTimeout = function (f, d) { return original.call(w, f, d); };
};
// startClearingLoop is a loop whose page clears every timer after each post.
window.startClearingLoop = w => {
	const loop = {turns: 0, on: true}, channel = new w.MessageChannel();
	channel.port1.onmessage = () => {
		loop.turns++;
		if (!loop.on) return;
		channel.port2.postMessage(0);
		const latest = w.setTimeout(() => {}, 0);
		for (let i = 0; i <= latest; i++) w.clearTimeout(i);
	};
	channel.port2.postMessage(0);
	return loop;
};
// startSpeciesLoop is a loop in w after w makes reading Promise[Symbol.species]
// throw; it counts posts that throw.
window.startSpeciesLoop = w => {
	Object.defineProperty(w.Promise, Symbol.species, {configurable: true, get() { throw new w.Error("species"); }});
	const loop = {turns: 0, on: true, errors: 0}, channel = new w.MessageChannel();
	const post = () => { try { channel.port2.postMessage(0); } catch { loop.errors++; } };
	channel.port1.onmessage = () => { loop.turns++; if (loop.on) post(); };
	post();
	return loop;
};
window.startWorkerLoop = () => {
	const loop = {turns: 0, on: true}, channel = new MessageChannel();
	new Worker("/worker.js").postMessage(channel.port1, [channel.port1]);
	channel.port2.onmessage = () => { loop.turns++; if (loop.on) channel.port2.postMessage(0); };
	channel.port2.postMessage(0);
	return loop;
};
window.checkOrder = () => new Promise(resolve => {
	const channel = new MessageChannel(), got = [], problems = [], start = performance.now();
	const buffer = new ArrayBuffer(8), object = {n: 0};
	channel.port1.onmessage = e => {
		got.push(e.data);
		if (got.length < 40) return;
		got.forEach((v, i) => {
			if (i === 20) { if (!(v instanceof ArrayBuffer) || v.byteLength !== 8) problems.push("buffer arrived as " + v); }
			else if (i === 21) { if (v.n !== 0) problems.push("object sent after a change"); }
			else if (v !== i) problems.push(i + " arrived as " + v);
		});
		resolve({problems, ms: performance.now() - start});
	};
	for (let i = 0; i < 20; i++) channel.port2.postMessage(i);
	channel.port2.postMessage(buffer, [buffer]);
	if (buffer.byteLength !== 0) problems.push("buffer not detached at once");
	channel.port2.postMessage(object);
	object.n = 1;
	try {
		channel.port2.postMessage(() => {});
		problems.push("no clone error");
	} catch (error) {
		if (error.name !== "DataCloneError") problems.push("clone error " + error.name);
	}
	for (let i = 22; i < 40; i++) channel.port2.postMessage(i);
});
window.checkBurst = () => new Promise(resolve => {
	const channel = new MessageChannel(), got = [];
	let start;
	channel.port1.onmessage = e => {
		got.push(e.data);
		if (got.length < 200) return;
		const wrong = got.findIndex((v, i) => v !== i);
		resolve((wrong < 0 ? "" : "message " + wrong + " arrived as " + got[wrong]) + "|" + Math.round(performance.now() - start));
	};
	channel.port2.postMessage("warm");
	setTimeout(() => {
		got.length = 0;
		start = performance.now();
		for (let i = 0; i < 200; i++) channel.port2.postMessage(i);
	}, 50);
});
window.checkProducer = () => new Promise(resolve => {
	const channel = new MessageChannel();
	let posted = 0, received = 0, most = 0;
	channel.port1.onmessage = () => received++;
	const start = performance.now();
	const producer = setInterval(() => {
		channel.port2.postMessage(posted++);
		channel.port2.postMessage(posted++);
		most = Math.max(most, posted - received);
		if (performance.now() - start < 2000) return;
		clearInterval(producer);
		resolve((posted - received) + "|" + most + "|" + posted);
	}, 16);
});
// PrivateOptions has getters that only work on the object itself.
class PrivateOptions {
	#origin = "*";
	#transfer;
	constructor(transfer) { this.#transfer = transfer; }
	get targetOrigin() { return this.#origin; }
	get transfer() { return this.#transfer; }
}
window.checkPrivateOptions = () => new Promise(resolve => {
	const done = setTimeout(() => resolve("not delivered"), 2000);
	addEventListener("message", e => { clearTimeout(done); resolve(e.data === 1 ? "" : "got " + e.data); }, {once: true});
	try {
		postMessage(1, new (class { #o = "*"; get targetOrigin() { return this.#o; } })());
	} catch (error) {
		clearTimeout(done);
		resolve(error.name);
	}
});
// checkFrozenOptions passes options the browser accepts but a proxy over them
// could not answer for; it gives the cases that throw.
window.checkFrozenOptions = async () => {
	const failures = [], worker = new Worker("/sender.js");
	const delivered = new Promise(resolve => addEventListener("message", e => { if (e.data === "frozen") resolve(); }));
	const cases = {
		"window": () => postMessage("frozen", Object.freeze({targetOrigin: "*", transfer: []})),
		"worker": () => worker.postMessage(1, Object.freeze({transfer: []})),
		"structuredClone": () => structuredClone(1, Object.freeze({transfer: []})),
		"idle port": () => new MessageChannel().port2.postMessage(1, Object.freeze({transfer: []})),
		"read-only transfer": () => structuredClone(1, Object.defineProperty({}, "transfer", {value: []})),
	};
	for (const [name, f] of Object.entries(cases)) {
		try { f(); } catch (error) { failures.push(name + ": " + error.name); }
	}
	worker.terminate();
	if (!failures.length) await delivered;
	return failures.join("; ");
};
// checkGetterOrder posts on an idle port a message whose getter posts on
// that port too; the browser sends the inner message first.
window.checkGetterOrder = () => new Promise(resolve => {
	const channel = new MessageChannel(), got = [];
	setTimeout(() => resolve("timeout " + got.join(",")), 2000);
	channel.port1.onmessage = e => { got.push(typeof e.data === "string" ? e.data : e.data.x); if (got.length === 2) resolve(got.join(",")); };
	channel.port2.postMessage({get x() { channel.port2.postMessage("inner"); return "outer"; }});
});
window.checkBothWays = () => new Promise(resolve => {
	const channel = new MessageChannel(), got = [[], []];
	setTimeout(() => resolve("timeout " + got.map(g => g.join(",")).join("|")), 2000);
	const receive = side => e => {
		got[side].push(e.data);
		if (got[0].length === 20 && got[1].length === 20) resolve(got.map(g => g.join(",")).join("|"));
	};
	channel.port1.onmessage = receive(0);
	channel.port2.onmessage = receive(1);
	for (let i = 0; i < 20; i++) {
		channel.port1.postMessage(i);
		channel.port2.postMessage(i);
	}
});
window.checkLateStart = () => new Promise(resolve => {
	const channel = new MessageChannel(), got = [];
	setTimeout(() => resolve("timeout " + got.join(",")), 2000);
	channel.port1.addEventListener("message", e => { got.push(e.data); if (got.length === 5) resolve(got.join(",")); });
	for (let i = 0; i < 5; i++) channel.port2.postMessage(i);
	setTimeout(() => channel.port1.start(), 100);
});
window.checkCarriedPort = () => new Promise(resolve => {
	const channel = new MessageChannel(), inner = new MessageChannel();
	setTimeout(() => resolve("timeout"), 2000);
	inner.port1.onmessage = e => resolve(e.data === "back" ? "" : "got " + e.data);
	channel.port1.onmessage = e => { if (e.ports.length) e.ports[0].postMessage("back"); };
	channel.port2.postMessage(0);
	channel.port2.postMessage("port", [inner.port2]);
});
// Each path hands a port off and has the new end post 2.
const handOffs = {
	"port": p => { const o = new MessageChannel(); o.port2.onmessage = e => e.ports[0].postMessage(2); o.port1.postMessage(null, [p]); },
	"port, options": p => { const o = new MessageChannel(); o.port2.onmessage = e => e.ports[0].postMessage(2); o.port1.postMessage(null, {transfer: [p]}); },
	"port, Set": p => { const o = new MessageChannel(); o.port2.onmessage = e => e.ports[0].postMessage(2); o.port1.postMessage(null, new Set([p])); },
	"port, one-shot iterator": p => { const o = new MessageChannel(); o.port2.onmessage = e => e.ports[0].postMessage(2); o.port1.postMessage(null, [p].values()); },
	"window": p => { addEventListener("message", e => e.ports[0].postMessage(2), {once: true}); postMessage(null, "*", [p]); },
	"window, options": p => { addEventListener("message", e => e.ports[0].postMessage(2), {once: true}); postMessage(null, {targetOrigin: "*", transfer: [p]}); },
	"window, private getter options": p => { addEventListener("message", e => e.ports[0].postMessage(2), {once: true}); postMessage(null, new PrivateOptions([p])); },
	"window, options Set": p => { addEventListener("message", e => e.ports[0].postMessage(2), {once: true}); postMessage(null, {targetOrigin: "*", transfer: new Set([p])}); },
	"frame window": p => { frames[0].addEventListener("message", e => e.ports[0].postMessage(2), {once: true}); frames[0].postMessage(null, "*", [p]); },
	"structuredClone": p => structuredClone(p, {transfer: [p]}).postMessage(2),
	"worker": p => new Worker("/sender.js").postMessage(null, [p]),
	"frame worker": p => new frames[0].Worker("/sender.js").postMessage(null, [p]),
	"frame channel to top": p => { addEventListener("message", e => e.ports[0].postMessage(2), {once: true}); postMessage(null, "*", [p]); },
};
// checkHandOffs posts 0 and 1 on a port, hands that same port off at once
// and expects 0, 1 and then 2 from the new end.
window.checkHandOffs = async () => {
	const failures = [];
	for (const [name, handOff] of Object.entries(handOffs)) {
		const w = name.startsWith("frame channel") ? frames[0] : window;
		const got = await new Promise(resolve => {
			const channel = new w.MessageChannel(), got = [];
			const done = setTimeout(() => resolve(got.join(",")), 2000);
			channel.port1.onmessage = e => { got.push(e.data); if (got.length === 3) { clearTimeout(done); resolve(got.join(",")); } };
			channel.port2.postMessage(0);
			channel.port2.postMessage(1);
			handOff(channel.port2);
		});
		if (got !== "0,1,2") failures.push(name + ": " + got);
	}
	return failures.join("; ");
};
window.checkNoArguments = () => {
	const channel = new MessageChannel();
	channel.port2.postMessage(0);
	channel.port2.postMessage(1);
	try {
		channel.port2.postMessage();
		return "no error";
	} catch (error) {
		return error instanceof TypeError ? "" : "error " + error.name;
	}
};
window.checkHandOff = () => new Promise(resolve => {
	const channel = new MessageChannel(), got = [];
	for (let i = 0; i < 5; i++) channel.port2.postMessage(i);
	new Worker("/worker.js").postMessage(channel.port1, [channel.port1]);
	channel.port2.onmessage = e => { got.push(e.data); if (got.length === 5) resolve(got.join(",")); };
});
window.checkClose = () => new Promise(resolve => {
	const channel = new MessageChannel(), got = [];
	channel.port1.onmessage = e => got.push(e.data);
	for (let i = 0; i < 5; i++) channel.port2.postMessage(i);
	channel.port2.close();
	setTimeout(() => resolve(got.join(",")), 300);
});
window.checkIdentity = () => {
	const problems = [], channel = new MessageChannel();
	class Sub extends MessageChannel {}
	if (!(channel instanceof MessageChannel)) problems.push("instanceof");
	if (channel.constructor !== MessageChannel) problems.push("constructor");
	if (MessageChannel.name !== "MessageChannel" || MessageChannel.length !== 0) problems.push("name or length");
	if (!(new Sub() instanceof Sub)) problems.push("subclass");
	try { new (class extends MessageChannel { get port1() { return 1; } })(); } catch (error) { problems.push("subclass with a port1 getter: " + error.name); }
	try { MessageChannel(); problems.push("call without new"); } catch (error) { if (!(error instanceof TypeError)) problems.push("call error"); }
	const post = MessagePort.prototype.postMessage;
	if (post.name !== "postMessage" || post.length !== 1) problems.push("postMessage name or length");
	if (window.postMessage.name !== "postMessage" || Worker.prototype.postMessage.name !== "postMessage") problems.push("hook names");
	return problems.join("; ");
};`

// Run with BROCLI_TEST_CHROME set to the browser executable. The page scripts
// are the ones ConfigureLowPower registers. A local TLS server stands in for
// play.roblox.com and for www.roblox.com, an origin the cap must leave alone.
// Chrome resolves every other host to nothing and ignores any proxy settings,
// so the pages never reach roblox.com; Chrome's own background requests, such
// as to Google update hosts, fail to resolve but are still attempted.
func TestLoopCapBrowser(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<body><iframe src="/frame"></iframe>`)
	})
	mux.HandleFunc("/frame", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<body>frame</body>`)
	})
	mux.HandleFunc("/worker.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, `onmessage = e => { const port = e.data; port.onmessage = m => port.postMessage(m.data); };`)
	})
	mux.HandleFunc("/sender.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, `onmessage = e => e.ports[0].postMessage(2);`)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	parent, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	addr := server.Listener.Addr().String()
	rules := "MAP play.roblox.com " + addr + ", MAP www.roblox.com " + addr + ", MAP * ~NOTFOUND"
	opts := append(GraphicsOptions(LowPowerOptions(BaseOptions(false)), false, "swiftshader"), chromedp.ExecPath(path),
		chromedp.Flag("host-resolver-rules", rules), chromedp.Flag("no-proxy-server", true),
		chromedp.Flag("ignore-certificate-errors", true))
	var pool Pool
	capped, closeCapped, err := pool.Open(parent, parent, "swiftshader", opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCapped()
	free, closeFree, err := pool.Open(parent, parent, "swiftshader", opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFree()
	// A page script registered first removes scheduler, so the cap uses timers.
	noScheduler, closeNoScheduler, err := pool.Open(parent, parent, "swiftshader", opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer closeNoScheduler()
	if _, err := chromedp.Call(noScheduler, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		Source: `delete window.scheduler; if (window.scheduler) Object.defineProperty(window, "scheduler", {value: undefined});`,
	}); err != nil {
		t.Fatal(err)
	}
	// Both windows are low power; only the Web Play one gets the loop cap.
	for c, url := range map[context.Context]string{capped: "https://play.roblox.com/", free: "https://www.roblox.com/", noScheduler: "https://play.roblox.com/"} {
		if err := ConfigureLowPower(c); err != nil {
			t.Fatal(err)
		}
		if err := chromedp.Do(c, chromedp.Navigate(url)); err != nil {
			t.Fatal(err)
		}
		if _, err := chromedp.Run(c, chromedp.Evaluate[any](loopHelpers)); err != nil {
			t.Fatal(err)
		}
	}
	run := func(c context.Context, expression string) string {
		t.Helper()
		v, err := chromedp.Run(c, chromedp.Evaluate[string](expression, chromedp.EvalAwaitPromise))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	// rate starts the named loops, counts their turns per second, then stops them.
	rate := func(c context.Context, loops map[string]string) map[string]float64 {
		t.Helper()
		var start []string
		for name, expression := range loops {
			start = append(start, fmt.Sprintf("%q: %s", name, expression))
		}
		run(c, "window.loops = {"+strings.Join(start, ", ")+"}; ''")
		read := func() map[string]float64 {
			t.Helper()
			v, err := chromedp.Run(c, chromedp.Evaluate[map[string]float64](
				`({now: performance.now(), ...Object.fromEntries(Object.entries(loops).map(([k, v]) => [k, v.turns]))})`))
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		time.Sleep(500 * time.Millisecond)
		before := read()
		time.Sleep(2 * time.Second)
		after := read()
		run(c, "Object.values(loops).forEach(l => l.on = false); ''")
		rates := map[string]float64{}
		for k := range loops {
			rates[k] = (after[k] - before[k]) / ((after["now"] - before["now"]) / 1000)
		}
		return rates
	}

	// The cap stays off this origin even in low-power mode.
	if got := run(free, `Function.prototype.toString.call(MessageChannel)`); got != "function MessageChannel() { [native code] }" {
		t.Fatalf("free window MessageChannel is %q", got)
	}
	if problems := run(capped, `checkIdentity()`); problems != "" {
		t.Errorf("identity: %s", problems)
	}

	low := rate(capped, map[string]string{"page": "startLoop(window)", "frame": "startLoop(frames[0])"})
	t.Logf("low power: page %.0f, same-origin frame %.0f turns/s", low["page"], low["frame"])
	for name, r := range low {
		if r < 20 || r >= 100 {
			t.Errorf("capped %s loop runs at %.0f turns/s", name, r)
		}
	}
	// A page that wraps setTimeout, or clears every timer, keeps its loop.
	run(capped, `Promise.all([addFrame(), addFrame()]).then(([a, b]) => { wrapTimers(a); window.wrapped = a; window.cleared = b; return ""; })`)
	hostile := rate(capped, map[string]string{"wrapped": "startLoop(wrapped)", "cleared": "startClearingLoop(cleared)"})
	t.Logf("low power: wrapped setTimeout %.0f, every timer cleared %.0f turns/s", hostile["wrapped"], hostile["cleared"])
	for name, r := range hostile {
		if r < 20 || r >= 100 {
			t.Errorf("capped loop with %s timers runs at %.0f turns/s", name, r)
		}
	}
	// A page that makes promise species lookups throw keeps its loop and
	// sees no post throw.
	run(capped, `addFrame().then(w => { window.species = w; return ""; })`)
	species := rate(capped, map[string]string{"species": "window.speciesLoop = startSpeciesLoop(species)"})
	t.Logf("low power, Promise[Symbol.species] throws: %.0f turns/s", species["species"])
	if r := species["species"]; r < 20 || r >= 100 {
		t.Errorf("capped loop with a throwing Promise species runs at %.0f turns/s", r)
	}
	if errors := run(capped, `String(speciesLoop.errors)`); errors != "0" {
		t.Errorf("%s posts threw with a throwing Promise species", errors)
	}
	// Without scheduler.postTask the cap falls back to timers.
	if got := run(noScheduler, `typeof scheduler + "|" + Function.prototype.toString.call(MessageChannel)`); got == "undefined|function MessageChannel() { [native code] }" || !strings.HasPrefix(got, "undefined|") {
		t.Fatalf("window without scheduler: %s", got)
	}
	fallback := rate(noScheduler, map[string]string{"page": "startLoop(window)"})
	t.Logf("low power without scheduler: %.0f turns/s", fallback["page"])
	if r := fallback["page"]; r < 20 || r >= 100 {
		t.Errorf("capped loop without scheduler runs at %.0f turns/s", r)
	}
	result := run(noScheduler, `checkBurst()`)
	problems, ms, _ := strings.Cut(result, "|")
	if problems != "" {
		t.Errorf("burst on a capped port without scheduler: %s", problems)
	}
	var elapsed int
	fmt.Sscan(ms, &elapsed)
	t.Logf("burst of 200 capped messages without scheduler arrived in %d ms", elapsed)
	if elapsed > 100 {
		t.Errorf("burst of 200 capped messages without scheduler took %d ms", elapsed)
	}
	full := rate(free, map[string]string{"page": "startLoop(window)"})
	t.Logf("low power off: %.0f turns/s", full["page"])
	if full["page"] < 500 {
		t.Errorf("uncapped loop runs at %.0f turns/s", full["page"])
	}
	worker := rate(capped, map[string]string{"worker": "startWorkerLoop()"})
	t.Logf("low power, port in a worker: %.0f round trips/s", worker["worker"])
	if worker["worker"] < 300 {
		t.Errorf("port handed to a worker runs at %.0f round trips/s", worker["worker"])
	}

	result = run(capped, `checkOrder().then(r => r.problems.join("; ") + "|" + Math.round(r.ms))`)
	problems, ms, _ = strings.Cut(result, "|")
	if problems != "" {
		t.Errorf("order on a capped port: %s", problems)
	}
	result = run(capped, `checkBurst()`)
	problems, ms, _ = strings.Cut(result, "|")
	if problems != "" {
		t.Errorf("burst on a capped port: %s", problems)
	}
	fmt.Sscan(ms, &elapsed)
	t.Logf("burst of 200 capped messages arrived in %d ms", elapsed)
	if elapsed > 100 {
		t.Errorf("burst of 200 capped messages took %d ms", elapsed)
	}
	var backlog, most, posted int
	fmt.Sscanf(run(capped, `checkProducer()`), "%d|%d|%d", &backlog, &most, &posted)
	t.Logf("producer of 2 messages every 16 ms: backlog %d after %d posts in 2 s, at most %d", backlog, posted, most)
	if posted < 50 || backlog > 8 || most > 12 {
		t.Errorf("producer backlog %d after %d posts, at most %d", backlog, posted, most)
	}
	for _, c := range []context.Context{capped, free} {
		if problems := run(c, `checkHandOffs()`); problems != "" {
			t.Errorf("messages queued before a hand-off: %s", problems)
		}
		if problems := run(c, `checkPrivateOptions()`); problems != "" {
			t.Errorf("postMessage with private getter options: %s", problems)
		}
		if problems := run(c, `checkFrozenOptions()`); problems != "" {
			t.Errorf("frozen or read-only options: %s", problems)
		}
		if got := run(c, `checkGetterOrder()`); got != "inner,outer" {
			t.Errorf("a post from a getter in a message on an idle port arrived as %s", got)
		}
		want := "0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19"
		if got := run(c, `checkBothWays()`); got != want+"|"+want {
			t.Errorf("both directions of one pair arrived as %s", got)
		}
		if got := run(c, `checkLateStart()`); got != "0,1,2,3,4" {
			t.Errorf("messages before a late start() arrived as %s", got)
		}
		if problems := run(c, `checkCarriedPort()`); problems != "" {
			t.Errorf("port carried in a queued message: %s", problems)
		}
	}
	if problems := run(capped, `checkNoArguments()`); problems != "" {
		t.Errorf("postMessage() on a busy port: %s", problems)
	}
	if got := run(capped, `checkHandOff()`); got != "0,1,2,3,4" {
		t.Errorf("messages queued before a hand-off arrived as %s", got)
	}
	for _, c := range []context.Context{capped, free} {
		if got, want := run(c, `checkClose()`), "0,1,2,3,4"; got != want {
			t.Errorf("messages posted before close arrived as %q", got)
		}
	}
}
