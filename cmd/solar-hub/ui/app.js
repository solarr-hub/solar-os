const state = {
  view: 'summary',
  category: 'all',
  auth: { authenticated: false, setup_required: false, user: null },
  metrics: null,
  nodes: [],
  truenas: { connected: false, disks: [], unused_disks: [], pools: [], shares: [], apps: [], instances: [], alerts: [], services: [], snapshots: [] },
  catalog: { apps: [], games: [], vms: [] },
  ingress: { cloudflare_connected: false, cloudflare: {}, routes: [] },
  vpnSaved: { configured: false, config: {} },
  vpnLive: { reachable: false },
  peers: [],
  tasks: [],
  autoOpen: false
};
let metricsTimer = null;
let fastPollTimer = null;
const knownTaskStatus = {};

function toast(msg, kind = 'info') {
  const stack = document.getElementById('toastStack');
  if (!stack) return;
  const el = document.createElement('div');
  el.className = `toast ${kind}`;
  const dotCls = kind === 'ok' ? 'ok' : (kind === 'err' ? 'err' : 'warn');
  el.innerHTML = `<span class="dot ${dotCls}" style="margin-top:4px;"></span><div style="flex:1;line-height:1.45;">${msg}</div>`;
  el.onclick = () => el.remove();
  stack.appendChild(el);
  setTimeout(() => { if (el.parentNode) el.remove(); }, kind === 'err' ? 6500 : 4200);
}

async function copyText(text) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
    } else {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      ta.remove();
    }
    toast('Copied to clipboard!', 'ok');
  } catch (e) {
    toast('Could not copy automatically — select the text manually', 'err');
  }
}

async function withBusy(btn, label, fn) {
  if (!btn || btn.disabled) return;
  const orig = btn.innerHTML;
  btn.disabled = true;
  btn.innerHTML = `<span class="spinner"></span> ${label}`;
  try {
    await fn();
  } catch (e) {
    toast(e && e.message ? e.message : 'Request failed', 'err');
  } finally {
    btn.disabled = false;
    btn.innerHTML = orig;
  }
}

async function apiAction(url, opts, okMsg) {
  try {
    const res = await fetch(url, opts);
    const d = await res.json().catch(() => ({}));
    if (!res.ok) {
      toast(d.error || `Request failed (HTTP ${res.status})`, 'err');
      return { ok: false, data: d };
    }
    if (okMsg) toast(okMsg, 'ok');
    return { ok: true, data: d };
  } catch (e) {
    toast('Connection error: ' + (e.message || 'unreachable'), 'err');
    return { ok: false, data: {} };
  }
}

const CIRC = 2 * Math.PI * 25;

function setRing(id, pct) {
  const el = document.getElementById(id);
  if (!el) return;
  el.style.strokeDashoffset = (CIRC * (1 - Math.max(0, Math.min(100, pct || 0)) / 100)).toFixed(2);
}

function fmtBytes(b) {
  if (!b) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let i = 0, v = b;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return `${v.toFixed(v >= 100 ? 0 : 1)} ${u[i]}`;
}

function fmtUptime(sec) {
  if (!sec) return '--';
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
  return d > 0 ? `${d}d ${h}h ${m}m` : `${h}h ${m}m`;
}

function defaultPoolMount() {
  const p = (state.truenas.pools || [])[0];
  return p ? `/mnt/${p.name}` : '/mnt/tank';
}

const VIEW_LABELS = {
  summary: 'Home',
  apps: 'Apps',
  arcade: 'Arcade',
  ai: 'AI Search',
  folders: 'Shared Folders',
  storage: 'Storage',
  vms: 'Virtual Machines',
  network: 'Remote Access',
  backups: 'Backups',
  health: 'System & Cluster'
};

function switchView(viewName, crumbTitle) {
  state.view = viewName;
  document.querySelectorAll('.nav-item, #mobileDock button').forEach(b => b.classList.toggle('active', b.dataset.view === viewName));
  document.querySelectorAll('.view').forEach(v => v.classList.toggle('active', v.id === 'view-' + viewName));
  const label = crumbTitle || VIEW_LABELS[viewName] || (viewName.charAt(0).toUpperCase() + viewName.slice(1));
  document.getElementById('breadcrumb').innerHTML = `<strong>${label}</strong>`;
  if (viewName === 'ai') loadAIStatus();
}

function openModal(id) { document.getElementById(id).classList.add('open'); }
function closeModals() {
  document.querySelectorAll('.modal-backdrop').forEach(m => m.classList.remove('open'));
  const dr = document.getElementById('activityDrawer');
  if (dr) dr.classList.remove('open');
  const cp = document.getElementById('cmdPalette');
  if (cp) cp.classList.remove('open');
}

// Theme (Light/Dark) & Accent Color Persistence
function applyThemePrefs() {
  const theme = localStorage.getItem('solar_theme') || 'dark';
  const accent = localStorage.getItem('solar_accent') || 'amber';
  document.documentElement.setAttribute('data-theme', theme);
  document.documentElement.setAttribute('data-accent', accent);
  const tBtn = document.getElementById('themeToggleBtn');
  if (tBtn) tBtn.innerHTML = theme === 'light' ? '&#9728;' : '&#9790;';
  document.querySelectorAll('.accent-dot').forEach(d => d.classList.toggle('active', d.dataset.accent === accent));
}
applyThemePrefs();
document.getElementById('themeToggleBtn').addEventListener('click', () => {
  const cur = localStorage.getItem('solar_theme') || 'dark';
  const next = cur === 'dark' ? 'light' : 'dark';
  localStorage.setItem('solar_theme', next);
  applyThemePrefs();
  if (state.auth && state.auth.authenticated) {
    renderTrueNASViews();
    renderCatalog();
    renderIngressAndBackups();
    renderHome();
  }
  toast(`Switched to ${next} mode`, 'ok');
});
document.querySelectorAll('.accent-dot').forEach(btn => btn.addEventListener('click', () => {
  localStorage.setItem('solar_accent', btn.dataset.accent);
  applyThemePrefs();
}));

// Raycast-Style Command Palette (Ctrl+K)
let cmdSelectedIdx = 0;
let cmdItems = [];
function openCommandPalette() {
  const cp = document.getElementById('cmdPalette');
  cp.classList.add('open');
  const inp = document.getElementById('cmdInput');
  inp.value = '';
  cmdSelectedIdx = 0;
  renderCommandPalette('');
  setTimeout(() => inp.focus(), 20);
}
function buildCommandList(q) {
  const host = location.hostname || '127.0.0.1';
  const installed = new Set(((state.truenas || {}).apps || []).map(a => (a.name || '').toLowerCase()));
  const all = [];
  const addApp = (slug, name, port, desc) => all.push({ group: 'Open App', icon: slug, label: name, sub: desc, run: () => window.open(`http://${host}:${port}`, '_blank', 'noopener') });
  if (installed.has('solar-media')) addApp('solar-media', 'Solar Media', 8097, 'Watch movies & TV');
  if (installed.has('immich')) addApp('immich', 'Immich Photos', 2283, 'Private photo backup');
  if (installed.has('solar-media-suite')) {
    addApp('seerr', 'Seerr', 5055, 'Request movies & TV');
    addApp('jellyfin', 'Jellyfin', 8096, 'Media server');
    addApp('pinchflat', 'Pinchflat', 8945, 'YouTube archiver');
    addApp('qui', 'Qui Downloads', 7476, 'VPN downloads');
    addApp('prowlarr', 'Prowlarr', 9696, 'Indexers');
    addApp('radarr', 'Radarr', 7878, 'Movies automation');
    addApp('sonarr', 'Sonarr', 8989, 'TV automation');
  }
  if (installed.has('solar-home-life')) {
    addApp('home-assistant', 'Home Assistant', 8123, 'Smart home hub');
    addApp('mealie', 'Mealie', 9925, 'Recipes & meal planner');
    addApp('uptime-kuma', 'Uptime Kuma', 3001, 'Service monitoring');
  }
  if (installed.has('solar-ai-chat')) addApp('open-webui', 'Open WebUI', 3000, 'Private AI chat');
  if (installed.has('solar-privacy')) {
    addApp('adguard-home', 'AdGuard Home', 3080, 'Ad blocker');
    addApp('vaultwarden', 'Vaultwarden', 8222, 'Password vault');
  }
  for (const [v, lbl] of Object.entries(VIEW_LABELS)) {
    all.push({ group: 'Navigate', label: lbl, sub: 'Open view', run: () => switchView(v) });
  }
  all.push(
    { group: 'Actions', label: 'Open Setup Wizard', sub: 'Guided 6-step server setup', run: () => openGuidedWizard() },
    { group: 'Actions', label: 'Run 20-Point Diagnostics', sub: 'Check drives, VPN, ZFS & memory', run: () => { switchView('health'); document.getElementById('runHealthBtn').click(); } },
    { group: 'Actions', label: 'Take ZFS Snapshot', sub: 'Instant zero-copy backup', run: () => openSnapModal() },
    { group: 'Actions', label: 'Add Gaming / AI PC', sub: 'Pair another computer to cluster', run: () => document.getElementById('openJoinBtn').click() },
    { group: 'Actions', label: 'Toggle Light / Dark Mode', sub: 'Switch appearance theme', run: () => document.getElementById('themeToggleBtn').click() }
  );
  const ql = (q || '').trim().toLowerCase();
  const filtered = ql ? all.filter(it => it.label.toLowerCase().includes(ql) || it.sub.toLowerCase().includes(ql) || it.group.toLowerCase().includes(ql)) : all.slice(0, 14);
  if (ql) {
    filtered.push({ group: 'Local AI File Search', label: `Search your files for "${q.trim()}"`, sub: 'Private semantic search across Documents & Photos', run: () => { switchView('ai'); document.getElementById('aiQueryInput').value = q.trim(); runAISearch(); } });
  }
  return filtered;
}
function renderCommandPalette(q) {
  cmdItems = buildCommandList(q);
  if (cmdSelectedIdx >= cmdItems.length) cmdSelectedIdx = 0;
  let html = '', lastGroup = '';
  cmdItems.forEach((it, i) => {
    if (it.group !== lastGroup) { html += `<div class="cmd-group">${it.group}</div>`; lastGroup = it.group; }
    const ico = it.icon ? `<div class="mini-ico">${iconMarkup(it.icon, it.label)}</div>` : '';
    html += `<button type="button" class="cmd-item ${i===cmdSelectedIdx?'active':''}" data-cmd-idx="${i}"><div style="display:flex;align-items:center;gap:10px;">${ico}<div><strong>${it.label}</strong><div style="font-size:11.5px;color:var(--muted);">${it.sub}</div></div></div><span style="font-size:11px;color:var(--dim);">&crarr;</span></button>`;
  });
  document.getElementById('cmdList').innerHTML = html;
  document.querySelectorAll('[data-cmd-idx]').forEach(b => b.onclick = () => {
    const idx = parseInt(b.dataset.cmdIdx, 10);
    closeModals();
    if (cmdItems[idx]) cmdItems[idx].run();
  });
}
document.getElementById('globalSearch').addEventListener('click', openCommandPalette);
document.getElementById('cmdPalette').addEventListener('click', e => { if (e.target.id === 'cmdPalette') closeModals(); });
document.getElementById('cmdInput').addEventListener('input', e => { cmdSelectedIdx = 0; renderCommandPalette(e.target.value); });
document.getElementById('cmdInput').addEventListener('keydown', e => {
  if (e.key === 'ArrowDown') { e.preventDefault(); cmdSelectedIdx = (cmdSelectedIdx + 1) % Math.max(1, cmdItems.length); renderCommandPalette(e.target.value); }
  else if (e.key === 'ArrowUp') { e.preventDefault(); cmdSelectedIdx = (cmdSelectedIdx - 1 + Math.max(1, cmdItems.length)) % Math.max(1, cmdItems.length); renderCommandPalette(e.target.value); }
  else if (e.key === 'Enter' && cmdItems[cmdSelectedIdx]) { e.preventDefault(); const fn = cmdItems[cmdSelectedIdx].run; closeModals(); fn(); }
});

document.getElementById('renameServerBtn').addEventListener('click', async () => {
  const cur = (state.auth && state.auth.server_name) || 'Home Server';
  const next = prompt('Rename your server:', cur);
  if (!next || !next.trim()) return;
  const r = await apiAction('/api/v1/profile', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ server_name: next.trim() }) }, `Server renamed to "${next.trim()}"`);
  if (r.ok) {
    state.auth.server_name = next.trim();
    renderTrueNASViews();
    renderHome();
  }
});

document.getElementById('brandHomeBtn').addEventListener('click', () => switchView('summary'));
document.getElementById('openActivityBtn').addEventListener('click', () => document.getElementById('activityDrawer').classList.add('open'));
document.getElementById('liveJobBar').addEventListener('click', () => document.getElementById('activityDrawer').classList.add('open'));
document.getElementById('closeActivityBtn').addEventListener('click', () => document.getElementById('activityDrawer').classList.remove('open'));
document.getElementById('activityDrawer').addEventListener('click', e => { if (e.target.id === 'activityDrawer') e.target.classList.remove('open'); });
document.querySelectorAll('.nav-item, #mobileDock button').forEach(b => b.addEventListener('click', () => switchView(b.dataset.view)));
document.querySelectorAll('[data-jump]').forEach(b => b.addEventListener('click', () => switchView(b.dataset.jump)));
document.querySelectorAll('[data-close]').forEach(b => b.addEventListener('click', closeModals));
document.querySelectorAll('.modal-backdrop').forEach(m => m.addEventListener('click', e => { if (e.target === m) closeModals(); }));
document.addEventListener('keydown', e => {
  if (e.key === 'Escape') closeModals();
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); openCommandPalette(); }
});

function renderAreaChart(svgId, seriesList, maxY, ySuffix) {
  const svg = document.getElementById(svgId);
  if (!svg) return;
  const W = 500, H = 150, padL = 34, padR = 6, padT = 10, padB = 18;
  const plotW = W - padL - padR, plotH = H - padT - padB;
  const grid = [0, 0.5, 1].map(f => {
    const y = padT + plotH * (1 - f);
    return `<line class="grid-line" x1="${padL}" y1="${y}" x2="${W-padR}" y2="${y}"/><text class="axis-label" x="2" y="${y+3}">${Math.round(maxY*f)}${ySuffix}</text>`;
  }).join('');
  const paths = seriesList.map(s => {
    const pts = s.values || [];
    if (pts.length < 2) return '';
    const step = plotW / Math.max(1, pts.length - 1);
    const coords = pts.map((v, i) => [(padL + i * step).toFixed(1), (padT + plotH * (1 - Math.min(1, Math.max(0, v / (maxY || 1))))).toFixed(1)]);
    const line = coords.map((c, i) => (i === 0 ? `M${c[0]},${c[1]}` : `L${c[0]},${c[1]}`)).join(' ');
    return `<path d="${line} L${coords[coords.length-1][0]},${padT+plotH} L${coords[0][0]},${padT+plotH} Z" fill="${s.fill}"/><path d="${line}" fill="none" stroke="${s.stroke}" stroke-width="1.8"/>`;
  }).join('');
  svg.innerHTML = grid + paths;
}

function renderMetrics() {
  const m = state.metrics;
  if (!m || !m.current) return;
  const cpu = m.current.cpu_pct || 0;
  const memPct = m.current.mem_pct || 0;
  const usedGB = (m.current.mem_used_mb || 0) / 1024;
  const totalGB = (m.current.mem_total_mb || 0) / 1024;

  setRing('ringCpu', cpu);
  document.getElementById('valCpu').textContent = cpu.toFixed(1) + '%';
  document.getElementById('subCpu').textContent = `${m.cpu_cores} cores · ${m.os}/${m.arch}`;
  document.getElementById('legCpu').textContent = cpu.toFixed(1) + '%';

  setRing('ringMem', memPct);
  document.getElementById('valMem').textContent = memPct.toFixed(1) + '%';
  document.getElementById('subMem').textContent = totalGB > 0 ? `${usedGB.toFixed(1)} / ${totalGB.toFixed(1)} GB` : '--';
  document.getElementById('legMem').textContent = memPct.toFixed(1) + '%';

  document.getElementById('subUptime').textContent = 'Uptime ' + fmtUptime(m.uptime_seconds);
  document.getElementById('legRx').textContent = (m.current.net_rx_kbps || 0).toFixed(1) + ' KB/s';
  document.getElementById('legTx').textContent = (m.current.net_tx_kbps || 0).toFixed(1) + ' KB/s';

  const hist = m.history || [];
  renderAreaChart('chartCpuMem', [
    { values: hist.map(p => p.mem_pct), stroke: '#a855f7', fill: 'rgba(168,85,247,0.12)' },
    { values: hist.map(p => p.cpu_pct), stroke: '#3b82f6', fill: 'rgba(59,130,246,0.16)' }
  ], 100, '%');
  const maxNet = Math.max(100, ...hist.map(p => Math.max(p.net_rx_kbps || 0, p.net_tx_kbps || 0)));
  renderAreaChart('chartNet', [
    { values: hist.map(p => p.net_rx_kbps || 0), stroke: '#22c55e', fill: 'rgba(34,197,94,0.14)' },
    { values: hist.map(p => p.net_tx_kbps || 0), stroke: '#f59e0b', fill: 'rgba(245,158,11,0.12)' }
  ], Math.ceil(maxNet / 50) * 50, 'K');
}

function renderClusterAndTree() {
  const nodes = state.nodes || [];
  const online = nodes.filter(n => n.status === 'online').length;
  document.getElementById('valNodes').textContent = `${online} / ${nodes.length} Online`;
  setRing('ringNodes', nodes.length ? (online / nodes.length) * 100 : 0);

  document.getElementById('nodesTableBody').innerHTML = nodes.map(n => {
    const mem = n.hardware.memory_total_mb ? `${(n.hardware.memory_total_mb/1024).toFixed(0)} GB` : '--';
    const gpuStr = (n.hardware.gpus && n.hardware.gpus.length) ? ` · ${n.hardware.gpus[0].name}` : '';
    return `<tr><td><strong>${n.hostname}</strong></td><td>${n.role}</td><td>${n.hardware.cpu_cores}c · ${mem} · ${n.hardware.os}${gpuStr}</td><td><span class="badge ${n.status}">${n.status}</span></td></tr>`;
  }).join('');

  const tn = state.truenas;
  const srvLabel = (state.auth && state.auth.server_name && state.auth.server_name !== 'truenas')
    ? state.auth.server_name
    : 'Home Server';
  let tree = `<div class="tree-row selected" onclick="switchView('summary','Datacenter')"><span class="dot ok"></span><span>Cluster</span><span class="tree-metric">${nodes.length} node${nodes.length===1?'':'s'}</span></div><div class="tree-children">`;
  for (const n of nodes) {
    const dCls = n.status === 'online' ? 'ok' : (n.status === 'sleeping' ? 'warn' : 'err');
    const isHub = n.id === 'hub-local';
    const cpu = isHub && state.metrics ? state.metrics.current.cpu_pct.toFixed(0) + '% CPU' : n.role;
    const label = isHub ? srvLabel : n.hostname;
    tree += `<div class="tree-row" onclick="switchView('${isHub && tn.connected ? 'storage' : 'summary'}','${label}')"><span class="dot ${dCls}"></span><span>${label}</span><span class="tree-metric">${cpu}</span></div>`;
    if (isHub && tn.connected) {
      tree += `<div class="tree-children">`;
      for (const p of (tn.pools || [])) tree += `<div class="tree-row" onclick="switchView('storage','Pool: ${p.name}')"><span class="dot ${p.healthy?'ok':'err'}"></span><span>Pool: ${p.name}</span><span class="tree-metric">${fmtBytes(p.size)}</span></div>`;
      for (const a of (tn.apps || [])) tree += `<div class="tree-row" onclick="switchView('apps','${a.name}')"><span class="dot ${a.state==='RUNNING'?'ok':'dim'}"></span><span>${a.name}</span></div>`;
      for (const v of (tn.instances || [])) tree += `<div class="tree-row" onclick="switchView('vms','${v.name}')"><span class="dot ${v.status==='RUNNING'?'ok':'dim'}"></span><span>${v.name}</span></div>`;
      tree += `</div>`;
    }
  }
  tree += `</div>`;
  document.getElementById('clusterTree').innerHTML = tree;
}

function renderTrueNASViews() {
  const tn = state.truenas;
  document.getElementById('navPoolsCount').textContent = (tn.pools || []).length;
  document.getElementById('navSharesCount').textContent = (tn.shares || []).length;
  document.getElementById('navAppsCount').textContent = (tn.apps || []).length;
  document.getElementById('navVMsCount').textContent = (tn.instances || []).length;
  document.getElementById('tnDisconnectBtn').style.display = tn.connected ? 'inline-flex' : 'none';

  if (tn.connected) {
    document.getElementById('tnDot').className = 'dot ok';
    const friendlyName = (state.auth && state.auth.server_name && state.auth.server_name !== 'truenas')
      ? state.auth.server_name
      : 'Home Server';
    document.getElementById('tnPillLabel').textContent = friendlyName;
    document.getElementById('tnBanner').style.display = 'none';
    document.getElementById('summaryConnectBtn').style.display = 'none';
    const total = (tn.pools || []).reduce((a, p) => a + (p.size || 0), 0);
    const alloc = (tn.pools || []).reduce((a, p) => a + (p.allocated || 0), 0);
    const pct = total > 0 ? (alloc / total) * 100 : 0;
    setRing('ringPool', pct);
    document.getElementById('valPool').textContent = total > 0 ? pct.toFixed(1) + '%' : '0 Pools';
    document.getElementById('subPool').textContent = total > 0 ? `${fmtBytes(alloc)} / ${fmtBytes(total)}` : 'Ready to create pool';
  } else {
    document.getElementById('tnDot').className = 'dot dim';
    document.getElementById('tnPillLabel').textContent = 'Storage Offline';
    document.getElementById('tnBanner').style.display = 'flex';
    document.getElementById('summaryConnectBtn').style.display = 'inline-flex';
    setRing('ringPool', 0);
    document.getElementById('valPool').textContent = '--';
    document.getElementById('subPool').textContent = 'Not connected';
  }

  // Summary Workloads
  if (!tn.connected) {
    document.getElementById('workloadsSummary').innerHTML = `<div style="color:var(--muted);font-size:12.5px;padding:12px 0;">Connect TrueNAS SCALE to manage running apps and VMs.</div>`;
  } else {
    const rows = [
      ...(tn.apps || []).map(a => `<tr><td><strong>${a.name}</strong></td><td>App</td><td><span class="badge ${a.state.toLowerCase()}">${a.state}</span></td><td style="text-align:right"><button class="btn ghost sm" onclick="tnAppAct('${a.name}','${a.state==='RUNNING'?'stop':'start'}')">${a.state==='RUNNING'?'Stop':'Start'}</button></td></tr>`),
      ...(tn.instances || []).map(v => `<tr><td><strong>${v.name}</strong></td><td>${v.type}</td><td><span class="badge ${v.status.toLowerCase()}">${v.status}</span></td><td style="text-align:right"><button class="btn ghost sm" onclick="tnVmAct('${v.id}','${v.status==='RUNNING'?'stop':'start'}')">${v.status==='RUNNING'?'Stop':'Start'}</button></td></tr>`)
    ];
    document.getElementById('workloadsSummary').innerHTML = rows.length ? `<table><thead><tr><th>Name</th><th>Type</th><th>State</th><th></th></tr></thead><tbody>${rows.join('')}</tbody></table>` : `<div style="color:var(--muted);font-size:12.5px;">No apps or VMs deployed yet.</div>`;
  }

  // Storage (HexOS-Beating Segmented ZFS Breakdown + Physical Drive Chassis Sleds)
  if (!tn.connected) {
    document.getElementById('storageContent').innerHTML = `<div class="empty"><h3>Storage Engine Disconnected</h3><p>Reconnect to view physical drive bays, ZFS capacity breakdown, and snapshots.</p><button class="btn" onclick="openModal('modalTrueNAS')">Reconnect</button></div>`;
  } else {
    const datasets = tn.datasets || [];
    const dsUsed = (suffix) => {
      const m = datasets.find(x => (x.name || '').endsWith(suffix));
      return m && m.used ? (m.used.parsed || 0) : 0;
    };
    const poolsHTML = (tn.pools || []).map(p => {
      const total = p.size || 1;
      const pct = ((p.allocated / total) * 100).toFixed(1);
      const segs = [
        { label: 'Apps & Docker', bytes: dsUsed('/.ix-apps') + dsUsed('/ix-apps') + dsUsed('/solar/appdata'), color: '#3b82f6' },
        { label: 'Media', bytes: dsUsed('/solar/data'), color: '#f59e0b' },
        { label: 'Photos', bytes: dsUsed('/solar/photos'), color: '#ec4899' },
        { label: 'Documents', bytes: dsUsed('/solar/documents'), color: '#a855f7' },
        { label: 'Games', bytes: dsUsed('/solar/gameservers'), color: '#10b981' },
        { label: 'Backups', bytes: dsUsed('/solar/backups'), color: '#06b6d4' }
      ].filter(s => s.bytes >= 1048576);
      const accounted = segs.reduce((a, b) => a + b.bytes, 0);
      if (p.allocated > accounted + 1048576) segs.push({ label: tn.docker_pool === p.name ? 'Docker Images & ZFS' : 'System / ZFS', bytes: p.allocated - accounted, color: '#64748b' });
      const segBar = segs.map(s => `<div class="seg-slice" style="width:${Math.max(1.2, (s.bytes / total) * 100).toFixed(2)}%;background:${s.color};" title="${s.label}: ${fmtBytes(s.bytes)}"></div>`).join('');
      const segLeg = segs.map(s => `<span><i class="dot" style="background:${s.color}"></i>${s.label} <b>${fmtBytes(s.bytes)}</b></span>`).join('') + `<span><i class="dot" style="background:rgba(148,163,184,0.3)"></i>Free <b>${fmtBytes(p.free)}</b></span>`;
      return `
        <div class="card" style="margin-bottom:14px;">
          <div class="card-head">
            <div style="display:flex;align-items:center;gap:10px;">
              <span class="dot ${p.healthy?'ok pulse':'err'}"></span>
              <div style="font-size:18px;font-weight:800;letter-spacing:-0.02em;">${p.name}</div>
              <span class="badge ${p.healthy?'ok':'err'}">${p.healthy ? 'Healthy' : p.status}</span>
              ${tn.docker_pool === p.name ? `<span class="badge info">Apps Pool</span>` : ''}
            </div>
            <div style="display:flex;gap:6px;flex-wrap:wrap;">
              <button class="btn ghost sm" onclick="initSolarPool('${p.name}')">Verify Solar Folders</button>
              <button class="btn ghost sm" onclick="scrubPool(${p.id})">Scrub Pool</button>
              <button class="btn sm" onclick="openSnapModal()">+ Snapshot</button>
            </div>
          </div>
          <div style="display:flex;justify-content:space-between;align-items:baseline;margin-bottom:10px;">
            <div style="font-size:24px;font-weight:800;font-variant-numeric:tabular-nums;">${fmtBytes(p.free)} <span style="font-size:13px;font-weight:500;color:var(--muted);">free of ${fmtBytes(p.size)}</span></div>
            <div style="font-size:13px;font-weight:700;color:var(--muted);">${pct}% used</div>
          </div>
          <div class="seg-bar">${segBar}</div>
          <div class="seg-legend">${segLeg}</div>
        </div>`;
    }).join('');

    const disksHTML = `
      <div class="card">
        <div class="card-head">
          <div class="card-title">Physical Drive Bays (${(tn.disks||[]).length} Drives &middot; ${(tn.unused_disks||[]).length} Unassigned)</div>
          <div style="display:flex;gap:6px;">
            ${tn.docker_pool ? `<span class="badge ok">Docker: ${tn.docker_pool}</span>` : `<span class="badge warn">Docker: Unassigned</span>`}
            ${tn.virt_pool ? `<span class="badge ok">VMs: ${tn.virt_pool}</span>` : `<span class="badge warn">VMs: Unassigned</span>`}
          </div>
        </div>
        <div class="chassis-grid">
          ${(tn.disks||[]).map((d, idx) => {
            const isUnused = (tn.unused_disks||[]).some(u => u.name === d.name);
            const isBoot = !isUnused && (!d.pool || d.pool === 'boot-pool');
            const sledColor = isBoot ? '#3b82f6' : (isUnused ? '#f59e0b' : '#22c55e');
            const roleLabel = isBoot ? 'OS BOOT DRIVE' : (d.pool ? 'POOL: ' + d.pool.toUpperCase() : 'READY TO ADD');
            const temp = d.temperature ? `${d.temperature}°C` : 'SMART OK';
            return `
              <div class="drive-sled" style="--sled-color:${sledColor}">
                <div style="display:flex;justify-content:space-between;align-items:center;">
                  <div style="display:flex;align-items:center;gap:8px;"><span class="drive-led"></span><strong style="font-size:14px;">Bay ${idx+1} &middot; /dev/${d.name}</strong></div>
                  <span class="badge ${isBoot?'info':(isUnused?'warn':'ok')}">${d.type||'DISK'}</span>
                </div>
                <div style="font-size:12.5px;color:var(--muted);">${d.model || 'Storage Drive'}</div>
                <div style="display:flex;justify-content:space-between;align-items:center;font-size:12px;margin-top:4px;">
                  <strong style="font-size:15px;">${fmtBytes(d.size)}</strong>
                  <span style="color:var(--dim);">${temp}</span>
                </div>
                <div style="display:flex;justify-content:space-between;font-size:11px;color:var(--dim);padding-top:6px;border-top:1px solid var(--border);">
                  <span>${roleLabel}</span>
                  <span style="font-family:monospace;">${(d.serial || '').slice(0,14)}</span>
                </div>
              </div>`;
          }).join('')}
        </div>
      </div>`;
    document.getElementById('storageContent').innerHTML = poolsHTML + disksHTML;

    const snaps = tn.snapshots || [];
    document.getElementById('snapshotsContent').innerHTML = `
      <div class="card">
        <div class="card-head"><div class="card-title">ZFS Point-in-Time Snapshots (${snaps.length})</div><button class="btn ghost sm" onclick="openSnapModal()">+ Take Snapshot</button></div>
        ${snaps.length ? `<div class="grid-cards">${snaps.map(s => `
          <div class="action-card" style="padding:13px 15px;">
            <div>
              <div style="font-weight:700;font-size:13.5px;">${s.snapshot_name}</div>
              <div style="font-family:monospace;font-size:11.5px;color:var(--muted);margin-top:3px;">${s.dataset}</div>
            </div>
            <div style="display:flex;gap:6px;">
              <button class="btn ghost xs" onclick="rollbackSnap('${s.id}')">Rollback</button>
              <button class="btn danger xs" onclick="deleteSnap('${s.id}')">Delete</button>
            </div>
          </div>`).join('')}</div>`
        : '<div style="color:var(--muted);font-size:13px;">No snapshots yet. Click <strong>+ Take Snapshot</strong> before major changes for instant zero-copy rollback.</div>'}
      </div>`;
  }

  // Shared Folders (Visual HexOS-Beating Cards + 1-Click Windows/Mac SMB Copy + App Safety Badges!)
  const hostIP = location.hostname || '127.0.0.1';
  const folderApps = {
    media: { color: '#f59e0b', apps: 'Jellyfin, Solar Media, Radarr, Sonarr, Pinchflat' },
    photos: { color: '#ec4899', apps: 'Immich Photos, Local AI Search' },
    documents: { color: '#a855f7', apps: 'Paperless-ngx, Syncthing, Local AI Search' },
    backups: { color: '#06b6d4', apps: 'Buddy Backup, Solar Seed' }
  };
  if (!tn.connected) {
    document.getElementById('foldersContent').innerHTML = `<div class="empty"><h3>Storage Disconnected</h3><p>Reconnect storage to manage network folders.</p><button class="btn" onclick="openModal('modalTrueNAS')">Reconnect</button></div>`;
  } else {
    const shares = tn.shares || [];
    document.getElementById('foldersContent').innerHTML = shares.length
      ? `<div class="folder-grid">${shares.map(s => {
          const meta = folderApps[(s.name || '').toLowerCase()] || { color: '#3b82f6', apps: 'Network File Share' };
          const winPath = `\\\\${hostIP}\\${s.name}`;
          const macPath = `smb://${hostIP}/${s.name}`;
          return `
            <div class="folder-card">
              <div style="display:flex;justify-content:space-between;align-items:flex-start;gap:10px;">
                <div style="display:flex;align-items:center;gap:12px;">
                  <div class="folder-ico" style="background:${meta.color}22;color:${meta.color};border:1px solid ${meta.color}44;">
                    <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/></svg>
                  </div>
                  <div>
                    <div style="font-size:16px;font-weight:800;letter-spacing:-0.02em;">${s.name}</div>
                    <div style="font-size:11.5px;color:var(--muted);margin-top:2px;">Used by ${meta.apps}</div>
                  </div>
                </div>
                <span class="badge ${s.guestok ? 'warn' : 'ok'}">${s.guestok ? 'Public' : 'Private'}</span>
              </div>
              <div class="path-pill">
                <span style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">${winPath}</span>
                <div style="display:flex;gap:5px;flex-shrink:0;">
                  <button class="btn ghost xs" onclick="copyText('${winPath.replace(/\\/g, '\\\\')}')">Win</button>
                  <button class="btn ghost xs" onclick="copyText('${macPath}')">Mac</button>
                </div>
              </div>
              <div style="display:flex;justify-content:space-between;align-items:center;gap:8px;padding-top:8px;border-top:1px solid var(--border);">
                <span style="font-family:monospace;font-size:11.5px;color:var(--dim);">${s.path}</span>
                <div style="display:flex;gap:6px;">
                  <button class="btn ghost sm" onclick="browseFiles('${s.path}')">Browse</button>
                  <button class="btn danger sm" onclick="deleteShareSafe(${s.id},'${s.name.replace(/'/g,'')}','${meta.apps.replace(/'/g,'')}')">Delete</button>
                </div>
              </div>
            </div>`;
        }).join('')}</div>`
      : `<div class="empty"><h3>No Shared Folders Yet</h3><p>Create a shared folder to access files from Windows Explorer, macOS Finder, and your phone.</p><button class="btn sm" onclick="document.getElementById('newShareBtn').click()">+ New Folder</button></div>`;
  }

  // Installed Apps — Rich Visual Stack Cards (NO MORE UGLY RAW TABLE!)
  const stackMetaMap = {
    'solar-media-suite': { icon: 'jellyfin', title: 'Movies, TV & Music Suite', port: 8096, desc: 'Jellyfin, Seerr, Pinchflat, Qui, qBittorrent (VPN) & *arr stack' },
    'solar-media': { icon: 'solar-media', title: 'Solar Media Player', port: 8097, desc: 'Clean modern web player for your Jellyfin library' },
    'immich': { icon: 'immich', title: 'Immich Photos', port: 2283, desc: 'Private phone photo & video backup with local AI' },
    'solar-home-life': { icon: 'home-assistant', title: 'Smart Home & Kitchen', port: 8123, desc: 'Home Assistant, Mealie recipes & Uptime Kuma' },
    'solar-cloudflared': { icon: 'cloudflare', title: 'Cloudflare Tunnel', port: 0, desc: 'Encrypted zero-port-forward remote access connector' },
    'solar-ai-chat': { icon: 'ollama', title: 'Private Local AI Chat', port: 3000, desc: 'Ollama + Open WebUI local LLM stack' },
    'solar-privacy': { icon: 'adguard-home', title: 'Ad-Blocking & Passwords', port: 3080, desc: 'AdGuard Home, Vaultwarden & Pocket ID' },
    'solar-docs-cloud': { icon: 'paperless-ngx', title: 'Paperless Docs & Sync', port: 8001, desc: 'Paperless-ngx OCR & Syncthing' }
  };
  document.getElementById('installedAppsWrap').innerHTML = tn.connected && (tn.apps || []).length
    ? `<div class="section-head" style="margin-top:0;"><h2>Installed &amp; Running <span class="section-sub">${tn.apps.length} active stack(s)</span></h2></div>
       <div class="installed-grid">${tn.apps.map(a => {
         const meta = stackMetaMap[a.name.toLowerCase()] || { icon: a.name, title: a.name, port: 0, desc: 'Installed container app' };
         const stLow = (a.state || '').toLowerCase();
         const stLabel = stLow === 'running' ? 'Running' : (stLow === 'deploying' ? 'Starting...' : (stLow === 'stopped' ? 'Stopped' : 'Needs Attention'));
         const stCls = stLow === 'running' ? 'ok' : (stLow === 'deploying' ? 'warn' : 'err');
         return `
           <div class="installed-card">
             <div style="display:flex;justify-content:space-between;align-items:flex-start;gap:10px;">
               <div style="display:flex;align-items:center;gap:11px;">
                 <div class="cat-ico">${iconMarkup(meta.icon, meta.title)}</div>
                 <div>
                   <div style="font-size:15px;font-weight:700;">${meta.title}</div>
                   <div style="font-size:11.5px;color:var(--muted);margin-top:2px;">${meta.desc}</div>
                 </div>
               </div>
               <span class="badge ${stCls}">${stLabel}</span>
             </div>
             <div class="installed-actions">
               ${meta.port ? `<a class="btn xs" href="http://${hostIP}:${meta.port}" target="_blank" rel="noopener" style="text-decoration:none;">Open &nearr;</a>` : ''}
               <button class="btn ghost xs" onclick="openAppLogs('${a.name}')">Logs</button>
               <button class="btn ghost xs" onclick="tnAppAct('${a.name}','${a.state==='RUNNING'?'stop':'start'}')">${a.state==='RUNNING'?'Stop':'Start'}</button>
               <button class="btn ghost xs" onclick="tnAppAct('${a.name}','upgrade')">Update</button>
               <button class="btn danger xs" style="margin-left:auto;" onclick="tnAppAct('${a.name}','delete')">Remove</button>
             </div>
           </div>`;
       }).join('')}</div>` : '';

  // Live VMs
  document.getElementById('liveVmsWrap').innerHTML = tn.connected && (tn.instances || []).length
    ? `<div class="section-head" style="margin-top:0;"><h2>Running Virtual Machines (${tn.instances.length})</h2></div>
       <div class="installed-grid">${tn.instances.map(v => `
         <div class="installed-card">
           <div style="display:flex;justify-content:space-between;align-items:center;">
             <div><strong>${v.name}</strong><div style="font-size:12px;color:var(--muted);margin-top:2px;">${v.type} &middot; ${v.cpu || '--'} vCPU &middot; ${fmtBytes(v.memory)}</div></div>
             <span class="badge ${v.status.toLowerCase()}">${v.status}</span>
           </div>
           <div class="installed-actions">
             <button class="btn ghost xs" onclick="tnVmAct('${v.id}','${v.status==='RUNNING'?'stop':'start'}')">${v.status==='RUNNING'?'Stop':'Start'}</button>
             <button class="btn danger xs" style="margin-left:auto;" onclick="tnVmAct('${v.id}','delete')">Delete</button>
           </div>
         </div>`).join('')}</div>` : '';

  // Health & System Services
  if (!tn.connected) {
    document.getElementById('healthContent').innerHTML = `<div class="card"><div class="card-head"><div class="card-title">System Alerts</div></div><div style="color:var(--muted);font-size:12.5px;">Click <strong>Run 20-Point Diagnostics</strong> above for host checks.</div></div>`;
  } else {
    const alerts = (tn.alerts || []).filter(a => !a.dismissed);
    const svcs = tn.services || [];
    const svcNames = { cifs: 'SMB File Sharing', nfs: 'NFS Shares', ssh: 'SSH Terminal', smartd: 'Drive SMART Health' };
    const svcsHTML = svcs.length ? `<div class="card" style="margin-bottom:14px;"><div class="card-head"><div class="card-title">Core System Services</div></div><div class="grid-cards">${svcs.map(s => `
      <div class="action-card" style="padding:14px 16px;">
        <div style="display:flex;justify-content:space-between;align-items:center;">
          <div style="display:flex;align-items:center;gap:8px;"><span class="dot ${s.state==='RUNNING'?'ok':'dim'}"></span><strong>${svcNames[s.service] || s.service.toUpperCase()}</strong></div>
          <span class="badge ${s.state==='RUNNING'?'ok':'stopped'}">${s.state}</span>
        </div>
        <div style="display:flex;gap:6px;">
          <button class="btn ghost xs" onclick="tnSvcAct('${s.service}','${s.state==='RUNNING'?'stop':'start'}')">${s.state==='RUNNING'?'Stop':'Start'}</button>
          <button class="btn ghost xs" onclick="tnSvcAct('${s.service}','restart')">Restart</button>
        </div>
      </div>`).join('')}</div></div>` : '';
    document.getElementById('healthContent').innerHTML = svcsHTML + `<div class="card"><div class="card-head"><div class="card-title">System Alerts (${alerts.length})</div></div>${
      alerts.length ? alerts.map(a => `<div style="padding:9px 0;border-bottom:1px solid var(--border);display:flex;justify-content:space-between;align-items:center;gap:10px;"><div><span class="badge ${a.level==='CRITICAL'?'err':(a.level==='WARNING'?'warn':'info')}" style="margin-right:8px;">${a.level}</span><span>${a.formatted}</span></div><button class="btn ghost sm" onclick="dismissAlert('${a.uuid}')">Dismiss</button></div>`).join('')
      : '<div style="color:#22c55e;font-size:13.5px;font-weight:600;">&#10003; Zero active system alerts — everything is healthy.</div>'
    }</div>`;
  }
}

const BUNDLED_ICONS = {
  'solar-media': '/ui/icons/solar-media.svg',
  'jellyfin': '/ui/icons/jellyfin.svg',
  'immich': '/ui/icons/immich.svg',
  'seerr': '/ui/icons/seerr.svg',
  'jellyseerr': '/ui/icons/seerr.svg',
  'qbittorrent': '/ui/icons/qbittorrent.svg',
  'qui': '/ui/icons/qui.svg',
  'prowlarr': '/ui/icons/prowlarr.svg',
  'radarr': '/ui/icons/radarr.svg',
  'sonarr': '/ui/icons/sonarr.svg',
  'lidarr': '/ui/icons/lidarr.svg',
  'bazarr': '/ui/icons/bazarr.svg',
  'profilarr': '/ui/icons/profilarr.svg',
  'pinchflat': '/ui/icons/pinchflat.png',
  'adguard-home': '/ui/icons/adguard-home.svg',
  'vaultwarden': '/ui/icons/vaultwarden.svg',
  'ollama': '/ui/icons/ollama.svg',
  'open-webui': '/ui/icons/open-webui.svg',
  'paperless-ngx': '/ui/icons/paperless-ngx.svg',
  'nextcloud': '/ui/icons/nextcloud.svg',
  'audiobookshelf': '/ui/icons/audiobookshelf.svg',
  'navidrome': '/ui/icons/navidrome.svg',
  'home-assistant': '/ui/icons/home-assistant.svg',
  'minecraft': '/ui/icons/minecraft.svg',
  'plex': '/ui/icons/plex.svg',
  'uptime-kuma': '/ui/icons/uptime-kuma.svg',
  'actual-budget': '/ui/icons/actual-budget.svg',
  'mealie': '/ui/icons/mealie.svg',
  'syncthing': '/ui/icons/syncthing.svg',
  'romm': '/ui/icons/romm.svg',
  'frigate': '/ui/icons/frigate.svg',
  'hoarder': '/ui/icons/hoarder.svg',
  'karakeep': '/ui/icons/hoarder.svg',
  'ollama-openwebui': '/ui/icons/ollama.svg',
  'pocket-id': '/ui/icons/pocket-id.svg',
  'beszel': '/ui/icons/beszel.svg',
  'scrutiny': '/ui/icons/scrutiny.svg',
  'pairdrop': '/ui/icons/pairdrop.png',
  'homebox': '/ui/icons/homebox.svg',
  'convertx': '/ui/icons/convertx.png',
  'peanut': '/ui/icons/peanut.svg',
  'messer-swipe': '/ui/icons/messer-swipe.svg',
  'arm': '/ui/icons/automatic-ripping-machine.svg',
  'automatic-ripping-machine': '/ui/icons/automatic-ripping-machine.svg',
  'wolf': '/ui/icons/wolf.svg',
  'wolf-streaming': '/ui/icons/wolf.svg',
  'ubuntu': '/ui/icons/ubuntu.svg',
  'ubuntu-server': '/ui/icons/ubuntu.svg',
  'fedora': '/ui/icons/fedora.svg',
  'fedora-workstation': '/ui/icons/fedora.svg',
  'debian': '/ui/icons/debian.svg',
  'linux-mint': '/ui/icons/linux-mint.svg',
  'windows': '/ui/icons/windows.svg',
  'windows11': '/ui/icons/windows.svg',
  'windows-11': '/ui/icons/windows.svg',
  'haos': '/ui/icons/home-assistant.svg',
  'arch': '/ui/icons/arch.svg',
  'bazzite': '/ui/icons/bazzite.svg',
  'cachyos': '/ui/icons/cachyos.svg',
  'cloudflare': '/ui/icons/cloudflare.svg',
  'mullvad': '/ui/icons/mullvad.svg',
  'tailscale': '/ui/icons/tailscale.svg',
  'palworld': '/ui/icons/palworld.png',
  'valheim': '/ui/icons/valheim.png',
  'terraria': '/ui/icons/terraria.png',
  'factorio': '/ui/icons/factorio.png',
  'satisfactory': '/ui/icons/satisfactory.png',
  'rust': '/ui/icons/rust-game.svg',
  'docker': '/ui/icons/docker.svg'
};
const INVERT_DARK_ICONS = new Set(['ollama', 'ollama-openwebui', 'vaultwarden', 'rust']);
const INVERT_LIGHT_ICONS = new Set(['qui']);

function iconMarkup(slug, label, onDark = false) {
  const key = (slug || '').toLowerCase();
  let matchedKey = key;
  let src = BUNDLED_ICONS[key];
  if (!src) {
    for (const k of Object.keys(BUNDLED_ICONS)) {
      if (key.includes(k)) { src = BUNDLED_ICONS[k]; matchedKey = k; break; }
    }
  }
  if (src) {
    const isLight = !onDark && document.documentElement.getAttribute('data-theme') === 'light';
    let filt = '';
    if (!isLight && (INVERT_DARK_ICONS.has(key) || INVERT_DARK_ICONS.has(matchedKey))) {
      filt = ' style="filter:invert(1) brightness(1.15);"';
    } else if (isLight && (INVERT_LIGHT_ICONS.has(key) || INVERT_LIGHT_ICONS.has(matchedKey))) {
      filt = ' style="filter:invert(0.85) contrast(1.2);"';
    }
    return `<img src="${src}" alt="${label || slug}"${filt} />`;
  }
  const ch = ((label || slug || 'A')[0] || 'A').toUpperCase();
  return `<span style="font-weight:800;font-size:15px;color:var(--solar);">${ch}</span>`;
}

const GAME_THEMES = {
  'minecraft-java': { bg: 'linear-gradient(135deg,#14532d,#166534,#052e16)', tag: 'Modrinth 1-Click' },
  'minecraft-bedrock': { bg: 'linear-gradient(135deg,#065f46,#047857,#064e3b)', tag: 'Crossplay' },
  'palworld': { bg: 'linear-gradient(135deg,#1d4ed8,#0284c7,#0c4a6e)', tag: 'Co-op Survival' },
  'valheim': { bg: 'linear-gradient(135deg,#9a3412,#c2410c,#431407)', tag: 'Viking Co-op' },
  'satisfactory': { bg: 'linear-gradient(135deg,#b45309,#d97706,#451a03)', tag: 'Factory' },
  'rust': { bg: 'linear-gradient(135deg,#991b1b,#b91c1c,#450a0a)', tag: 'PvP Survival' },
  'cs2': { bg: 'linear-gradient(135deg,#c2410c,#1e3a8a,#0f172a)', tag: 'FPS · Workshop' },
  'project-zomboid': { bg: 'linear-gradient(135deg,#3f6212,#14532d,#1a2e05)', tag: 'Workshop Mods' },
  'terraria-tmodloader': { bg: 'linear-gradient(135deg,#15803d,#0d9488,#042f2e)', tag: 'tModLoader' },
  'enshrouded': { bg: 'linear-gradient(135deg,#4c1d95,#6d28d9,#1e1b4b)', tag: '16p Co-op RPG' },
  'factorio': { bg: 'linear-gradient(135deg,#78350f,#b45309,#27272a)', tag: 'Automation' },
  '7-days-to-die': { bg: 'linear-gradient(135deg,#7f1d1d,#451a03,#18181b)', tag: 'Zombie Survival' },
  'v-rising': { bg: 'linear-gradient(135deg,#881337,#9f1239,#1f0711)', tag: 'Vampire Castle' },
  'sons-of-the-forest': { bg: 'linear-gradient(135deg,#064e3b,#365314,#142318)', tag: 'Survival Horror' },
  'ark': { bg: 'linear-gradient(135deg,#0e7490,#0369a1,#082f49)', tag: 'Dinosaurs' },
  'l4d2': { bg: 'linear-gradient(135deg,#7c2d12,#3f6212,#1c1917)', tag: '4p Co-op' },
  'cod4x': { bg: 'linear-gradient(135deg,#334155,#1e293b,#0f172a)', tag: 'Classic FPS' },
  'hytale': { bg: 'linear-gradient(135deg,#0f766e,#2563eb,#1e1b4b)', tag: 'Sandbox RPG' },
  'stardew-valley': { bg: 'linear-gradient(135deg,#15803d,#ca8a04,#365314)', tag: 'Cozy Co-op' },
  'subnautica-nitrox': { bg: 'linear-gradient(135deg,#0369a1,#0891b2,#0c4a6e)', tag: 'Ocean Co-op' }
};

function gameEmblem(id, name) {
  if (BUNDLED_ICONS[id] || Object.keys(BUNDLED_ICONS).some(k => id.includes(k))) {
    return iconMarkup(id, name, true);
  }
  const svgs = {
    'cs2': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><circle cx="12" cy="12" r="8"/><path d="M12 2v4M12 18v4M2 12h4M18 12h4"/><circle cx="12" cy="12" r="2" fill="#fff"/></svg>',
    'project-zomboid': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><path d="M12 2L4 7v6c0 5 3.5 8 8 9 4.5-1 8-4 8-9V7l-8-5z"/><path d="M9 12h6M12 9v6"/></svg>',
    'enshrouded': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><path d="M12 2c2 4 6 6 6 11a6 6 0 1 1-12 0c0-3 1.5-5.5 3-7 0 2 1 3 2 3 0-3 1-5 1-7z"/></svg>',
    '7-days-to-die': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><circle cx="12" cy="10" r="6"/><path d="M9 16v4h6v-4M10 10h.01M14 10h.01"/></svg>',
    'v-rising': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><path d="M3 20h18M5 20V8l3 2 4-6 4 6 3-2v12"/></svg>',
    'sons-of-the-forest': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><path d="M12 3L5 14h4l-3 6h12l-3-6h4L12 3z"/></svg>',
    'ark': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><polygon points="12,3 21,19 3,19"/><polygon points="12,9 16,16 8,16"/></svg>',
    'l4d2': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><path d="M7 11V5a1.5 1.5 0 0 1 3 0v5M10 10V4a1.5 1.5 0 0 1 3 0v6M13 10V5a1.5 1.5 0 0 1 3 0v6M16 11V8a1.5 1.5 0 0 1 3 0v7a6 6 0 0 1-6 6h-2a6 6 0 0 1-6-6v-3a1.5 1.5 0 0 1 2 0"/></svg>',
    'cod4x': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><polygon points="12,2 15,9 22,9 16.5,14 18.5,21 12,17 5.5,21 7.5,14 2,9 9,9"/></svg>',
    'hytale': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><polygon points="12,2 20,7 20,17 12,22 4,17 4,7"/><path d="M12 22V12M20 7l-8 5-8-5"/></svg>',
    'stardew-valley': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><path d="M12 22V11"/><path d="M12 11C12 6 7 4 4 5c0 4 3 6 8 6z"/><path d="M12 14c0-4 4-7 8-6-1 4-4 6-8 6z"/></svg>',
    'subnautica-nitrox': '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><path d="M2 15c2-2 4-2 6 0s4 2 6 0 4-2 6 0"/><path d="M5 12a7 7 0 0 1 14 0"/><circle cx="12" cy="9" r="2"/></svg>'
  };
  return svgs[id] || `<span style="font-weight:800;font-size:16px;color:#fff;">${(name||'G')[0]}</span>`;
}

const VM_THEMES = {
  'bazzite': { bg: 'linear-gradient(135deg,#3b0764,#6d28d9,#1d4ed8)', badges: ['Gaming', 'GPU Ready'] },
  'cachyos': { bg: 'linear-gradient(135deg,#064e3b,#0d9488,#0f172a)', badges: ['Arch', 'Ultra Fast'] },
  'fedora': { bg: 'linear-gradient(135deg,#1e3a8a,#2563eb,#1e40af)', badges: ['Cloud Image', '60s Boot'] },
  'linux-mint': { bg: 'linear-gradient(135deg,#14532d,#16a34a,#065f46)', badges: ['Beginner Friendly'] },
  'ubuntu': { bg: 'linear-gradient(135deg,#7c2d12,#ea580c,#9a3412)', badges: ['LTS Server', 'Cloud-Init'] },
  'windows11': { bg: 'linear-gradient(135deg,#0c4a6e,#0284c7,#1d4ed8)', badges: ['TPM 2.0', 'Auto VirtIO'] },
  'haos': { bg: 'linear-gradient(135deg,#0e7490,#06b6d4,#155e75)', badges: ['Smart Home', 'USB Pass'] },
  'custom-iso': { bg: 'linear-gradient(135deg,#334155,#475569,#1e293b)', badges: ['Bring Your Own ISO'] }
};

state.appQuery = '';

function renderCatalog() {
  const installed = new Set(((state.truenas || {}).apps || []).map(a => (a.name || '').toLowerCase()));
  const stacks = state.catalog.stacks || [];
  const stacksEl = document.getElementById('curatedStacksGrid');
  if (stacksEl) {
    stacksEl.innerHTML = stacks.map(s => {
      const isInstalled = installed.has((s.app_name || '').toLowerCase());
      const iconsHTML = (s.icons || []).slice(0, 7).map(ic => `<div class="stack-ico-pill" title="${ic}">${iconMarkup(ic, ic)}</div>`).join('');
      return `
        <div class="stack-card" style="--stack-accent:${s.accent || '#f59e0b'}">
          <div style="display:flex;justify-content:space-between;align-items:flex-start;gap:10px;">
            <div class="stack-icons">${iconsHTML}</div>
            ${isInstalled ? `<span class="badge ok">Running</span>` : `<span class="badge info">${(s.apps||[]).length} apps</span>`}
          </div>
          <div>
            <div style="font-size:16px;font-weight:800;letter-spacing:-0.02em;">${s.name}</div>
            <div class="stack-replaces" style="margin-top:6px;">Replaces ${s.replaces}</div>
            <div style="font-size:12.5px;color:var(--muted);line-height:1.5;margin-top:8px;">${s.description}</div>
          </div>
          <div style="display:flex;justify-content:space-between;align-items:center;gap:8px;padding-top:10px;border-top:1px solid var(--border);margin-top:auto;">
            <span style="font-size:11.5px;color:var(--dim);font-family:monospace;">${(s.ports||[]).join(' ')}</span>
            ${isInstalled
              ? `<button class="btn ghost sm" onclick="switchView('summary')">Open on Home &rarr;</button>`
              : `<button class="btn sm" onclick="openDeploy('stack','${s.id}','${s.app_name}')">Install Stack</button>`}
          </div>
        </div>`;
    }).join('');
  }

  const apps = state.catalog.apps || [];
  const cats = ['all', ...new Set(apps.map(a => a.category))];
  document.getElementById('appFilterBar').innerHTML =
    cats.map(c => `<button class="chip ${state.category===c?'active':''}" onclick="setCategory('${c}')">${c.charAt(0).toUpperCase()+c.slice(1)}</button>`).join('') +
    `<input id="appInlineFilter" type="text" value="${state.appQuery.replace(/"/g,'&quot;')}" placeholder="Filter apps..." oninput="setAppQuery(this.value)" style="margin-left:auto;background:var(--input);border:1px solid var(--border);color:var(--text);border-radius:999px;padding:5px 13px;font-size:12.5px;outline:none;min-width:170px;" />`;
  const q = (state.appQuery || '').trim().toLowerCase();
  const filtered = apps.filter(a => (state.category === 'all' || a.category === state.category) && (!q || a.name.toLowerCase().includes(q) || a.description.toLowerCase().includes(q)));

  document.getElementById('appCatalogGrid').innerHTML = filtered.map(a =>
    `<div class="app-tile"><div class="app-head"><div style="display:flex;align-items:center;gap:10px;"><div class="cat-ico">${iconMarkup(a.id, a.name)}</div><div class="app-name">${a.name}</div></div><span class="badge info">${a.category}</span></div>` +
    `<div class="app-desc">${a.description}</div>` +
    `<div class="app-foot"><span style="font-size:11.5px;color:var(--dim)">${a.port ? ':' + a.port : 'stack'}</span><button class="btn ghost sm" onclick="openDeploy('catalog','${a.id}','${a.name.replace(/'/g,'')}')">Install</button></div></div>`
  ).join('') || `<div class="empty" style="grid-column:1/-1;"><h3>No apps match "${state.appQuery}"</h3><p>Try a different keyword or switch back to All categories.</p></div>`;

  // Rich Arcade Game Server Cards
  document.getElementById('gamesCatalogGrid').innerHTML = (state.catalog.games || []).map(g => {
    const th = GAME_THEMES[g.id] || { bg: 'linear-gradient(135deg,#1e293b,#334155)', tag: 'Dedicated' };
    const isInstalled = installed.has((g.id || '').toLowerCase());
    return `
      <div class="media-card">
        <div class="media-card-banner" style="background:${th.bg};">
          <div class="media-card-ico">
            ${gameEmblem(g.id, g.name)}
          </div>
          <div style="display:flex;flex-direction:column;align-items:flex-end;gap:5px;">
            <span style="background:rgba(15,23,42,0.58);color:#f8fafc;border:1px solid rgba(255,255,255,0.18);font-size:10.5px;font-weight:700;padding:3px 9px;border-radius:999px;">${th.tag}</span>
            <span style="font-family:monospace;font-size:11px;color:rgba(255,255,255,0.88);">${g.protocol.toUpperCase()} :${g.default_port}</span>
          </div>
        </div>
        <div class="media-card-body">
          <div style="display:flex;justify-content:space-between;align-items:center;gap:6px;">
            <div style="font-weight:800;font-size:15px;letter-spacing:-0.02em;">${g.name}</div>
            ${isInstalled ? `<span class="badge ok">Installed</span>` : ''}
          </div>
          <div class="app-desc">${g.description}</div>
          <div class="app-foot">
            <span style="font-size:11.5px;color:var(--dim);">${(g.recommended_ram_mb/1024).toFixed(0)} GB RAM rec</span>
            <button class="btn ${isInstalled?'ghost':''} sm" onclick="openDeploy('game','${g.id}','${g.name.replace(/'/g,'')}',${Math.round(g.recommended_ram_mb/1024)},${g.default_port})">${isInstalled ? 'Redeploy' : 'Deploy Server'}</button>
          </div>
        </div>
      </div>`;
  }).join('');

  // Rich Official OS Logo VM Template Cards
  document.getElementById('vmTemplatesGrid').innerHTML = (state.catalog.vms || []).map(v => {
    const th = VM_THEMES[v.id] || { bg: 'linear-gradient(135deg,#1e293b,#334155)', badges: [v.category] };
    const ico = v.id === 'custom-iso'
      ? '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="2.5"/></svg>'
      : iconMarkup(v.id, v.name, true);
    return `
      <div class="media-card">
        <div class="media-card-banner" style="background:${th.bg};">
          <div class="media-card-ico">
            ${ico}
          </div>
          <div style="display:flex;gap:5px;flex-wrap:wrap;justify-content:flex-end;">
            ${th.badges.map(b => `<span style="background:rgba(15,23,42,0.58);color:#f8fafc;border:1px solid rgba(255,255,255,0.18);font-size:10.5px;font-weight:700;padding:3px 9px;border-radius:999px;">${b}</span>`).join('')}
          </div>
        </div>
        <div class="media-card-body">
          <div style="font-weight:800;font-size:15px;letter-spacing:-0.02em;">${v.name}</div>
          <div class="app-desc">${v.description}</div>
          <div class="app-foot">
            <span style="font-size:11.5px;color:var(--dim);white-space:nowrap;">${v.default_cpus}c &middot; ${(v.default_ram_mb/1024).toFixed(0)} GB &middot; ${v.default_disk_gb} GB</span>
            <button class="btn ghost sm" onclick="prefillVM('${v.id}',${v.default_cpus},${Math.round(v.default_ram_mb/1024)})">Launch VM</button>
          </div>
        </div>
      </div>`;
  }).join('');
}

function renderIngressAndBackups() {
  const host = location.hostname || '127.0.0.1';
  const tn = state.truenas || {};
  const installed = new Set((tn.apps || []).map(a => (a.name || '').toLowerCase()));
  const ing = state.ingress || {};
  const routes = ing.routes || [];
  const cfOn = !!ing.cloudflare_connected;
  const dom = cfOn ? (ing.cloudflare.domain || 'your-domain.com') : 'Not Connected';
  const cfContainerUp = installed.has('solar-cloudflared');
  const cfBtn = document.getElementById('openCfModalBtn');
  const rtBtn = document.getElementById('openAddRouteBtn');
  if (cfBtn && rtBtn) {
    if (cfOn) {
      cfBtn.className = 'btn ghost sm';
      cfBtn.textContent = 'Tunnel Settings';
      rtBtn.className = 'btn sm';
    } else {
      cfBtn.className = 'btn sm';
      cfBtn.textContent = 'Connect Cloudflare Tunnel';
      rtBtn.className = 'btn ghost sm';
    }
  }

  // Visual Zero-Port-Forward Architecture Flow Diagram
  const flowEl = document.getElementById('remoteFlowWrap');
  if (flowEl) {
    flowEl.innerHTML = `
      <div class="net-flow">
        <div class="net-node">
          <div class="cat-ico">${iconMarkup('solar-media', 'Server')}</div>
          <div>
            <div style="font-weight:800;font-size:14px;">Your Home Server</div>
            <div style="font-size:11.5px;color:var(--muted);">${host} &middot; 0 open router ports</div>
          </div>
        </div>
        <div class="net-arrow" style="color:${cfOn ? '#22c55e' : 'var(--dim)'};">
          ${cfOn ? '&#128274; Encrypted QUIC &rarr;' : '&middot;&middot;&middot; Not Linked &middot;&middot;&middot;'}
        </div>
        <div class="net-node">
          <div class="cat-ico">${iconMarkup('cloudflare', 'Cloudflare')}</div>
          <div>
            <div style="font-weight:800;font-size:14px;">Cloudflare Edge</div>
            <div style="font-size:11.5px;color:var(--muted);">${cfOn ? (cfContainerUp ? 'Tunnel Active &amp; DDoS Shielded' : 'Token Saved — Deploy Tunnel') : 'Free Zero-Port-Forward Relay'}</div>
          </div>
        </div>
        <div class="net-arrow" style="color:${cfOn ? '#22c55e' : 'var(--dim)'};">
          ${cfOn ? 'HTTPS TLS 1.3 &rarr;' : '&middot;&middot;&middot; Local Wi-Fi Only &middot;&middot;&middot;'}
        </div>
        <div class="net-node">
          <div class="cat-ico" style="color:var(--solar);font-weight:800;">&#127760;</div>
          <div>
            <div style="font-weight:800;font-size:14px;">${dom}</div>
            <div style="font-size:11.5px;color:var(--muted);">${routes.length} published app URL${routes.length===1?'':'s'}</div>
          </div>
        </div>
      </div>`;
  }

  // Cloudflare Tunnel Status + 1-Click Safe Public Publish Presets
  if (!cfOn) {
    document.getElementById('ingressStatusBox').innerHTML = `
      <div class="empty" style="padding:22px;">
        <h3>Home Wi-Fi Only</h3>
        <p>Connect your free Cloudflare domain to stream movies, back up photos, and share requests anywhere — with zero router port forwarding.</p>
        <button class="btn sm" onclick="openModal('modalCF')">Connect Cloudflare Tunnel</button>
      </div>`;
  } else {
    const routedSubs = new Set(routes.map(r => (r.subdomain || '').toLowerCase()));
    const presets = [];
    if (installed.has('solar-media')) presets.push({ icon: 'solar-media', name: 'Solar Media', app: 'solar-media', sub: 'watch', target: `http://${host}:8097` });
    if (installed.has('immich')) presets.push({ icon: 'immich', name: 'Immich Photos', app: 'immich', sub: 'photos', target: `http://${host}:2283` });
    if (installed.has('solar-media-suite')) {
      presets.push({ icon: 'seerr', name: 'Seerr Requests', app: 'seerr', sub: 'requests', target: `http://${host}:5055` });
      presets.push({ icon: 'jellyfin', name: 'Jellyfin', app: 'jellyfin', sub: 'stream', target: `http://${host}:8096` });
    }
    if (installed.has('solar-home-life')) {
      presets.push({ icon: 'mealie', name: 'Mealie Recipes', app: 'mealie', sub: 'recipes', target: `http://${host}:9925` });
      presets.push({ icon: 'uptime-kuma', name: 'Status Page', app: 'uptime-kuma', sub: 'status', target: `http://${host}:3001` });
    }
    const presetHTML = presets.length ? `
      <div style="font-size:11.5px;font-weight:700;text-transform:uppercase;letter-spacing:0.06em;color:var(--dim);margin:14px 0 8px;">1-Click App Publishing (${dom})</div>
      <div class="preset-grid">
        ${presets.map(p => {
          const live = routedSubs.has(p.sub);
          return `
            <div class="mini-launch" style="padding:10px 12px;">
              <div style="display:flex;align-items:center;gap:9px;min-width:0;">
                <div class="mini-ico">${iconMarkup(p.icon, p.name)}</div>
                <div style="min-width:0;">
                  <div class="mini-launch-title">${p.name}</div>
                  <div class="mini-launch-sub" style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">${p.sub}.${dom}</div>
                </div>
              </div>
              ${live
                ? `<a class="badge ok" href="https://${p.sub}.${dom}" target="_blank" rel="noopener" style="text-decoration:none;">Live &nearr;</a>`
                : `<button class="btn xs" onclick="quickPublishPreset(this,'${p.app}','${p.sub}','${p.target}')">Publish</button>`}
            </div>`;
        }).join('')}
      </div>` : '';

    document.getElementById('ingressStatusBox').innerHTML = `
      <div style="display:flex;justify-content:space-between;align-items:center;gap:10px;margin-bottom:8px;">
        <div style="display:flex;align-items:center;gap:9px;"><span class="dot ok pulse"></span><strong style="font-size:16px;">${dom}</strong></div>
        <span class="badge ok">${cfContainerUp ? 'Tunnel Running' : 'Ready'}</span>
      </div>
      <div style="font-size:12px;color:var(--muted);margin-bottom:10px;">Tunnel <code>${ing.cloudflare.tunnel_name}</code> &middot; Admin tools (*arr / qBittorrent) stay private on LAN.</div>
      ${!cfContainerUp ? `<button class="btn sm" onclick="deployCloudflared()">Start Cloudflare Tunnel Container</button>` : ''}
      ${presetHTML}`;
  }

  // Published URLs Cards
  document.getElementById('ingressRoutesBox').innerHTML = routes.length
    ? `<div style="display:flex;flex-direction:column;gap:9px;">${routes.map(r => {
        const fullUrl = `https://${r.subdomain}.${r.domain}`;
        return `
          <div class="mini-launch" style="padding:12px 14px;">
            <div style="min-width:0;">
              <a href="${fullUrl}" target="_blank" rel="noopener" style="font-weight:700;font-size:13.5px;color:var(--text);text-decoration:none;">${r.subdomain}.${r.domain} &nearr;</a>
              <div style="font-family:monospace;font-size:11.5px;color:var(--muted);margin-top:3px;">&rarr; ${r.target}</div>
            </div>
            <div style="display:flex;align-items:center;gap:6px;flex-shrink:0;">
              <span class="badge info">${r.auth_mode || 'public'}</span>
              <button class="btn ghost xs" onclick="copyText('${fullUrl}')">Copy</button>
            </div>
          </div>`;
      }).join('')}</div>`
    : `<div class="empty" style="padding:22px;"><h3>No Published App URLs Yet</h3><p>Click <strong>Publish</strong> on any app to the left to create an instant HTTPS URL on ${dom}.</p></div>`;

  // Live VPN Shield Card on Remote Access Page
  const vpnEl = document.getElementById('remoteVpnCardWrap');
  if (vpnEl) {
    const vLive = state.vpnLive && state.vpnLive.reachable;
    const vSaved = state.vpnSaved && state.vpnSaved.configured;
    const provName = (state.vpnSaved && state.vpnSaved.config && state.vpnSaved.config.provider_name) || 'Mullvad VPN';
    vpnEl.innerHTML = `
      <div class="card">
        <div class="card-head">
          <div style="display:flex;align-items:center;gap:11px;">
            <div class="cat-ico">${iconMarkup('mullvad', 'VPN')}</div>
            <div>
              <div class="card-title">Download VPN Kill-Switch (${provName})</div>
              <div style="font-size:12px;color:var(--muted);margin-top:2px;">All qBittorrent traffic is strictly locked inside Gluetun WireGuard — zero IP leaks if the tunnel drops.</div>
            </div>
          </div>
          <span class="badge ${vLive ? 'ok' : (vSaved ? 'warn' : 'info')}">${vLive ? 'Live & Protected' : (vSaved ? 'Armed' : 'Not Configured')}</span>
        </div>
        <div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:12px;padding-top:10px;border-top:1px solid var(--border);">
          <div style="font-size:13px;">
            ${vLive
              ? `Exit IP: <strong style="font-family:monospace;">${state.vpnLive.public_ip}</strong> &middot; Location: <strong>${state.vpnLive.city || ''} ${state.vpnLive.country || ''}</strong>`
              : (vSaved ? `Saved WireGuard endpoint: <code>${state.vpnSaved.config.endpoint}</code>` : 'Upload a WireGuard config from Mullvad, ProtonVPN, or PIA to lock downloads.')}
          </div>
          <div style="display:flex;gap:8px;">
            <button class="btn ghost sm" onclick="document.getElementById('openMediaVpnBtn').click()">Configure VPN &amp; Auto-Wire</button>
          </div>
        </div>
      </div>`;
  }

  // 3-2-1 Backup Protection Score Card
  const pools = tn.pools || [];
  const snaps = tn.snapshots || [];
  const peers = state.peers || [];
  const hasPool = pools.length > 0;
  const hasSnaps = snaps.length > 0;
  const hasOffsite = peers.length > 0;
  const score = (hasPool ? 1 : 0) + (hasSnaps ? 1 : 0) + (hasOffsite ? 1 : 0);
  const pct = Math.round((score / 3) * 100);
  const scoreColor = score === 3 ? '#22c55e' : (score === 2 ? '#f59e0b' : '#3b82f6');
  const ringOffset = (CIRC * (1 - pct / 100)).toFixed(2);
  const scoreEl = document.getElementById('backupScoreWrap');
  if (scoreEl) {
    scoreEl.innerHTML = `
      <div class="card">
        <div style="display:flex;align-items:center;justify-content:space-between;gap:18px;flex-wrap:wrap;">
          <div style="display:flex;align-items:center;gap:16px;">
            <svg class="ring" style="width:68px;height:68px;" viewBox="0 0 64 64">
              <circle class="track" cx="32" cy="32" r="25"/>
              <circle class="fill" cx="32" cy="32" r="25" stroke="${scoreColor}" stroke-dasharray="157.08" stroke-dashoffset="${ringOffset}"/>
            </svg>
            <div>
              <div style="font-size:11.5px;font-weight:700;text-transform:uppercase;letter-spacing:0.06em;color:var(--dim);">3-2-1 Data Protection Score</div>
              <div style="font-size:22px;font-weight:800;letter-spacing:-0.025em;margin-top:2px;">${score} of 3 Layers Protected</div>
              <div style="font-size:12.5px;color:var(--muted);margin-top:3px;">${score === 3 ? 'Drive redundancy, instant ZFS snapshots, and offsite buddy backup are all active.' : 'Complete all three layers below to protect against drive failure, accidental deletes, and house disasters.'}</div>
            </div>
          </div>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            ${!hasSnaps ? `<button class="btn sm" onclick="openSnapModal()">+ Take First Snapshot</button>` : ''}
            ${!hasOffsite ? `<button class="btn ghost sm" onclick="openModal('modalBuddy')">+ Pair Buddy Server</button>` : ''}
          </div>
        </div>
        <div class="hero-pills" style="margin-top:16px;">
          <div class="hero-pill" style="cursor:default;">
            <span class="dot ${hasPool ? 'ok' : 'warn'}"></span>
            <div><div class="hero-pill-label">Layer 1 · Drive Redundancy</div><div class="hero-pill-val">${hasPool ? `Pool '${pools[0].name}' Healthy` : 'No Pool Yet'}</div></div>
          </div>
          <div class="hero-pill" onclick="openSnapModal()">
            <span class="dot ${hasSnaps ? 'ok' : 'warn'}"></span>
            <div><div class="hero-pill-label">Layer 2 · Instant Rollback</div><div class="hero-pill-val">${hasSnaps ? `${snaps.length} ZFS Snapshot(s)` : 'Click to Take Snapshot'}</div></div>
          </div>
          <div class="hero-pill" onclick="openModal('modalBuddy')">
            <span class="dot ${hasOffsite ? 'ok' : 'dim'}"></span>
            <div><div class="hero-pill-label">Layer 3 · Offsite Buddy</div><div class="hero-pill-val">${hasOffsite ? `${peers.length} Buddy Connected` : 'Pair a Friend\'s Server'}</div></div>
          </div>
        </div>
      </div>`;
  }

  document.getElementById('buddyPeersBox').innerHTML = peers.length
    ? `<div style="display:flex;flex-direction:column;gap:9px;">${peers.map(p => `
        <div class="mini-launch" style="padding:12px 14px;">
          <div>
            <strong>${p.display_name}</strong>
            <div style="font-family:monospace;font-size:11.5px;color:var(--muted);margin-top:2px;">${p.endpoint} &middot; ${p.quota_given_gb} GB &middot; ${p.bandwidth_mode}</div>
          </div>
          <button class="btn danger xs" onclick="deletePeer('${p.id}')">Remove</button>
        </div>`).join('')}</div>`
    : `<div class="empty" style="padding:22px;"><h3>No Buddy Paired Yet</h3><p>Swap encrypted backup space with a friend or family member over WireGuard/Tailscale — they can never read your files.</p><button class="btn sm" onclick="openModal('modalBuddy')">+ Pair Buddy</button></div>`;
}

function renderTasks() {
  const list = state.tasks || [];
  const cnt = document.getElementById('activityCount');
  if (cnt) cnt.textContent = list.length;
  document.getElementById('taskSummary').textContent = list.length ? `${list[0].action} (${list[0].status.toUpperCase()})` : 'All quiet';
  document.getElementById('tasksTableBody').innerHTML = list.map(t =>
    `<tr><td style="color:var(--dim);white-space:nowrap;">${new Date(t.started_at).toLocaleTimeString()}</td><td><div style="font-weight:600;">${t.action}</div><div style="font-size:11.5px;color:var(--muted);margin-top:2px;">${t.output || t.node}</div></td><td style="text-align:right;"><span class="badge ${t.status}">${t.status}</span></td></tr>`
  ).join('') || '<tr><td colspan="3" style="color:var(--muted);">No recent activity yet.</td></tr>';

  // Surface live running job progress pill + fire completion toasts automatically!
  const running = list.filter(t => t.status === 'running');
  for (const t of list) {
    const prev = knownTaskStatus[t.id];
    if (prev === 'running' && t.status !== 'running') {
      if (t.status === 'ok') toast(`${t.action}: ${t.output || 'Done!'}`, 'ok');
      else if (t.status === 'error') toast(`${t.action} failed: ${t.output || 'Check Activity log'}`, 'err');
    }
    knownTaskStatus[t.id] = t.status;
  }
  const bar = document.getElementById('liveJobBar');
  if (bar) {
    if (running.length > 0) {
      bar.classList.add('open');
      document.getElementById('liveJobTitle').textContent = running[0].action + (running.length > 1 ? ` (+${running.length - 1} more)` : '');
      document.getElementById('liveJobDetail').textContent = running[0].output || 'Running in background...';
      if (!fastPollTimer) fastPollTimer = setInterval(refreshAll, 2500);
    } else {
      bar.classList.remove('open');
      if (fastPollTimer) { clearInterval(fastPollTimer); fastPollTimer = null; }
    }
  }
}

function getGreeting() {
  const h = new Date().getHours();
  if (h < 12) return 'Good morning';
  if (h < 18) return 'Good afternoon';
  return 'Good evening';
}

function renderHome() {
  const host = location.hostname || '127.0.0.1';
  const tn = state.truenas || {};
  const installed = new Set((tn.apps || []).map(a => (a.name || '').toLowerCase()));
  const pools = tn.pools || [];
  const srvName = (state.auth && state.auth.server_name && state.auth.server_name !== 'truenas')
    ? state.auth.server_name
    : 'Your Home Server';

  // Hero Greeting & Eyebrow
  document.getElementById('summaryTitle').textContent = `${getGreeting()} — ${srvName}`;
  const alerts = (tn.alerts || []).filter(a => !a.dismissed && a.level === 'CRITICAL');
  const eyebrow = document.getElementById('heroEyebrow');
  if (alerts.length > 0) {
    eyebrow.className = 'hero-eyebrow err';
    eyebrow.innerHTML = `<span class="dot err"></span> ${alerts.length} System Alert(s) Need Attention`;
  } else {
    eyebrow.className = 'hero-eyebrow ok';
    eyebrow.innerHTML = `<span class="dot ok pulse"></span> All Systems Healthy`;
  }

  const runningAppsCount = (tn.apps || []).length;
  const freeBytes = pools.reduce((a, p) => a + (p.free || 0), 0);
  const parts = [];
  if (runningAppsCount > 0) parts.push(`${runningAppsCount} app stack${runningAppsCount===1?'':'s'} active`);
  if (pools.length > 0) parts.push(`${fmtBytes(freeBytes)} free on '${pools[0].name}'`);
  if (state.vpnLive && state.vpnLive.reachable) parts.push(`VPN active (${state.vpnLive.city || state.vpnLive.country || 'Protected'})`);
  if (state.ingress && state.ingress.cloudflare_connected) parts.push(`${state.ingress.cloudflare.domain} online`);
  document.getElementById('heroSubtitle').textContent = parts.length
    ? parts.join(' · ')
    : 'Run the Setup Wizard to configure your drives, apps, VPN, and remote domain in minutes.';

  // Hero Pill 1: VPN Shield
  const vVal = document.getElementById('heroVpnVal');
  const vSub = document.getElementById('heroVpnSub');
  if (state.vpnLive && state.vpnLive.reachable) {
    vVal.textContent = `Protected · ${state.vpnLive.city || state.vpnLive.country || 'Active'}`;
    vSub.textContent = `${state.vpnLive.public_ip} · Kill-switch locked`;
  } else if (state.vpnSaved && state.vpnSaved.configured) {
    vVal.textContent = `${state.vpnSaved.config.provider_name || 'VPN'} Armed`;
    vSub.textContent = state.vpnSaved.config.endpoint || 'Ready for Media Suite';
  } else {
    vVal.textContent = 'Not Set Up';
    vSub.textContent = 'Click to add Mullvad, Proton, or PIA';
  }

  // Hero Pill 2: Remote Access
  const rVal = document.getElementById('heroRemVal');
  const rSub = document.getElementById('heroRemSub');
  if (state.ingress && state.ingress.cloudflare_connected) {
    const routes = (state.ingress.routes || []).length;
    rVal.textContent = state.ingress.cloudflare.domain || 'Cloudflare Connected';
    rSub.textContent = routes > 0 ? `${routes} published app URL${routes===1?'':'s'} · 0 open ports` : 'Tunnel online · Click to publish apps';
  } else {
    rVal.textContent = 'Home Wi-Fi Only';
    rSub.textContent = 'Connect a domain with zero port-forwarding';
  }

  // Hero Pill 3: Storage
  const sVal = document.getElementById('heroStoreVal');
  const sSub = document.getElementById('heroStoreSub');
  const sBar = document.getElementById('heroStoreBar');
  if (pools.length > 0) {
    const p0 = pools[0];
    const pct = p0.size > 0 ? Math.min(100, (p0.allocated / p0.size) * 100) : 0;
    sVal.textContent = `${p0.name} · ${p0.healthy ? 'Healthy' : p0.status}`;
    sSub.textContent = `${fmtBytes(p0.allocated)} used · ${fmtBytes(p0.free)} free`;
    if (sBar) {
      sBar.style.width = Math.max(3, pct).toFixed(1) + '%';
      sBar.style.background = pct > 90 ? '#ef4444' : (pct > 75 ? '#f59e0b' : 'linear-gradient(90deg,var(--solar),#22c55e)');
    }
  } else if ((tn.unused_disks || []).length > 0) {
    sVal.textContent = `${tn.unused_disks.length} New Drive(s) Ready`;
    sSub.textContent = 'Click Setup Wizard to create pool';
    if (sBar) sBar.style.width = '0%';
  } else {
    sVal.textContent = 'No Storage Pool Yet';
    sSub.textContent = 'Add data drives to unlock storage';
    if (sBar) sBar.style.width = '0%';
  }

  // Big Everyday App Launcher Cards (dynamically built from real installed TrueNAS apps!)
  const everyday = [];
  const automation = [];
  const mkUrl = (port) => `http://${host}:${port}`;

  if (installed.has('solar-media')) {
    everyday.push({
      iconId: 'solar-media', name: 'Solar Media', desc: 'Watch your movies, TV shows & music in a clean player.',
      url: mkUrl(8097), glow: 'rgba(245,158,11,0.5)'
    });
  }
  if (installed.has('immich')) {
    everyday.push({
      iconId: 'immich', name: 'Immich Photos', desc: 'Private phone backup with local AI face & keyword search.',
      url: mkUrl(2283), glow: 'rgba(236,72,153,0.48)'
    });
  }
  if (installed.has('solar-media-suite')) {
    everyday.push(
      {
        iconId: 'seerr', name: 'Seerr', desc: 'Search & request new movies or TV episodes with one tap.',
        url: mkUrl(5055), glow: 'rgba(139,92,246,0.48)'
      },
      {
        iconId: 'jellyfin', name: 'Jellyfin', desc: 'Manage your media libraries, users, and TV app connections.',
        url: mkUrl(8096), glow: 'rgba(99,102,241,0.48)'
      },
      {
        iconId: 'pinchflat', name: 'Pinchflat', desc: 'Auto-download favorite YouTube channels & podcasts.',
        url: mkUrl(8945), glow: 'rgba(239,68,68,0.45)'
      },
      {
        iconId: 'qui', name: 'Qui Downloads', desc: 'VPN-protected download dashboard powered by Mullvad.',
        url: mkUrl(7476), glow: 'rgba(16,185,129,0.45)'
      }
    );
    automation.push(
      { iconId: 'prowlarr', name: 'Prowlarr', sub: 'Indexers · :9696', url: mkUrl(9696) },
      { iconId: 'radarr', name: 'Radarr', sub: 'Movies · :7878', url: mkUrl(7878) },
      { iconId: 'sonarr', name: 'Sonarr', sub: 'TV Shows · :8989', url: mkUrl(8989) },
      { iconId: 'lidarr', name: 'Lidarr', sub: 'Music · :8686', url: mkUrl(8686) },
      { iconId: 'bazarr', name: 'Bazarr', sub: 'Subtitles · :6767', url: mkUrl(6767) },
      { iconId: 'profilarr', name: 'Profilarr', sub: 'Profiles · :6868', url: mkUrl(6868) },
      { iconId: 'qbittorrent', name: 'qBittorrent', sub: 'VPN Client · :8080', url: mkUrl(8080) }
    );
  }
  if (installed.has('solar-ai-chat')) {
    everyday.push({
      iconId: 'open-webui', name: 'Open WebUI', desc: 'Private local ChatGPT alternative powered by Ollama.',
      url: mkUrl(3000), glow: 'rgba(139,92,246,0.48)'
    });
  }
  if (installed.has('solar-privacy')) {
    everyday.push(
      { iconId: 'adguard-home', name: 'AdGuard Home', desc: 'Network-wide ad & tracker blocker.', url: mkUrl(3080), glow: 'rgba(16,185,129,0.48)' },
      { iconId: 'vaultwarden', name: 'Vaultwarden', desc: 'Private Bitwarden-compatible password vault.', url: mkUrl(8222), glow: 'rgba(59,130,246,0.48)' }
    );
  }
  if (installed.has('solar-docs-cloud')) {
    everyday.push(
      { iconId: 'paperless-ngx', name: 'Paperless-ngx', desc: 'Searchable OCR archive for PDFs & receipts.', url: mkUrl(8001), glow: 'rgba(34,197,94,0.45)' },
      { iconId: 'syncthing', name: 'Syncthing', desc: 'Real-time cross-device folder sync.', url: mkUrl(8384), glow: 'rgba(14,165,233,0.45)' }
    );
  }
  if (installed.has('solar-home-life')) {
    everyday.push(
      { iconId: 'home-assistant', name: 'Home Assistant', desc: 'Local smart-home hub & automations.', url: mkUrl(8123), glow: 'rgba(6,182,212,0.48)' },
      { iconId: 'mealie', name: 'Mealie', desc: 'Self-hosted recipes & weekly meal planner.', url: mkUrl(9925), glow: 'rgba(245,158,11,0.48)' },
      { iconId: 'uptime-kuma', name: 'Uptime Kuma', desc: 'Live service uptime & status alerts.', url: mkUrl(3001), glow: 'rgba(34,197,94,0.48)' }
    );
  }
  // Include any extra installed single catalog apps cleanly
  for (const a of (state.catalog.apps || [])) {
    if (installed.has(a.id.toLowerCase()) && a.port && !['immich','solar-media'].includes(a.id)) {
      everyday.push({
        iconId: a.id, name: a.name, desc: a.description, url: mkUrl(a.port), glow: 'rgba(14,165,233,0.45)'
      });
    }
  }

  const grid = document.getElementById('homeLauncherGrid');
  grid.innerHTML = everyday.map(app => `
    <a class="launch-card" href="${app.url}" target="_blank" rel="noopener" style="--glow:${app.glow}">
      <div class="launch-top">
        <div class="launch-ico">${iconMarkup(app.iconId, app.name)}</div>
        <span class="launch-open">Open &nearr;</span>
      </div>
      <div>
        <div class="launch-name"><span class="dot ok"></span>${app.name}</div>
        <div class="launch-desc" style="margin-top:4px;">${app.desc}</div>
      </div>
    </a>
  `).join('') + `
    <button type="button" class="launch-card add-tile" onclick="switchView('apps')">
      <div style="width:44px;height:44px;border-radius:13px;background:rgba(245,158,11,0.14);color:#fbbf24;display:flex;align-items:center;justify-content:center;font-size:22px;font-weight:700;">+</div>
      <div style="font-weight:700;font-size:14.5px;margin-top:4px;">Install Stacks &amp; Apps</div>
      <div style="font-size:12px;color:var(--muted);">Pick 1-click stacks or individual apps</div>
    </button>
  `;

  const autoWrap = document.getElementById('homeAutoWrap');
  if (automation.length > 0) {
    autoWrap.style.display = 'block';
    document.getElementById('homeAutoCount').textContent = automation.length;
    document.getElementById('homeAutoGrid').innerHTML = automation.map(t => `
      <a class="mini-launch" href="${t.url}" target="_blank" rel="noopener">
        <div style="display:flex;align-items:center;gap:9px;min-width:0;">
          <div class="mini-ico">${iconMarkup(t.iconId, t.name)}</div>
          <div style="min-width:0;"><div class="mini-launch-title">${t.name}</div><div class="mini-launch-sub">${t.sub}</div></div>
        </div>
        <span style="color:var(--muted);font-size:12px;">&nearr;</span>
      </a>
    `).join('');
  } else {
    autoWrap.style.display = 'none';
  }

  // Contextual Quick Actions Strip
  const actions = [];
  if (state.ingress && state.ingress.cloudflare_connected && (state.ingress.routes || []).length === 0) {
    const dom = state.ingress.cloudflare.domain;
    actions.push({
      title: `Publish apps on ${dom}`,
      desc: `Your tunnel is already live — give Solar Media & Photos clean URLs like watch.${dom} in 1 click.`,
      btn: 'Publish App URL',
      onClick: `prefillQuickRoute('solar-media','watch','http://${host}:8097')`
    });
  }
  if ((state.nodes || []).length <= 1) {
    actions.push({
      title: 'Connect your Gaming / AI PC',
      desc: 'Pair your desktop GPU to speed up Local AI Search and stream games across your home.',
      btn: '+ Pair PC',
      onClick: `document.getElementById('openJoinBtn').click()`
    });
  }
  actions.push(
    {
      title: 'Host a Game Server',
      desc: 'Launch Minecraft, Palworld, Valheim, or Rust in 1 click with built-in Modrinth mods & backups.',
      btn: 'Open Arcade',
      onClick: `switchView('arcade')`
    },
    {
      title: 'Search Files with Local AI',
      desc: 'Find anything in your Documents and Photos folders privately — zero cloud subscriptions.',
      btn: 'Open AI Search',
      onClick: `switchView('ai')`
    }
  );
  document.getElementById('homeQuickWins').innerHTML = actions.slice(0, 4).map(a => `
    <div class="action-card">
      <div>
        <div class="action-title">${a.title}</div>
        <div class="action-desc">${a.desc}</div>
      </div>
      <div><button class="btn ghost sm" onclick="${a.onClick}">${a.btn}</button></div>
    </div>
  `).join('');
}

window.prefillQuickRoute = (app, sub, target) => {
  document.getElementById('rtApp').value = app;
  document.getElementById('rtSub').value = sub;
  document.getElementById('rtTarget').value = target;
  document.getElementById('rtAuth').value = 'none';
  document.getElementById('rtErr').style.display = 'none';
  openModal('modalRoute');
};

// Live AI Indexer Functions
async function loadAIStatus() {
  const line = document.getElementById('aiStatusLine');
  try {
    const res = await fetch('/api/v1/ai/status');
    const data = await res.json();
    if (!res.ok) { line.textContent = data.error || 'Indexer offline'; return; }
    const c = data.counts || {};
    line.innerHTML = `Indexed: <b style="color:var(--ok)">${c.indexed || 0}</b> &middot; Pending: <b>${c.pending || 0}</b> &middot; Failed: <b style="color:var(--err)">${c.failed || 0}</b>`;
    const shares = data.shares || [];
    document.getElementById('aiSharesWrap').innerHTML = shares.length
      ? `<div class="card"><div class="card-head"><div class="card-title">Indexed Folders (${shares.length})</div></div><table><thead><tr><th>Share</th><th>Path</th><th></th></tr></thead><tbody>${shares.map(s => `<tr><td><strong>${s.share_id}</strong></td><td style="font-family:monospace;color:var(--muted)">${s.root_path}</td><td style="text-align:right"><button class="btn ghost sm" onclick="forceReindex('${s.share_id}')">Force Re-Index</button></td></tr>`).join('')}</tbody></table></div>`
      : '';
  } catch (e) { line.textContent = 'Local AI Indexer offline'; }
}

window.forceReindex = async (shareId) => {
  toast(`Re-indexing '${shareId}' locally...`, 'info');
  await apiAction('/api/v1/ai/force-reindex', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({share_id: shareId}) }, `Re-index started for '${shareId}'`);
  loadAIStatus();
};

// Actions exposed to onclick
window.setCategory = c => { state.category = c; renderCatalog(); };
window.setAppQuery = q => {
  state.appQuery = q;
  const focused = document.activeElement && document.activeElement.id === 'appInlineFilter';
  const pos = focused ? document.activeElement.selectionStart : null;
  renderCatalog();
  if (focused) {
    const inp = document.getElementById('appInlineFilter');
    if (inp) { inp.focus(); if (pos !== null) inp.setSelectionRange(pos, pos); }
  }
};
window.quickPublishPreset = async (btn, app, sub, target) => {
  await withBusy(btn, 'Publishing...', async () => {
    const r = await apiAction('/api/v1/ingress/routes', {
      method: 'POST', headers: {'Content-Type':'application/json'},
      body: JSON.stringify({ app_id: app, subdomain: sub, target, auth_mode: 'none' })
    }, `Published https://${sub}.${(state.ingress && state.ingress.cloudflare && state.ingress.cloudflare.domain) || ''}!`);
    if (r.ok) await refreshAll();
  });
};
window.deleteShareSafe = async (id, name, usedBy) => {
  const warn = `Remove shared folder "${name}"?\n\nUsed by: ${usedBy}\n\nNote: This unshares the folder on your network — your files on the ZFS pool remain safe.`;
  if (!confirm(warn)) return;
  await apiAction(`/api/v1/truenas/shares/${id}`, { method: 'DELETE' }, `Removed shared folder "${name}"`);
  await refreshAll();
};
window.tnAppAct = async (name, action) => {
  if (action === 'delete' && !confirm(`Delete app '${name}'? (Your ZFS data folders in /mnt/.../solar stay safe.)`)) return;
  toast(`Running ${action} on ${name}...`, 'info');
  await apiAction(`/api/v1/truenas/apps/${encodeURIComponent(name)}/${action}`, { method: 'POST' });
  await refreshAll();
};
window.tnSvcAct = async (name, action) => {
  toast(`${action.charAt(0).toUpperCase()+action.slice(1)}ing ${name.toUpperCase()}...`, 'info');
  await apiAction(`/api/v1/truenas/services/${encodeURIComponent(name)}/${action}`, { method: 'POST' }, `${name.toUpperCase()} ${action} completed`);
  await refreshAll();
};
window.tnVmAct = async (id, action) => {
  if (action === 'delete' && !confirm(`Delete VM '${id}'?`)) return;
  toast(`Running ${action} on VM ${id}...`, 'info');
  await apiAction(`/api/v1/truenas/vms/${encodeURIComponent(id)}/${action}`, { method: 'POST' }, `VM ${id}: ${action} complete`);
  await refreshAll();
};

let currentLogsApp = '';
window.openAppLogs = async (appName) => {
  currentLogsApp = appName;
  document.getElementById('logsTitle').textContent = `Logs — ${appName}`;
  document.getElementById('logsBody').textContent = 'Fetching container logs...';
  document.getElementById('logsContainerSel').innerHTML = '';
  openModal('modalLogs');
  await loadAppLogs('');
};
async function loadAppLogs(containerId) {
  if (!currentLogsApp) return;
  const url = `/api/v1/truenas/apps/${encodeURIComponent(currentLogsApp)}/logs?tail=250${containerId ? '&container=' + encodeURIComponent(containerId) : ''}`;
  const res = await fetch(url);
  const d = await res.json();
  const sel = document.getElementById('logsContainerSel');
  if (d.containers && d.containers.length) {
    sel.innerHTML = d.containers.map(c => `<option value="${c.id}" ${c.id===d.container_id?'selected':''}>${c.service_name || c.id.slice(0,12)} (${c.state})</option>`).join('');
  }
  const body = document.getElementById('logsBody');
  body.textContent = res.ok ? (d.logs || '(no log output yet)') : (d.error || 'Unable to load container logs');
  body.scrollTop = body.scrollHeight;
}
document.getElementById('logsContainerSel').addEventListener('change', e => loadAppLogs(e.target.value));
document.getElementById('logsRefreshBtn').addEventListener('click', () => loadAppLogs(document.getElementById('logsContainerSel').value));

window.browseFiles = async (dirPath) => {
  const wrap = document.getElementById('fileBrowserWrap');
  wrap.style.display = 'block';
  wrap.innerHTML = `<div class="card"><div style="color:var(--muted);">Loading ${dirPath}...</div></div>`;
  const res = await fetch(`/api/v1/truenas/files?path=${encodeURIComponent(dirPath)}`);
  const d = await res.json();
  if (!res.ok) { wrap.innerHTML = `<div class="card" style="color:var(--err);">${d.error || 'Browse failed'}</div>`; return; }
  const parent = dirPath.split('/').slice(0, -1).join('/') || '/';
  const rows = (d.entries || []).map(e => {
    const click = e.type === 'DIRECTORY' ? `onclick="browseFiles('${e.path.replace(/'/g,"\\'")}')"` : '';
    const icon = e.type === 'DIRECTORY' ? '📁' : '📄';
    return `<tr style="${e.type==='DIRECTORY'?'cursor:pointer;':''}" ${click}><td>${icon} <strong>${e.name}</strong></td><td><span class="badge info">${e.type}</span></td><td style="text-align:right;color:var(--muted);">${e.type==='FILE'?fmtBytes(e.size):'--'}</td></tr>`;
  }).join('') || '<tr><td colspan="3" style="color:var(--muted);">Empty folder.</td></tr>';
  wrap.innerHTML = `<div class="card"><div class="card-head"><div class="card-title">Browser: <code>${d.path}</code></div><div style="display:flex;gap:6px;">${d.path !== '/' ? `<button class="btn ghost sm" onclick="browseFiles('${parent.replace(/'/g,"\\'")}')">&uarr; Up</button>` : ''}<button class="btn ghost sm" onclick="document.getElementById('fileBrowserWrap').style.display='none'">Hide</button></div></div><table><thead><tr><th>Name</th><th>Type</th><th style="text-align:right">Size</th></tr></thead><tbody>${rows}</tbody></table></div>`;
};
document.getElementById('openFileBrowserBtn').addEventListener('click', () => browseFiles(defaultPoolMount()));

async function loadRipBatches() {
  const d = await (await fetch('/api/v1/ripcleaner/batches')).json();
  const list = d.batches || [];
  document.getElementById('ripBatchesWrap').innerHTML = list.length
    ? `<div style="font-size:11.5px;color:var(--dim);margin-bottom:4px;text-transform:uppercase;font-weight:700;">Recent Rename Batches (Reversible)</div>` + list.map(b => `<div style="display:flex;justify-content:space-between;align-items:center;padding:5px 8px;background:#0e131c;border:1px solid var(--border);border-radius:6px;margin-bottom:5px;font-size:12px;"><span><strong>${b.batch_id}</strong> · ${b.moves.length} moved</span><button class="btn ghost sm" onclick="undoRipBatch('${b.batch_id}')">Undo</button></div>`).join('')
    : '';
}
window.undoRipBatch = async (id) => {
  const res = await fetch('/api/v1/ripcleaner/undo', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ batch_id: id }) });
  const d = await res.json();
  document.getElementById('ripPreviewWrap').innerHTML = res.ok ? `<div style="color:#4ade80;font-size:12.5px;">Restored ${d.undone} files cleanly.</div>` : `<div style="color:var(--err);">${d.error}</div>`;
  loadRipBatches(); refreshAll();
};
document.getElementById('openRipCleanerBtn').addEventListener('click', () => {
  document.getElementById('ripSrcDir').value = defaultPoolMount() + '/solar/data/rips';
  document.getElementById('ripDstDir').value = defaultPoolMount() + '/solar/data/media';
  document.getElementById('ripPreviewWrap').innerHTML = '';
  openModal('modalRipCleaner');
  loadRipBatches();
});
document.getElementById('ripScanBtn').addEventListener('click', async () => {
  const wrap = document.getElementById('ripPreviewWrap'); wrap.innerHTML = '<div style="color:var(--muted);">Scanning...</div>';
  const res = await fetch('/api/v1/ripcleaner/scan', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ source_dir: document.getElementById('ripSrcDir').value, target_media_root: document.getElementById('ripDstDir').value }) });
  const d = await res.json();
  if (!res.ok) { wrap.innerHTML = `<div style="color:var(--err);">${d.error}</div>`; return; }
  wrap.innerHTML = (d.items || []).length
    ? `<table><thead><tr><th>Source</th><th>Clean Jellyfin Path</th><th>Conf</th></tr></thead><tbody>${d.items.map(i => `<tr><td style="font-family:monospace;font-size:11.5px;">${i.relative_source}</td><td style="font-family:monospace;font-size:11.5px;color:#4ade80;">${i.target_rel_path}</td><td><span class="badge ${i.requires_approval?'warn':'ok'}">${Math.round(i.confidence*100)}%</span></td></tr>`).join('')}</tbody></table>`
    : '<div style="color:var(--muted);font-size:12.5px;">No video files found in that folder.</div>';
});
document.getElementById('ripApplyBtn').addEventListener('click', async () => {
  const res = await fetch('/api/v1/ripcleaner/apply', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ source_dir: document.getElementById('ripSrcDir').value, target_media_root: document.getElementById('ripDstDir').value, include_low_confidence: false }) });
  const d = await res.json();
  document.getElementById('ripPreviewWrap').innerHTML = res.ok
    ? `<div style="color:#4ade80;font-size:12.5px;">Renamed ${(d.moves||[]).length} files (Batch <code>${d.batch_id}</code>). Skipped: ${(d.skipped||[]).length}</div>`
    : `<div style="color:var(--err);">${d.error}</div>`;
  loadRipBatches(); refreshAll();
});
window.scrubPool = async (id) => {
  await apiAction(`/api/v1/truenas/pools/${id}/scrub`, { method: 'POST' }, 'ZFS scrub started in background');
  await refreshAll();
};
window.initSolarPool = async (name) => {
  toast(`Initializing SolarOS datasets on '${name}'...`, 'info');
  await apiAction(`/api/v1/truenas/pools/${encodeURIComponent(name)}/init-solar`, { method: 'POST' }, `SolarOS folders ready on '${name}'`);
  await refreshAll();
};
window.deleteShare = async (id) => {
  if (!confirm('Remove this shared folder? (Files on disk are not deleted.)')) return;
  await apiAction(`/api/v1/truenas/shares/${id}`, { method: 'DELETE' }, 'Shared folder removed');
  await refreshAll();
};
window.dismissAlert = async (uuid) => {
  await apiAction(`/api/v1/truenas/alerts/${encodeURIComponent(uuid)}/dismiss`, { method: 'POST' }, 'Alert dismissed');
  await refreshAll();
};
window.deletePeer = async (id) => {
  await apiAction(`/api/v1/backup/peers/${encodeURIComponent(id)}`, { method: 'DELETE' }, 'Buddy peer removed');
  await refreshAll();
};
window.openSnapModal = () => {
  const ds = (state.truenas.pools || [])[0] ? `${state.truenas.pools[0].name}/solar` : 'tank/solar';
  document.getElementById('snapDataset').value = ds;
  document.getElementById('snapName').value = '';
  document.getElementById('snapErr').style.display = 'none';
  openModal('modalSnap');
};
window.rollbackSnap = async (id) => {
  if (!confirm(`Roll back ZFS dataset to snapshot ${id}? Changes since this snapshot will be discarded.`)) return;
  await apiAction('/api/v1/truenas/snapshots/rollback', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ snapshot_id: id }) }, `Rolled back to ${id}`);
  await refreshAll();
};
window.deleteSnap = async (id) => {
  if (!confirm(`Delete snapshot ${id}?`)) return;
  await apiAction('/api/v1/truenas/snapshots', { method: 'DELETE', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ snapshot_id: id }) }, `Deleted snapshot ${id}`);
  await refreshAll();
};
window.installModrinthMod = async (projectId, title) => {
  const msg = document.getElementById('modInstallMsg');
  msg.style.display = 'block';
  msg.style.color = 'var(--muted)';
  msg.textContent = `Snapshotting & installing ${title} (SHA-512 verified)...`;
  const res = await fetch('/api/v1/arcade/mods/install', {
    method: 'POST', headers: {'Content-Type':'application/json'},
    body: JSON.stringify({
      project_id: projectId,
      loader: document.getElementById('modLoader').value,
      game_version: document.getElementById('modGameVer').value || '1.21.4',
      server_name: document.getElementById('modServerName').value || 'minecraft-java',
      pool_mount: document.getElementById('modPoolMount').value || defaultPoolMount(),
      restart_server: false
    })
  });
  const data = await res.json();
  if (!res.ok) {
    msg.style.color = 'var(--err)';
    msg.textContent = data.error || 'Mod install failed';
    return;
  }
  msg.style.color = '#4ade80';
  msg.textContent = `Installed ${data.installed.filename} (${fmtBytes(data.installed.size_bytes)})${data.snapshot ? ' · Snapshot: ' + data.snapshot : ''}`;
  refreshAll();
};
window.deployCloudflared = async () => {
  const r = await apiAction('/api/v1/truenas/apps/deploy', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({kind: 'cloudflared'}) }, 'Starting Cloudflare Tunnel container...');
  if (r.ok) refreshAll();
};
window.openDeploy = (kind, id, title, ram, port) => {
  document.getElementById('depKind').value = kind;
  document.getElementById('depId').value = id;
  document.getElementById('depTitle').textContent = 'Install ' + title;
  document.getElementById('depName').value = (kind === 'stack' ? title : id);
  document.getElementById('depPool').value = defaultPoolMount();
  document.getElementById('depGameFields').style.display = kind === 'game' ? 'block' : 'none';
  if (ram) document.getElementById('depRam').value = ram;
  if (port) document.getElementById('depPort').value = port;
  document.getElementById('depErr').style.display = 'none';
  openModal('modalDeploy');
};
window.prefillVM = (tpl, cpus, ram) => {
  document.getElementById('vmNameInput').value = tpl + '-1';
  document.getElementById('vmIsoInput').value = tpl;
  document.getElementById('vmCpuInput').value = cpus;
  document.getElementById('vmRamInput').value = ram;
  openModal('modalVM');
};

async function pollMetrics() {
  if (!state.auth.authenticated) return;
  try {
    const r = await fetch('/api/v1/system/metrics');
    if (r.status === 401) { checkAuth(); return; }
    state.metrics = await r.json();
    renderMetrics();
  } catch (_) {}
}

async function refreshAll() {
  if (!state.auth.authenticated) return;
  const responses = await Promise.all([
    fetch('/api/v1/cluster/nodes'),
    fetch('/api/v1/truenas/snapshot'),
    fetch('/api/v1/catalog'),
    fetch('/api/v1/ingress/status'),
    fetch('/api/v1/backup/peers'),
    fetch('/api/v1/tasks'),
    fetch('/api/v1/media/vpn'),
    fetch('/api/v1/media/vpn/check')
  ]);
  if (responses.slice(0, 6).some(r => r.status === 401)) { checkAuth(); return; }
  const [nodesRes, tnRes, catRes, ingRes, peersRes, tasksRes, vpnSavedRes, vpnLiveRes] = await Promise.all(
    responses.map(r => r.json().catch(() => ({})))
  );
  state.nodes = nodesRes.nodes || [];
  state.truenas = tnRes || state.truenas;
  state.catalog = catRes || state.catalog;
  state.ingress = ingRes || state.ingress;
  state.peers = peersRes.peers || [];
  state.tasks = tasksRes.tasks || [];
  state.vpnSaved = vpnSavedRes || state.vpnSaved;
  state.vpnLive = vpnLiveRes || state.vpnLive;
  renderClusterAndTree();
  renderTrueNASViews();
  renderCatalog();
  renderIngressAndBackups();
  renderTasks();
  renderHome();
}

// Event Wiring
document.getElementById('heroVpnPill').addEventListener('click', () => document.getElementById('openMediaVpnBtn').click());
document.getElementById('heroRemotePill').addEventListener('click', () => switchView('network'));
document.getElementById('heroStoragePill').addEventListener('click', () => switchView('storage'));
document.getElementById('homeAutoToggle').addEventListener('click', () => {
  state.autoOpen = !state.autoOpen;
  document.getElementById('homeAutoGrid').classList.toggle('open', state.autoOpen);
  document.getElementById('homeAutoChevron').innerHTML = state.autoOpen ? 'Hide &#9652;' : 'Show &#9662;';
});
document.getElementById('truenasPill').addEventListener('click', () => {
  if (state.truenas.connected) switchView('storage');
  else openModal('modalTrueNAS');
});
['summaryConnectBtn', 'bannerConnectBtn'].forEach(id => document.getElementById(id).addEventListener('click', () => openModal('modalTrueNAS')));
['openJoinBtn', 'tableAddNodeBtn'].forEach(id => document.getElementById(id).addEventListener('click', async () => {
  openModal('modalJoin');
  const tok = await (await fetch('/api/v1/cluster/tokens', { method: 'POST' })).json();
  document.getElementById('joinCmdBox').textContent = `solar-agent --hub ${location.origin} --token ${tok.token} --role ai-compute`;
  refreshAll();
}));
document.getElementById('copyJoinBtn').addEventListener('click', () => copyText(document.getElementById('joinCmdBox').textContent));

document.getElementById('tnSubmitBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Connecting...', async () => {
  const errEl = document.getElementById('tnError'); errEl.style.display = 'none';
  const res = await fetch('/api/v1/truenas/connect', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ host: document.getElementById('tnHostInput').value, api_key: document.getElementById('tnKeyInput').value, insecure_skip_verify: document.getElementById('tnInsecure').checked })
  });
  const data = await res.json();
  if (!res.ok) { errEl.textContent = data.error || 'Connection failed'; errEl.style.display = 'block'; return; }
  toast('Storage engine connected!', 'ok');
  closeModals(); refreshAll();
}));
document.getElementById('tnDisconnectBtn').addEventListener('click', async () => {
  await apiAction('/api/v1/truenas/disconnect', { method: 'POST' }, 'Disconnected');
  closeModals(); refreshAll();
});

document.getElementById('openCreatePoolBtn').addEventListener('click', () => {
  const box = document.getElementById('unusedDiskChecks');
  const disks = state.truenas.unused_disks || [];
  box.innerHTML = disks.length ? disks.map(d => `<label style="display:flex;align-items:center;gap:8px;padding:4px 0;"><input type="checkbox" class="pool-disk-cb" value="${d.name}" checked style="width:auto;" /><span><strong>/dev/${d.name}</strong> · ${d.model || 'Disk'} (${fmtBytes(d.size)})</span></label>`).join('')
    : '<div style="color:var(--muted);font-size:12px;">No unused disks detected (all attached data drives are already in a pool).</div>';
  document.getElementById('poolErr').style.display = 'none';
  openModal('modalPool');
});
document.getElementById('poolCreateSubmit').addEventListener('click', (e) => withBusy(e.currentTarget, 'Creating Pool...', async () => {
  const errEl = document.getElementById('poolErr'); errEl.style.display = 'none';
  const disks = Array.from(document.querySelectorAll('.pool-disk-cb:checked')).map(cb => cb.value);
  const res = await fetch('/api/v1/truenas/pools', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ name: document.getElementById('poolNameInput').value, topology: document.getElementById('poolTopoSelect').value, disks }) });
  const data = await res.json();
  if (!res.ok) { errEl.textContent = data.error; errEl.style.display = 'block'; return; }
  toast('Storage pool created!', 'ok');
  closeModals(); refreshAll();
}));

document.getElementById('newShareBtn').addEventListener('click', () => {
  document.getElementById('shPath').value = defaultPoolMount() + '/solar/data';
  openModal('modalShare');
});
document.getElementById('shSubmitBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Creating...', async () => {
  const errEl = document.getElementById('shErr'); errEl.style.display = 'none';
  const res = await fetch('/api/v1/truenas/shares', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ name: document.getElementById('shName').value, path: document.getElementById('shPath').value, create_dataset: document.getElementById('shCreateDs').checked, guest_ok: document.getElementById('shGuest').checked, time_machine: document.getElementById('shTM').checked }) });
  const data = await res.json();
  if (!res.ok) { errEl.textContent = data.error; errEl.style.display = 'block'; return; }
  toast('Shared folder created!', 'ok');
  closeModals(); refreshAll();
}));

document.getElementById('openMediaStackBtn').addEventListener('click', () => openDeploy('media-suite', 'solar-media-suite', 'Full Media Suite'));
document.getElementById('depSubmitBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Starting...', async () => {
  const errEl = document.getElementById('depErr'); errEl.style.display = 'none';
  const res = await fetch('/api/v1/truenas/apps/deploy', {
    method: 'POST', headers: {'Content-Type':'application/json'},
    body: JSON.stringify({
      kind: document.getElementById('depKind').value,
      id: document.getElementById('depId').value,
      app_name: document.getElementById('depName').value,
      pool_mount: document.getElementById('depPool').value,
      ram_gb: parseInt(document.getElementById('depRam').value, 10) || 6,
      port: parseInt(document.getElementById('depPort').value, 10) || 25565,
      mc_loader: document.getElementById('depLoader').value
    })
  });
  const data = await res.json();
  if (!res.ok) { errEl.textContent = data.error || 'Install failed'; errEl.style.display = 'block'; return; }
  closeModals();
  toast(`Installing ${data.app_name || 'app'} — tracking live progress below!`, 'info');
  refreshAll();
}));

document.getElementById('openComposeBtn').addEventListener('click', () => { document.getElementById('cmpPool').value = defaultPoolMount(); openModal('modalCompose'); });
document.getElementById('cmpWrapBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Validating...', async () => {
  const res = await (await fetch('/api/v1/catalog/wrap-compose', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ stack_id: document.getElementById('cmpId').value || 'custom', yaml: document.getElementById('cmpYaml').value }) })).json();
  const out = document.getElementById('cmpOut'); out.style.display = 'block'; out.textContent = res.normalized_yaml || res.error;
}));
document.getElementById('cmpDeployBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Starting...', async () => {
  const res = await fetch('/api/v1/truenas/apps/deploy', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ kind: 'custom', app_name: document.getElementById('cmpId').value || 'custom', pool_mount: document.getElementById('cmpPool').value, custom_yaml: document.getElementById('cmpYaml').value }) });
  const data = await res.json();
  if (!res.ok) {
    const out = document.getElementById('cmpOut'); out.style.display = 'block'; out.textContent = data.error;
    toast(data.error || 'Deploy failed', 'err');
    return;
  }
  closeModals();
  toast(`Installing ${data.app_name} — watching progress below!`, 'info');
  refreshAll();
}));

document.getElementById('openModBrowserBtn').addEventListener('click', () => {
  document.getElementById('modPoolMount').value = defaultPoolMount();
  document.getElementById('modInstallMsg').style.display = 'none';
  openModal('modalMods');
  searchMods();
});
document.getElementById('modGoBtn').addEventListener('click', searchMods);
async function searchMods() {
  const q = document.getElementById('modSearchInput').value, loader = document.getElementById('modLoader').value;
  const ver = document.getElementById('modGameVer').value || '1.21.4';
  const list = document.getElementById('modList'); list.innerHTML = '<div style="color:var(--muted);padding:12px;">Searching Modrinth...</div>';
  const res = await (await fetch(`/api/v1/arcade/mods/search?loader=${encodeURIComponent(loader)}&version=${encodeURIComponent(ver)}&q=${encodeURIComponent(q)}`)).json();
  list.innerHTML = (res.hits || []).map(m => `<div style="padding:10px;border-bottom:1px solid var(--border);display:flex;justify-content:space-between;align-items:center;gap:12px;"><div><strong>${m.title}</strong><div style="color:var(--muted);font-size:12px;margin-top:2px;">${m.description}</div></div><div style="display:flex;align-items:center;gap:8px;flex-shrink:0;"><span class="badge ok">${(m.downloads/1e6).toFixed(1)}M</span><button class="btn sm" onclick="installModrinthMod('${m.project_id}','${m.title.replace(/'/g,'')}')">Install</button></div></div>`).join('') || `<div style="color:var(--muted);padding:12px;">${res.error || 'No results.'}</div>`;
}

// Media Suite VPN & Auto-Wire Modal
document.getElementById('openMediaVpnBtn').addEventListener('click', async () => {
  document.getElementById('vpnPool').value = defaultPoolMount();
  document.getElementById('vpnStatusOut').style.display = 'none';
  openModal('modalMediaVPN');
  const d = await (await fetch('/api/v1/media/vpn')).json();
  document.getElementById('vpnSavedBadge').innerHTML = d.configured
    ? `<span class="badge ok">Configured</span> &nbsp; Endpoint: <code>${d.config.endpoint}</code> (${d.config.saved_path || 'saved'})`
    : `<span class="badge warn">Not Configured</span> &nbsp; Upload your WireGuard <code>wg0.conf</code> before starting qBittorrent.`;
});
document.getElementById('vpnFileInput').addEventListener('change', async (e) => {
  const f = e.target.files[0];
  if (!f) return;
  document.getElementById('vpnConfText').value = await f.text();
});
document.getElementById('vpnSaveBtn').addEventListener('click', async () => {
  const out = document.getElementById('vpnStatusOut'); out.style.display = 'block'; out.textContent = 'Validating & saving wg0.conf (0600)...';
  const res = await fetch('/api/v1/media/vpn', {
    method: 'POST', headers: {'Content-Type':'application/json'},
    body: JSON.stringify({
      wg0_conf: document.getElementById('vpnConfText').value,
      pool_mount: document.getElementById('vpnPool').value,
      provider_name: document.getElementById('vpnProvider').value
    })
  });
  const d = await res.json();
  out.textContent = res.ok ? `Saved WireGuard kill-switch config -> ${d.config.saved_path}\nEndpoint: ${d.config.endpoint}\nAddress: ${d.config.address}` : (d.error || 'Save failed');
  if (res.ok) document.getElementById('vpnSavedBadge').innerHTML = `<span class="badge ok">Configured</span> &nbsp; Endpoint: <code>${d.config.endpoint}</code>`;
  refreshAll();
});
document.getElementById('vpnCheckBtn').addEventListener('click', async () => {
  const out = document.getElementById('vpnStatusOut'); out.style.display = 'block'; out.textContent = 'Querying Gluetun control server...';
  const d = await (await fetch('/api/v1/media/vpn/check')).json();
  out.textContent = d.reachable ? `VPN Active\nPublic IP: ${d.public_ip}\nLocation: ${d.city || ''} ${d.country || ''}` : `Gluetun unreachable (${d.error || 'deploy Media Suite first'})`;
});
document.getElementById('mediaAutoWireBtn').addEventListener('click', async () => {
  const out = document.getElementById('vpnStatusOut'); out.style.display = 'block'; out.textContent = 'Wiring Prowlarr, Radarr, Sonarr, Lidarr, Seerr & qBittorrent...';
  const res = await fetch('/api/v1/media/autowire', {
    method: 'POST', headers: {'Content-Type':'application/json'},
    body: JSON.stringify({ appdata_root: document.getElementById('vpnPool').value + '/solar/appdata', host: '127.0.0.1' })
  });
  const d = await res.json();
  out.textContent = JSON.stringify(d, null, 2);
  refreshAll();
});

// Snapshot Modal
document.getElementById('openSnapModalBtn').addEventListener('click', openSnapModal);
document.getElementById('snapSubmitBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Snapshotting...', async () => {
  const errEl = document.getElementById('snapErr'); errEl.style.display = 'none';
  const res = await fetch('/api/v1/truenas/snapshots', {
    method: 'POST', headers: {'Content-Type':'application/json'},
    body: JSON.stringify({ dataset: document.getElementById('snapDataset').value, name: document.getElementById('snapName').value })
  });
  const d = await res.json();
  if (!res.ok) { errEl.textContent = d.error; errEl.style.display = 'block'; return; }
  toast('ZFS snapshot created!', 'ok');
  closeModals(); refreshAll();
}));

document.getElementById('openIsoModalBtn').addEventListener('click', () => openModal('modalVM'));
document.getElementById('vmDetectBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Inspecting...', async () => {
  const res = await (await fetch('/api/v1/vms/detect-iso', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ iso: document.getElementById('vmIsoInput').value }) })).json();
  const out = document.getElementById('vmDetectOut'); out.style.display = 'block'; out.textContent = JSON.stringify(res, null, 2);
}));
document.getElementById('vmCreateBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Creating VM...', async () => {
  const errEl = document.getElementById('vmErr'); errEl.style.display = 'none';
  const res = await fetch('/api/v1/truenas/vms', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ name: document.getElementById('vmNameInput').value, type: 'VM', image: document.getElementById('vmIsoInput').value, cpus: parseInt(document.getElementById('vmCpuInput').value, 10) || 4, memory_gb: parseInt(document.getElementById('vmRamInput').value, 10) || 8 }) });
  const data = await res.json();
  if (!res.ok) { errEl.textContent = data.error; errEl.style.display = 'block'; return; }
  toast('Virtual Machine created!', 'ok');
  closeModals(); refreshAll();
}));

// AI Search Events
document.getElementById('openAddAIShareBtn').addEventListener('click', () => openModal('modalAIShare'));
document.getElementById('aiShareSubmit').addEventListener('click', (e) => withBusy(e.currentTarget, 'Indexing...', async () => {
  const errEl = document.getElementById('aiShareErr'); errEl.style.display = 'none';
  const res = await fetch('/api/v1/ai/shares', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ share_id: document.getElementById('aiShareId').value || 'docs', root_path: document.getElementById('aiSharePath').value }) });
  const data = await res.json();
  if (!res.ok) { errEl.textContent = data.error || 'Failed'; errEl.style.display = 'block'; return; }
  toast('Folder added & indexing started!', 'ok');
  closeModals(); loadAIStatus();
}));
document.getElementById('aiSearchBtn').addEventListener('click', runAISearch);
document.getElementById('aiQueryInput').addEventListener('keydown', e => { if (e.key === 'Enter') runAISearch(); });
async function runAISearch() {
  const q = document.getElementById('aiQueryInput').value;
  document.getElementById('aiResultsWrap').innerHTML = `<div class="card" style="color:var(--muted);"><span class="spinner" style="margin-right:8px;vertical-align:middle;"></span>Searching locally...</div>`;
  const res = await (await fetch('/api/v1/ai/search', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ query: q, limit: 20 }) })).json();
  const hits = res.results || [];
  document.getElementById('aiResultsWrap').innerHTML = hits.length
    ? `<div class="card"><table><thead><tr><th>File</th><th>Share</th><th>Modality</th><th>Snippet</th></tr></thead><tbody>${hits.map(h => `<tr><td><strong>${h.rel_path}</strong></td><td>${h.share_id}</td><td><span class="badge info">${h.modality}</span></td><td style="color:var(--muted);font-size:12px;">${(h.snippet||'').slice(0,120)}</td></tr>`).join('')}</tbody></table></div>`
    : `<div class="card" style="color:var(--muted);">No matches found (drop files into Documents/Photos or add a folder via <strong>+ Index Folder</strong>).</div>`;
}
document.getElementById('aiRetryBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Retrying...', async () => {
  await apiAction('/api/v1/ai/retry-failed', { method: 'POST' }, 'Re-queued any failed files');
  loadAIStatus();
}));
document.getElementById('aiDupsBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Scanning...', async () => {
  const data = await (await fetch('/api/v1/ai/duplicates')).json();
  const dups = data.duplicates || [];
  document.getElementById('aiResultsWrap').innerHTML = dups.length
    ? `<div class="card"><div class="card-head"><div class="card-title">Duplicate Groups (${dups.length})</div></div>${dups.map(d => `<div style="padding:8px 0;border-bottom:1px solid var(--border);"><strong>Reclaimable: ${fmtBytes(d.reclaimable_bytes)}</strong><div style="color:var(--muted);font-size:12px;">${d.files.map(f => f.rel_path).join(' &middot; ')}</div></div>`).join('')}</div>`
    : `<div class="card" style="color:#4ade80;">No duplicate files detected across indexed shares.</div>`;
  toast(dups.length ? `Found ${dups.length} duplicate group(s)` : 'No duplicates found!', 'ok');
}));

// Cloudflare & Routes
document.getElementById('openCfModalBtn').addEventListener('click', () => openModal('modalCF'));
document.getElementById('cfSubmitBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Connecting...', async () => {
  const errEl = document.getElementById('cfErr'); errEl.style.display = 'none';
  const res = await fetch('/api/v1/ingress/cloudflare/connect', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ account_id: document.getElementById('cfAcc').value, zone_id: document.getElementById('cfZone').value, domain: document.getElementById('cfDomain').value, api_token: document.getElementById('cfToken').value }) });
  const data = await res.json();
  if (!res.ok) { errEl.textContent = data.error; errEl.style.display = 'block'; return; }
  toast('Cloudflare Tunnel connected!', 'ok');
  closeModals(); refreshAll();
}));
document.getElementById('openAddRouteBtn').addEventListener('click', () => openModal('modalRoute'));
document.getElementById('rtSubmitBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Publishing...', async () => {
  const errEl = document.getElementById('rtErr'); errEl.style.display = 'none';
  const res = await fetch('/api/v1/ingress/routes', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ app: document.getElementById('rtApp').value, subdomain: document.getElementById('rtSub').value, target: document.getElementById('rtTarget').value, mode: 'cloudflare-tunnel', auth_mode: document.getElementById('rtAuth').value }) });
  const data = await res.json();
  if (!res.ok) { errEl.textContent = data.error; errEl.style.display = 'block'; return; }
  toast('Published route on your domain!', 'ok');
  closeModals(); refreshAll();
}));

// Buddy Backup & Real File Download for Solar Seed
document.getElementById('openPairBuddyBtn').addEventListener('click', () => openModal('modalBuddy'));
document.getElementById('bdSubmitBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Saving...', async () => {
  const r = await apiAction('/api/v1/backup/peers', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ display_name: document.getElementById('bdName').value, endpoint: document.getElementById('bdEnd').value, quota_given_gb: parseInt(document.getElementById('bdGive').value, 10) || 2000, bandwidth_mode: document.getElementById('bdBw').value }) }, 'Buddy peer saved!');
  if (r.ok) { closeModals(); refreshAll(); }
}));
document.getElementById('openSeedModalBtn').addEventListener('click', () => openModal('modalSeed'));
document.getElementById('seedExportBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Encrypting...', async () => {
  const pass = document.getElementById('seedPassInput').value;
  const res = await (await fetch('/api/v1/seed/export', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ passphrase: pass }) })).json();
  closeModals();
  if (res.seed_base64) {
    const raw = Uint8Array.from(atob(res.seed_base64), c => c.charCodeAt(0));
    const a = document.createElement('a');
    a.href = URL.createObjectURL(new Blob([raw], { type: 'application/octet-stream' }));
    a.download = 'solar-seed.enc';
    a.click();
    toast('Downloaded encrypted solar-seed.enc!', 'ok');
  } else {
    toast(res.error || 'Seed export failed', 'err');
  }
  const box = document.getElementById('seedOutputBox'); box.style.display = 'block';
  box.textContent = res.recovery_kit ? `${res.recovery_kit}\nDownloaded solar-seed.enc (${res.encrypted_bytes} bytes)` : (res.error || 'Failed');
  refreshAll();
}));

// Diagnostics & Updates
document.getElementById('runHealthBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Checking...', async () => {
  const rep = await (await fetch('/api/v1/diagnostics/run', { method: 'POST' })).json();
  document.getElementById('diagResultsWrap').innerHTML = `<div class="card"><div class="card-head"><div class="card-title">20-Point Diagnostics (${rep.pass_count} pass / ${rep.warn_count} warn / ${rep.fail_count} fail)</div><span class="badge ${rep.overall_status}">${rep.overall_status}</span></div><table><thead><tr><th>Check</th><th>Status</th><th>Details</th></tr></thead><tbody>${(rep.checks||[]).map(c => `<tr><td><strong>${c.name}</strong></td><td><span class="badge ${c.status}">${c.status}</span></td><td style="color:var(--muted)">${c.summary}${c.action ? ' — ' + c.action : ''}</td></tr>`).join('')}</tbody></table></div>`;
  toast(`Diagnostics complete: ${rep.pass_count} pass · ${rep.warn_count} warn · ${rep.fail_count} fail`, rep.fail_count ? 'err' : 'ok');
  refreshAll();
}));
document.getElementById('checkUpdatesBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Checking...', async () => {
  const res = await fetch('/api/v1/truenas/updates');
  const d = await res.json();
  const b = document.getElementById('updatesBanner'); b.style.display = 'block';
  b.innerHTML = `<div class="banner"><div class="banner-text">${res.ok ? `System Updates: <strong>${d.status}</strong> ${d.version || ''}` : d.error}</div></div>`;
  toast(res.ok ? `Update status: ${d.status}` : (d.error || 'Update check failed'), res.ok ? 'ok' : 'err');
  refreshAll();
}));

document.getElementById('refreshAllBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Refreshing...', async () => {
  await refreshAll();
  toast('Refreshed live server status', 'ok');
}));
document.getElementById('storageRefreshBtn').addEventListener('click', (e) => withBusy(e.currentTarget, 'Scanning...', async () => {
  await refreshAll();
  toast('Drives & storage pools rescanned', 'ok');
}));

// Authentication & First-Boot Setup Flow
function renderAuthOverlay() {
  const ov = document.getElementById('authOverlay');
  const logoutBtn = document.getElementById('logoutBtn');
  if (state.auth.authenticated) {
    ov.classList.remove('open');
    logoutBtn.style.display = 'inline-flex';
    logoutBtn.textContent = state.auth.user ? `Sign Out (${state.auth.user.username})` : 'Sign Out';
    return;
  }
  logoutBtn.style.display = 'none';
  ov.classList.add('open');
  const isSetup = !!state.auth.setup_required;
  document.getElementById('authTitle').textContent = isSetup ? 'Initialize SolarOS' : 'Sign in to SolarOS';
  document.getElementById('authSub').textContent = isSetup
    ? 'Create your local SolarOS administrator account to lock down this server.'
    : 'Enter your SolarOS administrator credentials.';
  document.getElementById('authConfirmWrap').style.display = isSetup ? 'block' : 'none';
  document.getElementById('authSubmitBtn').textContent = isSetup ? 'Create Admin & Continue' : 'Sign In';
  const tnEl = document.getElementById('authTnStatus');
  if (state.auth.truenas_connected) {
    tnEl.style.display = 'block';
    tnEl.innerHTML = `<span class="badge ok">TrueNAS SCALE Connected Automatically</span>`;
  } else {
    tnEl.style.display = 'none';
  }
}

async function checkAuth() {
  try {
    const d = await (await fetch('/api/v1/auth/status')).json();
    state.auth = d;
    renderAuthOverlay();
    if (d.authenticated) {
      pollMetrics();
      refreshAll();
      if (!metricsTimer) metricsTimer = setInterval(pollMetrics, 2000);
      if (!d.onboarding_complete) openGuidedWizard();
    }
  } catch (_) {}
}

async function submitAuth() {
  const errEl = document.getElementById('authErr'); errEl.style.display = 'none';
  const username = document.getElementById('authUser').value;
  const password = document.getElementById('authPass').value;
  const isSetup = !!state.auth.setup_required;
  if (isSetup && password !== document.getElementById('authPass2').value) {
    errEl.textContent = 'Passwords do not match'; errEl.style.display = 'block'; return;
  }
  const ep = isSetup ? '/api/v1/auth/setup' : '/api/v1/auth/login';
  const res = await fetch(ep, { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ username, password }) });
  const d = await res.json();
  if (!res.ok) { errEl.textContent = d.error || 'Authentication failed'; errEl.style.display = 'block'; return; }
  document.getElementById('authPass').value = '';
  document.getElementById('authPass2').value = '';
  await checkAuth();
}

document.getElementById('authSubmitBtn').addEventListener('click', submitAuth);
['authPass', 'authPass2'].forEach(id => document.getElementById(id).addEventListener('keydown', e => { if (e.key === 'Enter') submitAuth(); }));
document.getElementById('logoutBtn').addEventListener('click', async () => {
  await fetch('/api/v1/auth/logout', { method: 'POST' });
  await checkAuth();
});

// =========================================================================
// Plain-English 6-Step Guided Setup Wizard ("Ask simple questions, do it all")
// =========================================================================
const wiz = {
  step: 0,
  data: null,
  pollTimer: null,
  plan: {
    server_name: 'Home Server',
    timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'America/Los_Angeles',
    create_pool: false,
    pool_name: 'tank',
    pool_topology: 'MIRROR',
    pool_disks: [],
    bundles: ['media', 'photos', 'ai-search'],
    vpn_mode: 'skip',
    vpn_provider: 'mullvad',
    vpn_wg0_conf: '',
    vpn_username: '',
    vpn_password: '',
    vpn_region: 'Switzerland',
    remote_mode: 'lan-only',
    cf_domain: '',
    cf_api_token: ''
  }
};
const WIZ_STEP_LABELS = ['1. Server', '2. Drives', '3. Features', '4. VPN', '5. Remote', '6. Build'];

async function openGuidedWizard() {
  try {
    const d = await (await fetch('/api/v1/wizard/state')).json();
    wiz.data = d;
    wiz.step = 0;
    wiz.plan.server_name = d.server_name || 'Home Server';
    if (d.timezone) wiz.plan.timezone = d.timezone;
    if (Array.isArray(d.selected_bundles) && d.selected_bundles.length > 0) {
      wiz.plan.bundles = [...d.selected_bundles];
    }
    if (d.recommended_storage && d.unused_disks && d.unused_disks.length > 0 && (!d.pools || d.pools.length === 0)) {
      wiz.plan.create_pool = true;
      wiz.plan.pool_topology = d.recommended_storage.topology || 'MIRROR';
      wiz.plan.pool_disks = d.unused_disks.map(x => x.name);
    } else {
      wiz.plan.create_pool = false;
      wiz.plan.pool_disks = (d.unused_disks || []).map(x => x.name);
    }
    if (d.vpn_configured) {
      wiz.plan.vpn_mode = 'keep';
    }
    if (d.cloudflare_connected) {
      wiz.plan.remote_mode = 'keep';
      wiz.plan.cf_domain = d.cloudflare_domain || '';
    }
    document.getElementById('wizOverlay').classList.add('open');
    renderWizard();
  } catch (e) { console.error('Wizard load failed:', e); }
}

function closeGuidedWizard() {
  if (wiz.pollTimer) { clearInterval(wiz.pollTimer); wiz.pollTimer = null; }
  document.getElementById('wizOverlay').classList.remove('open');
  refreshAll();
}

document.getElementById('openWizardBtn').addEventListener('click', openGuidedWizard);
document.getElementById('wizSkipBtn').addEventListener('click', async () => {
  await fetch('/api/v1/wizard/skip', { method: 'POST' });
  closeGuidedWizard();
});

function renderWizard() {
  const bar = document.getElementById('wizStepBar');
  bar.innerHTML = WIZ_STEP_LABELS.map((lbl, i) =>
    `<div class="wiz-step-pill ${i === wiz.step ? 'active' : (i < wiz.step ? 'done' : '')}">${lbl}</div>`
  ).join('');

  const body = document.getElementById('wizBody');
  const foot = document.getElementById('wizFoot');
  const d = wiz.data || {};
  const p = wiz.plan;

  if (wiz.step === 0) {
    body.innerHTML = `
      <h2 class="wiz-title">Let's set up your server</h2>
      <div class="wiz-sub">Answer a few quick questions and SolarOS will configure your drives, folders, VPN, apps, AI file search, and remote access automatically.</div>
      <div style="margin:12px 0;">${d.truenas_connected ? `<span class="badge ok">TrueNAS Storage Engine Connected Automatically</span>` : `<span class="badge warn">TrueNAS Engine Not Connected Yet</span>`}</div>
      <div class="field"><label>What should we call this server?</label><input id="wServerName" type="text" value="${p.server_name}" placeholder="Home Server" /></div>
      <div class="field"><label>Your Timezone (auto-detected)</label><input id="wTz" type="text" value="${p.timezone}" /></div>
    `;
    foot.innerHTML = `<span style="color:var(--dim);font-size:12px;">Takes about 2 minutes</span><button class="btn" id="wNext">Next: Your Drives &rarr;</button>`;
    document.getElementById('wNext').onclick = () => {
      p.server_name = document.getElementById('wServerName').value.trim() || 'Home Server';
      p.timezone = document.getElementById('wTz').value.trim() || 'America/Los_Angeles';
      wiz.step = 1; renderWizard();
    };
    return;
  }

  if (wiz.step === 1) {
    const pools = d.pools || [];
    const unused = d.unused_disks || [];
    const rec = d.recommended_storage;
    let html = `<h2 class="wiz-title">Your Storage Drives</h2>`;
    if (pools.length > 0) {
      html += `<div class="wiz-sub">Your storage pool <strong>${pools[0].name}</strong> (${fmtBytes(pools[0].size)}) is already set up! SolarOS will automatically organize your Media, Photos, Documents, and App folders on it.</div>`;
    } else if (unused.length > 0) {
      html += `<div class="wiz-sub">We found <strong>${unused.length} empty drive(s)</strong> ready for your files. ${rec ? `Recommended: <strong>${rec.topology}</strong> (${fmtBytes(rec.usable_bytes)} usable — ${rec.reason}).` : ''}</div>`;
      html += `<div class="card" style="margin-top:10px;">
        <label style="display:flex;align-items:center;gap:8px;margin-bottom:10px;cursor:pointer;"><input id="wCreatePool" type="checkbox" ${p.create_pool?'checked':''} style="width:auto;" /><strong>Set up these drives automatically</strong></label>
        <div style="display:grid;grid-template-columns:1fr 1fr;gap:8px;">
          <div class="field"><label>Storage Name</label><input id="wPoolName" type="text" value="${p.pool_name}" /></div>
          <div class="field"><label>Protection Level</label><select id="wPoolTopo">
            <option value="MIRROR" ${p.pool_topology==='MIRROR'?'selected':''}>Mirror (Safe, 2+ drives)</option>
            <option value="RAIDZ1" ${p.pool_topology==='RAIDZ1'?'selected':''}>RAIDZ1 (Survives 1 failure, 3+ drives)</option>
            <option value="RAIDZ2" ${p.pool_topology==='RAIDZ2'?'selected':''}>RAIDZ2 (Survives 2 failures, 4+ drives)</option>
            <option value="STRIPE" ${p.pool_topology==='STRIPE'?'selected':''}>Single / No Parity (1+ drives)</option>
          </select></div>
        </div>
        <div style="margin-top:6px;">${unused.map(u => `<div style="font-size:12px;color:var(--muted);padding:3px 0;">&bull; <strong>/dev/${u.name}</strong> — ${u.model || 'Drive'} (${fmtBytes(u.size)})</div>`).join('')}</div>
      </div>`;
    } else {
      html += `<div class="wiz-sub">No extra data drives are plugged in yet (only your OS boot drive is installed). That's totally fine—you can finish picking your preferences right now and re-open <strong>Setup Wizard</strong> anytime after adding data drives!</div>`;
    }
    body.innerHTML = html;
    foot.innerHTML = `<button class="btn ghost" id="wBack">&larr; Back</button><button class="btn" id="wNext">Next: Pick Features &rarr;</button>`;
    document.getElementById('wBack').onclick = () => { wiz.step = 0; renderWizard(); };
    document.getElementById('wNext').onclick = () => {
      const cb = document.getElementById('wCreatePool');
      if (cb) {
        p.create_pool = cb.checked;
        p.pool_name = document.getElementById('wPoolName').value.trim() || 'tank';
        p.pool_topology = document.getElementById('wPoolTopo').value;
      }
      wiz.step = 2; renderWizard();
    };
    return;
  }

  if (wiz.step === 2) {
    const bundles = d.bundles || [];
    body.innerHTML = `
      <h2 class="wiz-title">What do you want your server to do?</h2>
      <div class="wiz-sub">Pick everything you want—SolarOS installs, connects, and updates them automatically.</div>
      <div class="wiz-grid" style="margin-top:10px;">
        ${bundles.map(b => {
          const on = p.bundles.includes(b.id);
          return `<button type="button" class="wiz-choice ${on?'selected':''}" data-bundle="${b.id}">
            <div class="wiz-choice-head"><span>${b.title}</span><span class="badge ${on?'ok':'info'}">${on?'Selected':'Add'}</span></div>
            <div style="font-size:11.5px;color:#93c5fd;">${b.tagline}</div>
            <div class="wiz-choice-desc">${b.description}</div>
          </button>`;
        }).join('')}
      </div>
    `;
    body.querySelectorAll('[data-bundle]').forEach(btn => btn.onclick = () => {
      const id = btn.dataset.bundle;
      if (p.bundles.includes(id)) p.bundles = p.bundles.filter(x => x !== id);
      else p.bundles.push(id);
      renderWizard();
    });
    foot.innerHTML = `<button class="btn ghost" id="wBack">&larr; Back</button><button class="btn" id="wNext">Next: VPN Setup &rarr;</button>`;
    document.getElementById('wBack').onclick = () => { wiz.step = 1; renderWizard(); };
    document.getElementById('wNext').onclick = () => { wiz.step = 3; renderWizard(); };
    return;
  }

  if (wiz.step === 3) {
    const providers = d.vpn_providers || [];
    const selProv = providers.find(x => x.id === p.vpn_provider) || providers[0];
    const showForm = p.vpn_mode !== 'skip' && p.vpn_mode !== 'keep';
    const armedLabel = d.vpn_configured && d.vpn_summary ? `${d.vpn_summary.provider_name || 'VPN'} (${d.vpn_summary.endpoint})` : '';
    body.innerHTML = `
      <h2 class="wiz-title">Which VPN are you using?</h2>
      <div class="wiz-sub">SolarOS locks qBittorrent strictly behind a Gluetun kill-switch so downloads stop instantly if the VPN ever drops.</div>
      ${d.vpn_configured ? `
        <div class="card" style="margin-top:10px;border-color:#22c55e;">
          <div style="display:flex;justify-content:space-between;align-items:center;gap:10px;">
            <div><span class="badge ok">Already Armed</span> <strong style="margin-left:6px;">${armedLabel}</strong></div>
            ${p.vpn_mode === 'keep'
              ? `<button type="button" class="btn ghost sm" id="wChangeVpn">Change VPN</button>`
              : `<button type="button" class="btn ghost sm" id="wKeepVpn">Keep Current VPN</button>`}
          </div>
          ${p.vpn_mode === 'keep' ? `<div style="font-size:12px;color:var(--muted);margin-top:6px;">SolarOS will automatically carry this VPN onto your new storage pool and wire it into qBittorrent.</div>` : ''}
        </div>
      ` : ''}
      ${p.vpn_mode !== 'keep' ? `
      <div class="wiz-grid" style="margin-top:10px;grid-template-columns:repeat(auto-fill,minmax(160px,1fr));">
        ${providers.map(v => {
          const on = showForm && p.vpn_provider === v.id;
          return `<button type="button" class="wiz-choice ${on?'selected':''}" data-vpn="${v.id}">
            <div class="wiz-choice-head"><span>${v.name}</span>${v.badge?`<span class="badge ${v.recommended?'ok':'info'}">${v.badge}</span>`:''}</div>
          </button>`;
        }).join('')}
        <button type="button" class="wiz-choice ${!showForm?'selected':''}" data-vpn="skip">
          <div class="wiz-choice-head"><span>Skip for now</span></div>
          <div class="wiz-choice-desc">I'll add a VPN later</div>
        </button>
      </div>
      ` : ''}
      ${showForm && selProv ? `
        <div class="card" style="margin-top:12px;">
          <div style="font-size:12.5px;color:#cbd5e1;margin-bottom:10px;">
            ${selProv.setup_hint} ${selProv.help_url ? `<a href="${selProv.help_url}" target="_blank" style="color:#60a5fa;">Open ${selProv.name} &nearr;</a>` : ''}
          </div>
          ${selProv.supports_wg_conf ? `
            <div class="field">
              <label>Upload or paste your <code>wg0.conf</code> file</label>
              <input id="wVpnFile" type="file" accept=".conf,.txt" style="margin-bottom:6px;font-size:12px;color:var(--muted);" />
              <textarea id="wVpnConf" rows="4" placeholder="[Interface]&#10;PrivateKey = ...&#10;Address = ...&#10;[Peer]&#10;PublicKey = ...&#10;Endpoint = ...">${p.vpn_wg0_conf}</textarea>
            </div>
          ` : `
            <div style="display:grid;grid-template-columns:1fr 1fr;gap:8px;">
              <div class="field"><label>${selProv.name} Username</label><input id="wVpnUser" type="text" value="${p.vpn_username}" placeholder="p1234567" /></div>
              <div class="field"><label>Password</label><input id="wVpnPass" type="password" value="${p.vpn_password}" /></div>
            </div>
            <div class="field"><label>Preferred Server Country</label><input id="wVpnRegion" type="text" value="${p.vpn_region}" placeholder="Switzerland" /></div>
          `}
        </div>
      ` : ''}
    `;
    const chBtn = document.getElementById('wChangeVpn');
    if (chBtn) chBtn.onclick = () => { p.vpn_mode = 'wireguard_conf'; renderWizard(); };
    const kpBtn = document.getElementById('wKeepVpn');
    if (kpBtn) kpBtn.onclick = () => { p.vpn_mode = 'keep'; renderWizard(); };
    body.querySelectorAll('[data-vpn]').forEach(btn => btn.onclick = () => {
      const id = btn.dataset.vpn;
      if (id === 'skip') { p.vpn_mode = 'skip'; }
      else {
        p.vpn_provider = id;
        const found = providers.find(x => x.id === id);
        p.vpn_mode = (found && found.supports_wg_conf) ? 'wireguard_conf' : 'openvpn_creds';
      }
      renderWizard();
    });
    const fIn = document.getElementById('wVpnFile');
    if (fIn) fIn.onchange = async e => {
      if (e.target.files[0]) {
        p.vpn_wg0_conf = await e.target.files[0].text();
        document.getElementById('wVpnConf').value = p.vpn_wg0_conf;
      }
    };
    foot.innerHTML = `<button class="btn ghost" id="wBack">&larr; Back</button><button class="btn" id="wNext">Next: Remote Access &rarr;</button>`;
    document.getElementById('wBack').onclick = () => { wiz.step = 2; renderWizard(); };
    document.getElementById('wNext').onclick = () => {
      if (document.getElementById('wVpnConf')) p.vpn_wg0_conf = document.getElementById('wVpnConf').value;
      if (document.getElementById('wVpnUser')) p.vpn_username = document.getElementById('wVpnUser').value;
      if (document.getElementById('wVpnPass')) p.vpn_password = document.getElementById('wVpnPass').value;
      if (document.getElementById('wVpnRegion')) p.vpn_region = document.getElementById('wVpnRegion').value;
      wiz.step = 4; renderWizard();
    };
    return;
  }

  if (wiz.step === 4) {
    body.innerHTML = `
      <h2 class="wiz-title">Access from outside your home?</h2>
      <div class="wiz-sub">Zero router port-forwarding required. Your home IP stays hidden.</div>
      ${d.cloudflare_connected ? `
        <div class="card" style="margin-top:10px;border-color:#22c55e;">
          <div style="display:flex;justify-content:space-between;align-items:center;gap:10px;">
            <div><span class="badge ok">Already Connected</span> <strong style="margin-left:6px;">${d.cloudflare_domain}</strong> (Cloudflare Tunnel)</div>
            ${p.remote_mode === 'keep'
              ? `<button type="button" class="btn ghost sm" id="wChangeRem">Change</button>`
              : `<button type="button" class="btn ghost sm" id="wKeepRem">Keep ${d.cloudflare_domain}</button>`}
          </div>
          ${p.remote_mode === 'keep' ? `<div style="font-size:12px;color:var(--muted);margin-top:6px;">SolarOS will automatically deploy your encrypted Cloudflare Tunnel container onto your storage pool.</div>` : ''}
        </div>
      ` : ''}
      ${p.remote_mode !== 'keep' ? `
      <div class="wiz-grid" style="margin-top:10px;">
        <button type="button" class="wiz-choice ${p.remote_mode==='lan-only'?'selected':''}" data-rem="lan-only">
          <div class="wiz-choice-head"><span>Home Network Only</span><span class="badge ok">Safest</span></div>
          <div class="wiz-choice-desc">Only reachable on your home Wi-Fi or Tailscale VPN.</div>
        </button>
        <button type="button" class="wiz-choice ${p.remote_mode==='cloudflare'?'selected':''}" data-rem="cloudflare">
          <div class="wiz-choice-head"><span>My Own Domain (Cloudflare)</span><span class="badge info">Free</span></div>
          <div class="wiz-choice-desc">Give your media &amp; photos clean URLs like <code>watch.yourdomain.com</code> automatically.</div>
        </button>
      </div>
      ${p.remote_mode === 'cloudflare' ? `
        <div class="card" style="margin-top:12px;">
          <div style="font-size:12px;color:var(--muted);margin-bottom:10px;">Create a Custom Token at <a href="https://dash.cloudflare.com/profile/api-tokens" target="_blank" style="color:#60a5fa;">Cloudflare API Tokens &nearr;</a> with <strong>Account → Cloudflare Tunnel: Edit</strong> + <strong>Zone → Zone: Read</strong> + <strong>Zone → DNS: Edit</strong>.</div>
          <div class="field"><label>Your Domain</label><input id="wCfDomain" type="text" value="${p.cf_domain}" placeholder="myhome.com" /></div>
          <div class="field"><label>Cloudflare API Token</label><input id="wCfToken" type="password" value="${p.cf_api_token}" placeholder="Paste your Cloudflare API token" /></div>
        </div>
      ` : ''}
      ` : ''}
    `;
    const chRem = document.getElementById('wChangeRem');
    if (chRem) chRem.onclick = () => { p.remote_mode = 'cloudflare'; renderWizard(); };
    const kpRem = document.getElementById('wKeepRem');
    if (kpRem) kpRem.onclick = () => { p.remote_mode = 'keep'; renderWizard(); };
    body.querySelectorAll('[data-rem]').forEach(btn => btn.onclick = () => { p.remote_mode = btn.dataset.rem; renderWizard(); });
    foot.innerHTML = `<button class="btn ghost" id="wBack">&larr; Back</button><button class="btn" id="wNext">Review &amp; Build &rarr;</button>`;
    document.getElementById('wBack').onclick = () => { wiz.step = 3; renderWizard(); };
    document.getElementById('wNext').onclick = () => {
      if (document.getElementById('wCfDomain')) p.cf_domain = document.getElementById('wCfDomain').value.trim();
      if (document.getElementById('wCfToken')) p.cf_api_token = document.getElementById('wCfToken').value.trim();
      wiz.step = 5; renderWizard();
    };
    return;
  }

  // Step 5: Review & Live Orchestration Runner
  const vpnReview = p.vpn_mode === 'keep' && d.vpn_summary
    ? `Keep armed: ${d.vpn_summary.provider_name || 'VPN'} (${d.vpn_summary.endpoint})`
    : (p.vpn_mode === 'skip' ? 'Skipped for now' : p.vpn_provider + ' (' + p.vpn_mode + ')');
  const remReview = p.remote_mode === 'keep' && d.cloudflare_domain
    ? `Keep connected: ${d.cloudflare_domain} (Cloudflare Tunnel)`
    : (p.remote_mode === 'cloudflare' && p.cf_domain ? 'Cloudflare Tunnel (' + p.cf_domain + ')' : 'Home Network Only');
  body.innerHTML = `
    <h2 class="wiz-title">Ready to build <span>${p.server_name}</span></h2>
    <div class="wiz-sub">Click <strong>Build My Server</strong> and SolarOS will configure everything below automatically.</div>
    <div id="wizRunWrap" style="margin-top:10px;">
      <div class="card">
        <div style="font-size:13px;line-height:1.8;">
          <div><strong>Server:</strong> ${p.server_name} (${p.timezone})</div>
          <div><strong>Storage:</strong> ${p.create_pool ? `Create ${p.pool_topology} pool '${p.pool_name}' on ${p.pool_disks.length} drive(s)` : ((d.pools||[]).length ? `Use existing pool '${d.pools[0].name}'` : 'Skip for now (no extra drives yet)')}</div>
          <div><strong>Features:</strong> ${p.bundles.length ? p.bundles.join(', ') : 'None selected'}</div>
          <div><strong>VPN Kill-Switch:</strong> ${vpnReview}</div>
          <div><strong>Remote Access:</strong> ${remReview}</div>
        </div>
      </div>
    </div>
  `;
  foot.innerHTML = `<button class="btn ghost" id="wBack">&larr; Back</button><button class="btn" id="wBuildBtn" style="background:var(--solar);color:#090c11;">Build My Server</button>`;
  document.getElementById('wBack').onclick = () => { wiz.step = 4; renderWizard(); };
  document.getElementById('wBuildBtn').onclick = runGuidedWizard;
}

async function runGuidedWizard() {
  const btn = document.getElementById('wBuildBtn');
  btn.disabled = true; btn.textContent = 'Building...';
  await fetch('/api/v1/wizard/run', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify(wiz.plan) });
  const renderProgress = async () => {
    const res = await (await fetch('/api/v1/wizard/progress')).json();
    const run = res.run;
    if (!run) return;
    document.getElementById('wizRunWrap').innerHTML = (run.steps || []).map(s => {
      const cls = s.status === 'done' ? 'ok' : (s.status === 'error' ? 'err' : (s.status === 'running' ? 'info' : 'warn'));
      return `<div class="wiz-run-row"><div><strong>${s.title}</strong><div style="font-size:12px;color:var(--muted);margin-top:2px;">${s.message || 'Waiting...'}</div></div><span class="badge ${cls}">${s.status}</span></div>`;
    }).join('');
    if (run.complete) {
      if (wiz.pollTimer) { clearInterval(wiz.pollTimer); wiz.pollTimer = null; }
      const statusTxt = run.has_error
        ? `<span style="color:#fbbf24;font-weight:600;">Finished with a warning — review details above</span>`
        : `<span style="color:#4ade80;font-weight:600;">Setup complete!</span>`;
      document.getElementById('wizFoot').innerHTML = `${statusTxt}<div style="display:flex;gap:8px;">${run.has_error?'<button class="btn ghost" id="wRetryBtn">&larr; Back</button>':''}<button class="btn" id="wDoneBtn">Open SolarOS Dashboard</button></div>`;
      const rb = document.getElementById('wRetryBtn');
      if (rb) rb.onclick = () => { wiz.step = 3; renderWizard(); };
      document.getElementById('wDoneBtn').onclick = closeGuidedWizard;
    }
  };
  await renderProgress();
  wiz.pollTimer = setInterval(renderProgress, 1000);
}

checkAuth();
setInterval(refreshAll, 15000);
