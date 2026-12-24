package main

// The login page. Two ways to sign the challenge:
//   - A NIP-07 browser extension (window.nostr): one click.
//   - Any other signer, a NIP-46 bunker included: the page shows the exact
//     `nak` command for the current challenge; paste the signed event back.
// Either way the browser sends the event to the challenge URL in an
// Authorization header and the gate checks it (nip98.go). No script runs
// inline, so the page works under a strict Content-Security-Policy.

const loginPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>FIPS Bridge Server · sign in</title>
<style>
  :root { color-scheme: light dark; font-family: system-ui, sans-serif; }
  body { max-width: 34rem; margin: 3rem auto; padding: 0 1rem; line-height: 1.5; }
  h1 { font-size: 1.4rem; margin-bottom: .25rem; }
  .sub { opacity: .7; margin-top: 0; }
  button { font: inherit; padding: .6rem 1.1rem; border-radius: .5rem; border: 1px solid #888; cursor: pointer; }
  button.primary { background: #7b3fe4; color: white; border-color: #7b3fe4; }
  pre, textarea { width: 100%; box-sizing: border-box; font: .8rem ui-monospace, monospace; }
  pre { white-space: pre-wrap; word-break: break-all; background: rgba(127,127,127,.12); padding: .6rem; border-radius: .4rem; }
  textarea { min-height: 7rem; }
  #msg { min-height: 1.5rem; font-weight: 600; }
  #msg.err { color: #d33; }
  details { margin-top: 2rem; }
</style>
</head>
<body>
<h1>FIPS Bridge Server admin</h1>
<p class="sub">Sign in with the owner's Nostr key to reach the dashboard and Pi-hole.</p>
<p><button class="primary" id="ext">Sign in with browser extension</button></p>
<p id="msg"></p>
<details id="manual">
  <summary>Use another signer (NIP-46 bunker, Amber, nak)</summary>
  <p>Sign this login with your signer, then paste the signed event below. It works once, within two minutes.</p>
  <pre id="cmd">…</pre>
  <textarea id="signed" placeholder='{"id":"…","pubkey":"…","sig":"…",…}'></textarea>
  <p><button id="send">Sign in with pasted event</button> <button id="fresh">New challenge</button></p>
</details>
<script src="/_gate/login.js"></script>
</body>
</html>
`

const loginJS = `"use strict";
(function () {
  const msg = document.getElementById("msg");
  const say = (t, err) => { msg.textContent = t; msg.className = err ? "err" : ""; };
  // Resolve next the way the browser will, then keep only same-origin
  // paths: string checks miss tricks like "/%09/evil.example".
  const next = (() => {
    try {
      const u = new URL(new URLSearchParams(location.search).get("next") || "/", location.origin);
      if (u.origin !== location.origin || u.pathname.startsWith("/_gate/")) return "/";
      return u.pathname + u.search + u.hash;
    } catch (e) { return "/"; }
  })();
  let manual = null;

  async function challenge() {
    const r = await fetch("/_gate/challenge", { cache: "no-store" });
    if (!r.ok) throw new Error("could not get a challenge (" + r.status + ")");
    return r.json();
  }

  function template(c) {
    return { kind: c.kind, created_at: Math.floor(Date.now() / 1000), tags: [["u", c.url], ["method", c.method]], content: "" };
  }

  async function send(url, ev) {
    const b64 = btoa(unescape(encodeURIComponent(JSON.stringify(ev))));
    const r = await fetch(url, { method: "POST", headers: { Authorization: "Nostr " + b64 }, credentials: "same-origin" });
    if (r.status === 204) { say("Signed in."); location.replace(next); return; }
    throw new Error((await r.text()).trim() || ("refused (" + r.status + ")"));
  }

  document.getElementById("ext").addEventListener("click", async () => {
    try {
      if (!window.nostr || !window.nostr.signEvent) throw new Error("No Nostr browser extension (NIP-07) found. Use another signer below.");
      say("Waiting for your signer…");
      const c = await challenge();
      await send(c.url, await window.nostr.signEvent(template(c)));
    } catch (e) { say(e.message || String(e), true); }
  });

  async function freshManual() {
    try {
      manual = await challenge();
      document.getElementById("cmd").textContent =
        "nak event -k " + manual.kind + " -c '' -t u='" + manual.url + "' -t method=" + manual.method + " --sec <your bunker:// URI or key>";
      document.getElementById("signed").value = "";
    } catch (e) { say(e.message || String(e), true); }
  }
  document.getElementById("manual").addEventListener("toggle", (e) => { if (e.target.open) freshManual(); });
  document.getElementById("fresh").addEventListener("click", freshManual);
  document.getElementById("send").addEventListener("click", async () => {
    try {
      if (!manual) throw new Error("Get a challenge first.");
      const ev = JSON.parse(document.getElementById("signed").value);
      const url = manual.url; manual = null;
      await send(url, ev);
    } catch (e) { say(e.message || String(e), true); }
  });
})();
`
