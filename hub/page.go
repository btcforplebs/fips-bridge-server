package main

// The dashboard: one page, no build step and no external assets. Every tile
// has an up and a down state written, and nothing on it implies coverage the
// stack doesn't have. The QR code is drawn in the browser by the vendored
// generator (qrvendor_qrcode.go) from the npub in a data attribute.
const pageHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>FIPS DNS</title>
{{if .Refresh}}<meta http-equiv="refresh" content="5">{{end}}
<style>
  :root {
    --bg: #0f1115; --panel: #171a21; --line: #262b36; --ink: #e6e9ef;
    --dim: #9aa4b8; --up: #46c07a; --down: #e5484d; --warn: #e8a33d;
    --accent: #6ea8fe;
  }
  body {
    margin: 0; background: var(--bg); color: var(--ink);
    font: 15px/1.55 ui-sans-serif, -apple-system, "Segoe UI", Roboto, sans-serif;
  }
  main { max-width: 900px; margin: 0 auto; padding: 40px 24px 72px; }
  h1 { font-size: 30px; margin: 0 0 6px; letter-spacing: -0.02em; }
  h2 { font-size: 13px; text-transform: uppercase; letter-spacing: 0.09em;
       color: var(--dim); margin: 40px 0 14px; font-weight: 600; }
  .lede { color: var(--dim); margin: 0 0 4px; }
  .grid { display: grid; gap: 12px; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); }
  .card { background: var(--panel); border: 1px solid var(--line);
          border-radius: 10px; padding: 14px 16px; }
  .tile { display: flex; align-items: baseline; gap: 9px; }
  .dot { width: 9px; height: 9px; border-radius: 50%; flex: none; }
  .up .dot { background: var(--up); } .down .dot { background: var(--down); }
  .warn .dot { background: var(--warn); }
  .name { font-weight: 600; }
  .detail { color: var(--dim); font-size: 13px; }
  a.card { display: block; text-decoration: none; color: inherit; }
  a.card:hover { border-color: var(--accent); }
  a.card .name { color: var(--accent); }
  code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 13px;
         word-break: break-all; }
  .err, .alert, .notice { padding: 10px 14px; border-radius: 0 8px 8px 0; margin-bottom: 12px; }
  .err, .alert.down { border-left: 3px solid var(--down); background: #1d1416; }
  .alert.warn { border-left: 3px solid var(--warn); background: #1f1a10; }
  .notice { border-left: 3px solid var(--up); background: #12201a; }
  .node { display: flex; gap: 20px; flex-wrap: wrap; align-items: flex-start; }
  .node .facts { flex: 1 1 320px; }
  .node .facts p { margin: 0 0 10px; }
  #qr { background: #fff; border-radius: 8px; padding: 6px; line-height: 0; flex: none; }
  #qr:empty { display: none; }
  .dev { display: flex; justify-content: space-between; align-items: center; gap: 12px;
         padding: 9px 0; border-top: 1px solid var(--line); font-size: 14px; flex-wrap: wrap; }
  .dev:first-child { border-top: 0; }
  form.inline { display: inline; margin: 0; }
  label { display: block; font-size: 13px; color: var(--dim); margin: 10px 0 4px; }
  input[type=text] { width: 100%; padding: 9px 0; text-indent: 10px; font: inherit; color: inherit;
         background: #0b0d11; border: 1px solid var(--line); border-radius: 8px; }
  .btn { font: inherit; font-size: 14px; font-weight: 600; line-height: 1.2;
         border-radius: 8px; padding: 9px 16px; cursor: pointer; text-decoration: none;
         display: inline-block; border: 1px solid var(--line); background: #1f2430; color: var(--ink); }
  .btn:hover { border-color: var(--accent); }
  .btn:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
  .btn.primary { background: var(--accent); border-color: var(--accent); color: #0b1220; }
  .btn.danger { background: transparent; border-color: var(--down); color: #ff8f92; }
  .actions { display: flex; gap: 10px; flex-wrap: wrap; margin-top: 14px; }
  .confirm { margin-bottom: 14px; padding: 14px 16px; border-radius: 8px;
             border: 1px solid var(--warn); background: #1f1a10; }
  .confirm.danger { border-color: var(--down); background: #1d1416; }
  .confirm h3 { margin: 0 0 6px; font-size: 16px; }
  .confirm p { margin: 0; color: var(--dim); font-size: 14px; }
  .reset label.choice { display: flex; gap: 10px; align-items: flex-start; color: var(--ink);
         font-size: 14px; margin: 10px 0; cursor: pointer; }
  .reset label.choice input { margin-top: 4px; }
  .caveat { border-left: 3px solid var(--warn); padding: 2px 0 2px 14px; color: var(--dim); margin: 10px 0; }
  ol { padding-left: 20px; margin: 0; } ol li { margin: 4px 0; }
  footer { color: var(--dim); font-size: 12px; margin-top: 44px; }
  footer button { font: inherit; color: var(--accent); background: none; border: 0; cursor: pointer; padding: 0; }
</style>
</head>
<body>
<main>
  <h1>FIPS DNS</h1>
  <p class="lede">Your own DNS, filtered by Pi-hole and resolved by Unbound, for the devices you allow.</p>
  <p class="lede">No third-party resolver. If this server can't be reached, lookups fail rather than leak.</p>

  {{if .Error}}<div class="err" role="alert">{{.Error}}</div>{{end}}
  {{if .Notice}}<div class="notice" role="status">{{.Notice}}</div>{{end}}
  {{with .Reset}}
  <div id="reset-status" class="{{if .Done}}notice{{else}}alert {{if .Stuck}}down{{else}}warn{{end}}{{end}}" role="status">
    {{if .Done}}
    <strong>New key in.</strong> This server is now <code>{{$.Npub}}</code>, mesh address <code>{{$.MeshAddr}}</code>.
    Every device and friend that uses it must add it again in the FIPS app: the new ID as the peer, and the new
    mesh address in DNS override. The old ID no longer answers.
    {{if .Peers}}The allow list is empty, so nobody gets DNS until you allow each device again below; the peers are back to the starter set.{{end}}
    The old key and files are saved in <code>cfg/{{.Backup}}</code>.
    {{else if .Stuck}}
    <strong>The FIPS node hasn't restarted.</strong> The old key is saved in <code>cfg/{{.Backup}}</code> and removed, so
    run <code>docker compose restart fips</code> in the fips-dns folder to make the new one.
    {{else}}
    <strong>Restarting the FIPS node with a new key…</strong> This takes up to half a minute; the page reloads by itself.
    The old files are saved in <code>cfg/{{.Backup}}</code>.
    {{end}}
  </div>
  {{end}}
  {{range .Alerts}}<div class="alert {{.Level}}" role="alert"><strong>{{.Title}}</strong> {{.Detail}}</div>{{end}}

  <h2>Status</h2>
  <div class="grid">
    {{range .Tiles}}
    <div class="card tile {{.State}}">
      <span class="dot"></span>
      <span><span class="name">{{.Name}}</span><br><span class="detail">{{.Detail}}</span></span>
    </div>
    {{end}}
  </div>

  <h2 id="server">This server</h2>
  <div class="card node">
    <div class="facts">
      {{if .Npub}}
      <p><span class="detail">ID (npub)</span><br><code>{{.Npub}}</code></p>
      <p><span class="detail">Mesh address (use it as the DNS server, port 53)</span><br><code>{{.MeshAddr}}</code></p>
      {{else}}
      <p>{{.NodeError}}</p>
      {{end}}
      <p><span class="detail">Devices link to it at</span><br><code>{{.LinkAddr}}</code> over UDP
        {{if not .LinkKnown}}<br><span class="detail">Use this computer's address on your home network. Away from home the server must be reachable: a VPS, or UDP forwarded on your router.</span>{{end}}</p>
    </div>
    {{if .Npub}}<div id="qr" data-npub="{{.Npub}}" aria-label="QR code of this server's ID"></div>{{end}}
  </div>

  <h2>Add a device to this server</h2>
  <div class="card">
    <ol>
      <li>Install the FIPS app on the device. It shows the device's own ID (npub).</li>
      <li>In the app, add this server as a peer: its ID{{if .Npub}} (or scan the QR code){{end}} and <code>{{.LinkAddr}}</code> over UDP.</li>
      <li>In the app, turn on the DNS override and point it at {{if .MeshAddr}}<code>{{.MeshAddr}}</code>{{else}}this server's mesh address{{end}}, port 53.</li>
      <li>Allow the device below with its ID.</li>
      <li>Check: on the device, look up <code>{{.CheckName}}</code>, then find it in Pi-hole's query log.</li>
    </ol>
  </div>

  <h2 id="devices">Devices allowed to use DNS</h2>
  <div class="card">
    {{if .ConfirmAdd}}
    <section class="confirm" role="alert" aria-labelledby="confirm-add">
      <h3 id="confirm-add">Allow {{if .ConfirmAdd.Name}}{{.ConfirmAdd.Name}}{{else}}this device{{end}}?</h3>
      <p>ID <code>{{.ConfirmAdd.Npub}}</code><br>Mesh address <code>{{.ConfirmAdd.Addr}}</code><br>
        Check the ID matches the one in the device's FIPS app. Once allowed, it can use this server for DNS.</p>
      <div class="actions">
        <form class="inline" method="post" action="/devices/add">
          <input type="hidden" name="csrf" value="{{.CSRF}}">
          <input type="hidden" name="npub" value="{{.ConfirmAdd.Npub}}">
          <input type="hidden" name="name" value="{{.ConfirmAdd.Name}}">
          <input type="hidden" name="confirm" value="yes">
          <button class="btn primary" type="submit" autofocus>Allow</button>
        </form>
        <a class="btn" href="/#devices">Cancel</a>
      </div>
    </section>
    {{end}}
    {{if .ConfirmRemove}}
    <section class="confirm danger" role="alert" aria-labelledby="confirm-remove">
      <h3 id="confirm-remove">Remove {{if .ConfirmRemove.Name}}{{.ConfirmRemove.Name}}{{else}}this device{{end}}?</h3>
      <p>ID <code>{{.ConfirmRemove.Npub}}</code><br>
        It stops getting answers from this server within a few seconds. If its FIPS app still points
        its DNS here, its lookups fail until you add it back or change that setting.</p>
      <div class="actions">
        <form class="inline" method="post" action="/devices/remove">
          <input type="hidden" name="csrf" value="{{.CSRF}}">
          <input type="hidden" name="npub" value="{{.ConfirmRemove.Npub}}">
          <input type="hidden" name="confirm" value="yes">
          <button class="btn danger" type="submit">Remove</button>
        </form>
        <a class="btn" href="/#devices" autofocus>Keep it</a>
      </div>
    </section>
    {{end}}

    {{$csrf := .CSRF}}
    {{range .Devices}}
    <div class="dev">
      <span><span class="name">{{if .Name}}{{.Name}}{{else}}(no name){{end}}</span><br>
        <span class="detail"><code>{{.Short}}</code> · <code>{{.Addr}}</code></span></span>
      <form class="inline" method="post" action="/devices/remove">
        <input type="hidden" name="csrf" value="{{$csrf}}">
        <input type="hidden" name="npub" value="{{.Npub}}">
        <button class="btn danger" type="submit">Remove…</button>
      </form>
    </div>
    {{else}}
    <p class="detail">No devices yet. Until you allow one, this server answers nobody on the mesh.</p>
    {{end}}
    {{range .Bad}}
    <p class="detail">allow.list line {{.Line}} skipped: {{.Why}}</p>
    {{end}}

    <form method="post" action="/devices/add" style="margin-top:16px">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <label for="npub">Device ID (npub, from its FIPS app)</label>
      <input type="text" id="npub" name="npub" value="{{.AddNpub}}" placeholder="npub1…" autocomplete="off" spellcheck="false" required>
      <label for="name">Name</label>
      <input type="text" id="name" name="name" value="{{.AddName}}" placeholder="For example: Phone" maxlength="64">
      <div class="actions"><button class="btn primary" type="submit">Add device…</button></div>
    </form>
  </div>

  <h2>Open</h2>
  <div class="grid">
    {{if .Remote}}
    <div class="card">
      <span class="name">Pi-hole</span><br>
      <span class="detail">Blocklists and the query log. Opens only on this server itself, at {{.PiholeURL}}.</span>
    </div>
    {{else}}
    <a class="card" href="{{.PiholeURL}}">
      <span class="name">Pi-hole</span><br>
      <span class="detail">Blocklists, per-device rules and the query log.</span>
    </a>
    {{end}}
    <a class="card" href="{{.DocsURL}}">
      <span class="name">Docs</span><br>
      <span class="detail">How this works and how to fix it.</span>
    </a>
  </div>

  {{if .ResetOffNetwork}}
  <h2 id="reset">Reset this server</h2>
  <div class="card reset">
    <p class="detail">Reset is off while the hub is open to the home network (HUB_BIND). Set HUB_BIND back to
      127.0.0.1 and restart the hub to use it.</p>
  </div>
  {{end}}
  {{if .CanReset}}
  <h2 id="reset">Reset this server</h2>
  <div class="card reset">
    <p class="detail">Gives this server a new ID. Every device and friend using it loses DNS until they add the new ID
      and mesh address in their FIPS app (DNS override). The old key, allow list and fips.yaml are saved to
      <code>cfg/backups/</code> first and never deleted.</p>
    <form method="post" action="/reset">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <label class="choice"><input type="radio" name="mode" value="keys" required>
        <span><strong>Roll keys</strong><br><span class="detail">A new node key (nsec/npub), then the FIPS node restarts.
          Allowed devices and peers stay as they are.</span></span></label>
      <label class="choice"><input type="radio" name="mode" value="keys+peers">
        <span><strong>Roll keys and reset peers</strong><br><span class="detail">The same, plus: the allow list is emptied
          (nobody gets DNS until allowed again) and fips.yaml's peers go back to the starter public set.</span></span></label>
      <label for="reset-confirm">Type RESET to confirm</label>
      <input type="text" id="reset-confirm" name="confirm" autocomplete="off" spellcheck="false" required pattern="RESET">
      <div class="actions"><button class="btn danger" type="submit">Reset</button></div>
    </form>
  </div>
  {{end}}

  <h2>Worth knowing</h2>
  <p class="caveat">If this server can't be reached, devices that use it can't look anything up
    (they don't fall back to another resolver). Away from home they need a way to reach it.</p>
  <p class="caveat">The allow list is the only thing deciding who may use this DNS. Remove a device
    here as soon as it is lost or given away.</p>

  <footer>Checked at {{.GeneratedAt}} · {{if .Login}}this page is open to your home network, behind the dashboard password.
    <form method="post" action="/logout" style="display:inline"><button type="submit">Sign out</button></form>{{else}}this page is served only to this computer.{{end}}</footer>
</main>
<script src="/assets/qrcode.js"></script>
<script>
  (function () {
    var el = document.getElementById('qr');
    if (!el || typeof qrcode !== 'function') return;
    var q = qrcode(0, 'M');
    q.addData(el.getAttribute('data-npub'));
    q.make();
    el.innerHTML = q.createSvgTag({ cellSize: 4, margin: 2 });
  })();
</script>
</body>
</html>
`
