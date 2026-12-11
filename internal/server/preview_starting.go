package server

import (
	"net/http"
	"net/url"
	"strings"
)

// The header a page carries that stands in for a preview while its website
// is being started. The page asks again until an answer comes without it.
const previewStartingHeader = "X-Sprintless-Preview-Starting"

// startingPage is shown while a preview is being spun up: a running track
// with the runners on it, what is being done right now, and a stopwatch. It
// asks again by itself, and gives way to the website the moment it answers.
func startingPage(w http.ResponseWriter, r *http.Request, title, doing string) {
	w.Header().Set(previewStartingHeader, url.PathEscape(doing))
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "GET" || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Error(w, "“"+title+"” is being started. "+doing, http.StatusBadGateway)
		return
	}
	page := strings.NewReplacer("{{title}}", htmlEscape(title), "{{doing}}", htmlEscape(doing), "{{header}}", previewStartingHeader).Replace(startingHTML)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadGateway)
	w.Write([]byte(page))
}

const startingHTML = `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Spinning up your preview · Sprintless</title>
<noscript><meta http-equiv="refresh" content="3"></noscript>
<style>
  :root { --ink: #f6f3ec; --muted: #9a9ca3; --track: #ff4d1c; --night: #111214; }
  * { box-sizing: border-box; }
  html { height: 100%; }
  body { min-height: 100%; }
  body {
    margin: 0; padding: 1.5rem 0; overflow-x: hidden; color: var(--ink); background: var(--night);
    font: 16px/1.5 ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif;
    display: grid; place-items: center;
  }
  /* The glow of the stadium lights, breathing. */
  body::before {
    content: ""; position: fixed; inset: -20%;
    background:
      radial-gradient(40% 35% at 50% 42%, rgb(255 77 28 / .28), transparent 70%),
      radial-gradient(60% 50% at 50% 110%, rgb(255 140 60 / .12), transparent 70%);
    animation: breathe 5s ease-in-out infinite;
  }
  /* The wind going past. */
  .wind { position: fixed; inset: 0; overflow: hidden; pointer-events: none; }
  .wind i {
    position: absolute; left: -30vw; height: 1px; width: 26vw; border-radius: 1px;
    background: linear-gradient(90deg, transparent, rgb(255 255 255 / .5), transparent);
    animation: wind linear infinite;
  }
  main { position: relative; width: min(46rem, 92vw); text-align: center; }
  svg { display: block; width: 100%; height: auto; max-height: 42vh; overflow: visible; }
  .lane { fill: none; stroke: var(--track); stroke-linecap: round; }
  .lines { fill: none; stroke: rgb(255 255 255 / .55); stroke-width: 1.4; stroke-dasharray: 2 26; animation: lines 1.6s linear infinite; }
  .runner { fill: none; stroke-linecap: round; animation: lap var(--t) linear infinite; }
  .trail { stroke: #fff; stroke-width: 9; opacity: .16; stroke-dasharray: 170 830; stroke-dashoffset: calc(var(--at) + 164); filter: blur(3px); }
  .tail { stroke: #ffd9c9; stroke-width: 5; opacity: .55; stroke-dasharray: 70 930; stroke-dashoffset: calc(var(--at) + 64); }
  .head { stroke: #fff; stroke-width: 9; stroke-dasharray: 6 994; stroke-dashoffset: var(--at); filter: drop-shadow(0 0 6px #fff) drop-shadow(0 0 14px var(--track)); }
  .clock { font: 600 34px/1 ui-monospace, "JetBrains Mono", Menlo, monospace; fill: var(--ink); letter-spacing: .04em; }
  .clock-label { font: 600 10px/1 ui-sans-serif, system-ui, sans-serif; fill: var(--muted); letter-spacing: .28em; }
  .change { margin: 1.6rem 0 .35rem; color: var(--muted); font-size: .8rem; letter-spacing: .22em; text-transform: uppercase; overflow-wrap: anywhere; }
  h1 {
    margin: 0; font-size: clamp(1.7rem, 5.2vw, 3rem); line-height: 1.08; font-weight: 800; letter-spacing: -.025em;
    background: linear-gradient(100deg, var(--ink) 0 40%, #ffb199 50%, var(--ink) 60% 100%) 0 0 / 250% 100%;
    -webkit-background-clip: text; background-clip: text; color: transparent;
    animation: shine 2.8s linear infinite;
  }
  .slogan { margin: .7rem 0 0; font-size: clamp(1rem, 2.6vw, 1.3rem); font-style: italic; font-weight: 600; color: var(--track); }
  .doing {
    display: inline-flex; align-items: center; gap: .6rem; margin-top: 1.5rem; padding: .5rem 1rem;
    border: 1px solid rgb(255 255 255 / .14); border-radius: 999px; background: rgb(255 255 255 / .05);
    color: var(--ink); font-size: .92rem; max-width: 100%;
  }
  .doing span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .doing b { flex: none; width: .55rem; height: .55rem; border-radius: 50%; background: var(--track); animation: pulse 1s ease-in-out infinite; }
  .note { margin-top: .8rem; color: var(--muted); font-size: .82rem; }
  @keyframes lap { to { stroke-dashoffset: calc(var(--from) - 1000); } }
  @keyframes lines { to { stroke-dashoffset: -28; } }
  @keyframes shine { to { background-position: -250% 0; } }
  @keyframes pulse { 50% { transform: scale(1.7); opacity: .45; } }
  @keyframes breathe { 50% { opacity: .65; transform: scale(1.06); } }
  @keyframes wind { to { transform: translateX(160vw); } }
  @media (prefers-reduced-motion: reduce) { *, *::before { animation: none !important; } }
</style>
<div class="wind" aria-hidden="true">
  <i style="top:12%;animation-duration:1.9s"></i><i style="top:27%;animation-duration:2.6s;animation-delay:.7s"></i>
  <i style="top:46%;animation-duration:1.5s;animation-delay:.3s"></i><i style="top:63%;animation-duration:2.2s;animation-delay:1.1s"></i>
  <i style="top:78%;animation-duration:1.7s;animation-delay:.5s"></i><i style="top:91%;animation-duration:2.9s;animation-delay:1.6s"></i>
</div>
<main>
  <svg viewBox="0 0 640 300" role="img" aria-label="Runners on a track">
    <defs>
      <path id="l1" pathLength="1000" d="M190 44 H450 A106 106 0 0 1 450 256 H190 A106 106 0 0 1 190 44 Z"/>
      <path id="l2" pathLength="1000" d="M190 66 H450 A84 84 0 0 1 450 234 H190 A84 84 0 0 1 190 66 Z"/>
      <path id="l3" pathLength="1000" d="M190 88 H450 A62 62 0 0 1 450 212 H190 A62 62 0 0 1 190 88 Z"/>
    </defs>
    <path class="lane" stroke-width="66" opacity=".95" d="M190 66 H450 A84 84 0 0 1 450 234 H190 A84 84 0 0 1 190 66 Z"/>
    <path class="lines" d="M190 55 H450 A95 95 0 0 1 450 245 H190 A95 95 0 0 1 190 55 Z"/>
    <path class="lines" d="M190 77 H450 A73 73 0 0 1 450 223 H190 A73 73 0 0 1 190 77 Z"/>
    <g style="--t:2.3s;--at:0;--from:0"><use href="#l1" class="runner trail" style="--from:164"/><use href="#l1" class="runner tail" style="--from:64"/><use href="#l1" class="runner head"/></g>
    <g style="--t:2.9s;--at:-380;--from:-380"><use href="#l2" class="runner trail" style="--from:-216"/><use href="#l2" class="runner tail" style="--from:-316"/><use href="#l2" class="runner head"/></g>
    <g style="--t:3.6s;--at:-700;--from:-700"><use href="#l3" class="runner trail" style="--from:-536"/><use href="#l3" class="runner tail" style="--from:-636"/><use href="#l3" class="runner head"/></g>
    <text class="clock-label" x="320" y="132" text-anchor="middle">WARMING UP</text>
    <text class="clock" id="clock" x="320" y="172" text-anchor="middle">00:00.0</text>
  </svg>
  <p class="change">{{title}}</p>
  <h1>Spinning everything up for your preview</h1>
  <p class="slogan">We are sprinting so you don’t have to.</p>
  <div class="doing" role="status"><b></b><span id="doing">{{doing}}</span></div>
  <p class="note">The preview opens here by itself the moment it is ready.</p>
</main>
<script>
  // The stopwatch runs from when this preview was first asked for in this tab.
  const key = "sprintless-preview-started";
  const started = Number(sessionStorage.getItem(key)) || Date.now();
  sessionStorage.setItem(key, started);
  const clock = document.getElementById("clock");
  const two = (n) => String(n).padStart(2, "0");
  (function tick() {
    const t = (Date.now() - started) / 1000;
    clock.textContent = two(Math.floor(t / 60)) + ":" + two(Math.floor(t % 60)) + "." + Math.floor((t * 10) % 10);
    requestAnimationFrame(tick);
  })();
  // Asked again until the website answers in place of this page.
  const doing = document.getElementById("doing");
  async function look() {
    try {
      const res = await fetch(location.href, { headers: { Accept: "text/html" }, cache: "no-store", redirect: "manual" });
      const now = res.headers.get("{{header}}");
      if (now === null) {
        sessionStorage.removeItem(key);
        return location.reload();
      }
      if (now) doing.textContent = decodeURIComponent(now);
    } catch {
      // The server is away for a moment. It is asked again.
    }
    setTimeout(look, 1500);
  }
  setTimeout(look, 1500);
</script>
</html>
`
