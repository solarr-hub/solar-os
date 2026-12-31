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
  document.querySelectorAll('.nav-item').forEach(b => b.classList.toggle('active', b.dataset.view === viewName));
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
}

document.getElementById('brandHomeBtn').addEventListener('click', () => switchView('summary'));
document.getElementById('openActivityBtn').addEventListener('click', () => document.getElementById('activityDrawer').classList.add('open'));
document.getElementById('liveJobBar').addEventListener('click', () => document.getElementById('activityDrawer').classList.add('open'));
document.getElementById('closeActivityBtn').addEventListener('click', () => document.getElementById('activityDrawer').classList.remove('open'));
document.getElementById('activityDrawer').addEventListener('click', e => { if (e.target.id === 'activityDrawer') e.target.classList.remove('open'); });
document.querySelectorAll('.nav-item').forEach(b => b.addEventListener('click', () => switchView(b.dataset.view)));
document.querySelectorAll('[data-jump]').forEach(b => b.addEventListener('click', () => switchView(b.dataset.jump)));
document.querySelectorAll('[data-close]').forEach(b => b.addEventListener('click', closeModals));
document.querySelectorAll('.modal-backdrop').forEach(m => m.addEventListener('click', e => { if (e.target === m) closeModals(); }));
document.addEventListener('keydown', e => {
  if (e.key === 'Escape') closeModals();
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); document.getElementById('globalSearch').focus(); }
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
  let tree = `<div class="tree-row selected" onclick="switchView('summary','Datacenter')"><span class="dot ok"></span><span>Datacenter</span><span class="tree-metric">${nodes.length}</span></div><div class="tree-children">`;
  for (const n of nodes) {
    const dCls = n.status === 'online' ? 'ok' : (n.status === 'sleeping' ? 'warn' : 'err');
    const cpu = n.id === 'hub-local' && state.metrics ? state.metrics.current.cpu_pct.toFixed(0) + '%' : '';
    tree += `<div class="tree-row" onclick="switchView('summary','${n.hostname}')"><span class="dot ${dCls}"></span><span>${n.hostname}</span><span class="tree-metric">${cpu}</span></div>`;
  }
  if (tn.connected) {
    const h = tn.system ? tn.system.hostname : tn.host;
    tree += `<div class="tree-row" onclick="switchView('storage','${h}')"><span class="dot ok"></span><span>${h}</span><span class="tree-metric">NAS</span></div><div class="tree-children">`;
    for (const p of (tn.pools || [])) tree += `<div class="tree-row" onclick="switchView('storage','Pool: ${p.name}')"><span class="dot ${p.healthy?'ok':'err'}"></span><span>${p.name}</span><span class="tree-metric">${fmtBytes(p.size)}</span></div>`;
    for (const a of (tn.apps || [])) tree += `<div class="tree-row" onclick="switchView('apps','${a.name}')"><span class="dot ${a.state==='RUNNING'?'ok':'dim'}"></span><span>${a.name}</span></div>`;
    for (const v of (tn.instances || [])) tree += `<div class="tree-row" onclick="switchView('vms','${v.name}')"><span class="dot ${v.status==='RUNNING'?'ok':'dim'}"></span><span>${v.name}</span></div>`;
    tree += `</div>`;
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
    document.getElementById('tnPillLabel').textContent = (state.auth && state.auth.server_name) || (tn.system ? tn.system.hostname : 'Storage Online');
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

  // Storage
  if (!tn.connected) {
    document.getElementById('storageContent').innerHTML = `<div class="empty"><h3>TrueNAS SCALE Not Connected</h3><p>Connect TrueNAS SCALE to view drive bays, create ZFS pools, initialize SolarOS datasets, and run scrubs.</p><button class="btn" onclick="openModal('modalTrueNAS')">Connect TrueNAS</button></div>`;
  } else {
    const poolsHTML = (tn.pools || []).map(p => {
      const pct = p.size ? ((p.allocated / p.size) * 100).toFixed(1) : 0;
      return `<div class="card" style="margin-bottom:12px;"><div class="card-head"><div class="card-title">${p.name} <span class="badge ${p.healthy?'ok':'err'}" style="margin-left:6px;">${p.status}</span></div><div style="display:flex;gap:6px;"><button class="btn ghost sm" onclick="initSolarPool('${p.name}')">Init Solar Datasets</button><button class="btn ghost sm" onclick="scrubPool(${p.id})">Scrub</button></div></div><div style="display:flex;justify-content:space-between;color:var(--muted);font-size:12px;margin-bottom:6px;"><span>${fmtBytes(p.allocated)} used</span><span>${fmtBytes(p.free)} free of ${fmtBytes(p.size)}</span></div><div class="bar-track"><div class="bar-fill" style="width:${pct}%"></div></div></div>`;
    }).join('');
    const disksHTML = `<div class="card"><div class="card-head"><div class="card-title">Drive Bays (${(tn.disks||[]).length}) · Unused: ${(tn.unused_disks||[]).length}</div><div style="display:flex;gap:6px;">${tn.docker_pool ? `<span class="badge ok">Docker: ${tn.docker_pool}</span>` : `<span class="badge warn">Docker: No Pool</span>`}${tn.virt_pool ? `<span class="badge ok">Incus: ${tn.virt_pool}</span>` : `<span class="badge warn">Incus: No Pool</span>`}</div></div><div class="drive-grid">${(tn.disks||[]).map(d => {
      const badge = (d.sectorsize === 520 || d.sectorsize === 528) ? `<span class="badge warn">520B SAS</span>` : `<span class="badge info">${d.type||'DISK'}</span>`;
      const temp = d.temperature ? ` · ${d.temperature}°C` : '';
      return `<div class="drive-bay"><div style="display:flex;justify-content:space-between;align-items:center;"><strong>/dev/${d.name}</strong>${badge}</div><div style="color:var(--muted);font-size:12px;">${d.model || 'Disk'}${temp}</div><div style="display:flex;justify-content:space-between;font-size:11.5px;color:var(--dim);"><span>${fmtBytes(d.size)}</span><span>${d.pool ? 'Pool: ' + d.pool : 'Unused'}</span></div></div>`;
    }).join('')}</div></div>`;
    document.getElementById('storageContent').innerHTML = poolsHTML + disksHTML;

    const snaps = tn.snapshots || [];
    document.getElementById('snapshotsContent').innerHTML = `<div class="card"><div class="card-head"><div class="card-title">ZFS Snapshots (${snaps.length})</div><button class="btn ghost sm" onclick="openSnapModal()">+ Snapshot</button></div>${
      snaps.length ? `<table><thead><tr><th>Snapshot</th><th>Dataset</th><th></th></tr></thead><tbody>${snaps.map(s => `<tr><td><strong>${s.snapshot_name}</strong></td><td style="font-family:monospace;color:var(--muted)">${s.dataset}</td><td style="text-align:right;display:flex;gap:6px;justify-content:flex-end;"><button class="btn ghost sm" onclick="rollbackSnap('${s.id}')">Rollback</button><button class="btn danger sm" onclick="deleteSnap('${s.id}')">Delete</button></td></tr>`).join('')}</tbody></table>`
      : '<div style="color:var(--muted);font-size:12.5px;">No user dataset snapshots yet.</div>'
    }</div>`;
  }

  // Folders
  if (!tn.connected) {
    document.getElementById('foldersContent').innerHTML = `<div class="empty"><h3>TrueNAS SCALE Not Connected</h3><p>Connect TrueNAS SCALE to manage SMB, NFS, and macOS Time Machine shares.</p><button class="btn" onclick="openModal('modalTrueNAS')">Connect TrueNAS</button></div>`;
  } else {
    document.getElementById('foldersContent').innerHTML = `<div class="card"><table><thead><tr><th>Folder</th><th>Path</th><th>Access</th><th>Time Machine</th><th></th></tr></thead><tbody>${
      (tn.shares || []).map(s => `<tr><td><strong>${s.name}</strong></td><td style="font-family:monospace;color:var(--muted)">${s.path}</td><td>${s.guestok ? 'Public' : 'Private'}</td><td>${s.timemachine ? 'Enabled' : 'Off'}</td><td style="text-align:right"><button class="btn danger sm" onclick="deleteShare(${s.id})">Delete</button></td></tr>`).join('') || '<tr><td colspan="5" style="color:var(--muted)">No SMB shares configured.</td></tr>'
    }</tbody></table></div>`;
  }

  // Installed Apps
  document.getElementById('installedAppsWrap').innerHTML = tn.connected && (tn.apps || []).length
    ? `<div class="card"><div class="card-head"><div class="card-title">Installed Apps (${tn.apps.length})</div></div><table><thead><tr><th>Application</th><th>Version</th><th>Status</th><th></th></tr></thead><tbody>${
        tn.apps.map(a => `<tr><td><strong>${a.name}</strong></td><td>${a.human_version || '--'}</td><td><span class="badge ${a.state.toLowerCase()}">${a.state}</span></td><td style="text-align:right;display:flex;gap:6px;justify-content:flex-end;"><button class="btn ghost sm" onclick="openAppLogs('${a.name}')">Logs</button><button class="btn ghost sm" onclick="tnAppAct('${a.name}','${a.state==='RUNNING'?'stop':'start'}')">${a.state==='RUNNING'?'Stop':'Start'}</button><button class="btn ghost sm" onclick="tnAppAct('${a.name}','upgrade')">Update</button><button class="btn danger sm" onclick="tnAppAct('${a.name}','delete')">Delete</button></td></tr>`).join('')
      }</tbody></table></div>` : '';

  // Live VMs
  document.getElementById('liveVmsWrap').innerHTML = tn.connected && (tn.instances || []).length
    ? `<div class="card"><div class="card-head"><div class="card-title">Active Instances (${tn.instances.length})</div></div><table><thead><tr><th>Name</th><th>Type</th><th>vCPU</th><th>Memory</th><th>Status</th><th></th></tr></thead><tbody>${
        tn.instances.map(v => `<tr><td><strong>${v.name}</strong></td><td>${v.type}</td><td>${v.cpu || '--'}</td><td>${fmtBytes(v.memory)}</td><td><span class="badge ${v.status.toLowerCase()}">${v.status}</span></td><td style="text-align:right;display:flex;gap:6px;justify-content:flex-end;"><button class="btn ghost sm" onclick="tnVmAct('${v.id}','${v.status==='RUNNING'?'stop':'start'}')">${v.status==='RUNNING'?'Stop':'Start'}</button><button class="btn danger sm" onclick="tnVmAct('${v.id}','delete')">Delete</button></td></tr>`).join('')
      }</tbody></table></div>` : '';

  // Health
  if (!tn.connected) {
    document.getElementById('healthContent').innerHTML = `<div class="card"><div class="card-head"><div class="card-title">TrueNAS Alerts</div></div><div style="color:var(--muted);font-size:12.5px;">Connect TrueNAS SCALE to pull live ZFS, SMART, and UPS alerts. Click <strong>Run Diagnostics</strong> above for host checks.</div></div>`;
  } else {
    const alerts = (tn.alerts || []).filter(a => !a.dismissed);
    const svcs = tn.services || [];
    const svcsHTML = svcs.length ? `<div class="card" style="margin-bottom:12px;"><div class="card-head"><div class="card-title">System Services</div></div><div style="display:flex;gap:10px;flex-wrap:wrap;">${svcs.map(s => `<div style="background:#0e131c;border:1px solid var(--border);border-radius:8px;padding:8px 12px;display:flex;align-items:center;gap:8px;"><span class="dot ${s.state==='RUNNING'?'ok':'dim'}"></span><strong>${s.service.toUpperCase()}</strong><span class="badge ${s.state==='RUNNING'?'ok':'stopped'}">${s.state}</span><button class="btn ghost sm" onclick="tnSvcAct('${s.service}','${s.state==='RUNNING'?'stop':'start'}')">${s.state==='RUNNING'?'Stop':'Start'}</button><button class="btn ghost sm" onclick="tnSvcAct('${s.service}','restart')">Restart</button></div>`).join('')}</div></div>` : '';
    document.getElementById('healthContent').innerHTML = svcsHTML + `<div class="card"><div class="card-head"><div class="card-title">System Alerts (${alerts.length})</div></div>${
      alerts.length ? alerts.map(a => `<div style="padding:8px 0;border-bottom:1px solid var(--border);display:flex;justify-content:space-between;align-items:center;gap:10px;"><div><span class="badge ${a.level==='CRITICAL'?'err':(a.level==='WARNING'?'warn':'info')}" style="margin-right:8px;">${a.level}</span><span>${a.formatted}</span></div><button class="btn ghost sm" onclick="dismissAlert('${a.uuid}')">Dismiss</button></div>`).join('')
      : '<div style="color:#4ade80;font-size:13px;">Zero active system alerts.</div>'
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
  'messer-swipe': '/ui/icons/messer-swipe.svg'
};
const INVERT_DARK_ICONS = new Set(['ollama', 'ollama-openwebui', 'vaultwarden']);

function iconMarkup(slug, label) {
  const key = (slug || '').toLowerCase();
  const src = BUNDLED_ICONS[key];
  if (src) {
    const style = INVERT_DARK_ICONS.has(key) ? ' style="filter:invert(1) brightness(1.15);"' : '';
    return `<img src="${src}" alt="${label || slug}" loading="lazy"${style} />`;
  }
  const ch = ((label || slug || 'A')[0] || 'A').toUpperCase();
  return `<span style="font-weight:800;font-size:15px;color:#fbbf24;">${ch}</span>`;
}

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
          <div style="display:flex;justify-content:space-between;align-items:center;gap:8px;padding-top:10px;border-top:1px solid rgba(255,255,255,0.06);margin-top:auto;">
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
  document.getElementById('appFilterBar').innerHTML = cats.map(c => `<button class="chip ${state.category===c?'active':''}" onclick="setCategory('${c}')">${c.charAt(0).toUpperCase()+c.slice(1)}</button>`).join('');
  const q = (document.getElementById('globalSearch').value || '').toLowerCase();
  const filtered = apps.filter(a => (state.category === 'all' || a.category === state.category) && (!q || a.name.toLowerCase().includes(q) || a.description.toLowerCase().includes(q)));

  document.getElementById('appCatalogGrid').innerHTML = filtered.map(a =>
    `<div class="app-tile"><div class="app-head"><div style="display:flex;align-items:center;gap:10px;"><div class="cat-ico">${iconMarkup(a.id, a.name)}</div><div class="app-name">${a.name}</div></div><span class="badge info">${a.category}</span></div>` +
    `<div class="app-desc">${a.description}</div>` +
    `<div class="app-foot"><span style="font-size:11.5px;color:var(--dim)">${a.port ? ':' + a.port : 'stack'}</span><button class="btn ghost sm" onclick="openDeploy('catalog','${a.id}','${a.name.replace(/'/g,'')}')">Install</button></div></div>`
  ).join('');

  document.getElementById('gamesCatalogGrid').innerHTML = (state.catalog.games || []).map(g =>
    `<div class="app-tile"><div class="app-head"><div class="app-name">${g.name}</div><span class="badge ok">${g.protocol.toUpperCase()} ${g.default_port}</span></div>` +
    `<div class="app-desc">${g.description}</div>` +
    `<div class="app-foot"><span style="font-size:11.5px;color:var(--dim)">${(g.recommended_ram_mb/1024).toFixed(0)} GB rec</span><button class="btn ghost sm" onclick="openDeploy('game','${g.id}','${g.name.replace(/'/g,'')}',${Math.round(g.recommended_ram_mb/1024)},${g.default_port})">Deploy</button></div></div>`
  ).join('');

  document.getElementById('vmTemplatesGrid').innerHTML = (state.catalog.vms || []).map(v =>
    `<div class="app-tile"><div class="app-head"><div class="app-name">${v.name}</div><span class="badge info">${v.category}</span></div>` +
    `<div class="app-desc">${v.description}</div>` +
    `<div class="app-foot"><span style="font-size:11.5px;color:var(--dim)">${v.default_cpus}c · ${(v.default_ram_mb/1024).toFixed(0)} GB</span><button class="btn ghost sm" onclick="prefillVM('${v.id}',${v.default_cpus},${Math.round(v.default_ram_mb/1024)})">Use Template</button></div></div>`
  ).join('');
}

function renderIngressAndBackups() {
  const ing = state.ingress || {};
  if (!ing.cloudflare_connected) {
    document.getElementById('ingressStatusBox').innerHTML = `<div class="empty" style="padding:20px;"><h3>No Tunnel Connected</h3><p>Connect Cloudflare API to automatically provision a managed tunnel and DNS CNAME records.</p><button class="btn sm" onclick="openModal('modalCF')">Connect Cloudflare</button></div>`;
  } else {
    document.getElementById('ingressStatusBox').innerHTML = `<div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;"><strong>${ing.cloudflare.domain}</strong><span class="badge ok">Active</span></div><div style="font-size:12px;color:var(--muted);margin-bottom:12px;">Tunnel: <code>${ing.cloudflare.tunnel_name}</code> (${ing.cloudflare.tunnel_id})</div><button class="btn ghost sm" onclick="deployCloudflared()">Deploy cloudflared to TrueNAS</button>`;
  }
  const routes = ing.routes || [];
  document.getElementById('ingressRoutesBox').innerHTML = routes.length
    ? `<table><thead><tr><th>Hostname</th><th>Target</th><th>Auth</th></tr></thead><tbody>${routes.map(r => `<tr><td><strong>${r.subdomain}.${r.domain}</strong></td><td style="font-family:monospace;color:var(--muted)">${r.target}</td><td><span class="badge info">${r.auth_mode}</span></td></tr>`).join('')}</tbody></table>`
    : `<div style="color:var(--muted);font-size:12.5px;">No exposed routes yet.</div>`;

  const peers = state.peers || [];
  document.getElementById('buddyPeersBox').innerHTML = peers.length
    ? `<table><thead><tr><th>Peer</th><th>Endpoint</th><th>Quota</th><th>Mode</th><th></th></tr></thead><tbody>${peers.map(p => `<tr><td><strong>${p.display_name}</strong></td><td style="font-family:monospace;color:var(--muted)">${p.endpoint}</td><td>${p.quota_given_gb} GB</td><td>${p.bandwidth_mode}</td><td style="text-align:right"><button class="btn danger sm" onclick="deletePeer('${p.id}')">Remove</button></td></tr>`).join('')}</tbody></table>`
    : `<div class="empty" style="padding:20px;"><h3>No Buddy Paired</h3><p>Pair another SolarOS node over WireGuard/Tailscale for AES-256 encrypted offsite backups.</p><button class="btn sm" onclick="openModal('modalBuddy')">+ Pair Buddy</button></div>`;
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
    eyebrow.style.color = '#fca5a5';
    eyebrow.style.background = 'rgba(239,68,68,0.14)';
    eyebrow.style.borderColor = 'rgba(239,68,68,0.32)';
    eyebrow.innerHTML = `<span class="dot err"></span> ${alerts.length} System Alert(s) Need Attention`;
  } else {
    eyebrow.style.color = '#4ade80';
    eyebrow.style.background = 'rgba(34,197,94,0.12)';
    eyebrow.style.borderColor = 'rgba(34,197,94,0.25)';
    eyebrow.innerHTML = `<span class="dot ok"></span> All Systems Healthy`;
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
  if (pools.length > 0) {
    const p0 = pools[0];
    sVal.textContent = `${p0.name} · ${p0.healthy ? 'Healthy' : p0.status}`;
    sSub.textContent = `${fmtBytes(p0.allocated)} used · ${fmtBytes(p0.free)} free`;
  } else if ((tn.unused_disks || []).length > 0) {
    sVal.textContent = `${tn.unused_disks.length} New Drive(s) Ready`;
    sSub.textContent = 'Click Setup Wizard to create pool';
  } else {
    sVal.textContent = 'No Storage Pool Yet';
    sSub.textContent = 'Add data drives to unlock storage';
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
document.getElementById('globalSearch').addEventListener('keydown', e => {
  if (e.key === 'Enter' && e.target.value.trim()) {
    const q = e.target.value.trim();
    switchView('ai');
    document.getElementById('aiQueryInput').value = q;
    document.getElementById('aiSearchBtn').click();
  }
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
document.getElementById('globalSearch').addEventListener('input', renderCatalog);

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
