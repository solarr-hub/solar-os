const state = {
  view: 'summary',
  category: 'all',
  metrics: null,
  nodes: [],
  truenas: { connected: false, disks: [], pools: [], shares: [], apps: [], instances: [], alerts: [] },
  catalog: { apps: [], games: [], vms: [] },
  tasks: []
};

const CIRC = 2 * Math.PI * 25;

function setRing(id, pct) {
  const el = document.getElementById(id);
  if (!el) return;
  const clamped = Math.max(0, Math.min(100, pct || 0));
  el.style.strokeDashoffset = (CIRC * (1 - clamped / 100)).toFixed(2);
}

function fmtBytes(b) {
  if (!b) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let i = 0, v = b;
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
  return `${v.toFixed(v >= 100 ? 0 : 1)} ${units[i]}`;
}

function fmtUptime(sec) {
  if (!sec) return '--';
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  return d > 0 ? `${d}d ${h}h ${m}m` : `${h}h ${m}m`;
}

function switchView(viewName, crumbTitle) {
  state.view = viewName;
  document.querySelectorAll('.nav-item').forEach(b => b.classList.toggle('active', b.dataset.view === viewName));
  document.querySelectorAll('.view').forEach(v => v.classList.toggle('active', v.id === 'view-' + viewName));
  const label = crumbTitle || viewName.charAt(0).toUpperCase() + viewName.slice(1);
  document.getElementById('breadcrumb').innerHTML = `Datacenter / <strong>${label}</strong>`;
}

function openModal(id) { document.getElementById(id).classList.add('open'); }
function closeModals() { document.querySelectorAll('.modal-backdrop').forEach(m => m.classList.remove('open')); }

document.querySelectorAll('.nav-item').forEach(b => b.addEventListener('click', () => switchView(b.dataset.view)));
document.querySelectorAll('[data-jump]').forEach(b => b.addEventListener('click', () => switchView(b.dataset.jump)));
document.querySelectorAll('[data-close]').forEach(b => b.addEventListener('click', closeModals));
document.querySelectorAll('.modal-backdrop').forEach(m => m.addEventListener('click', e => { if (e.target === m) closeModals(); }));
document.addEventListener('keydown', e => {
  if (e.key === 'Escape') closeModals();
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); document.getElementById('globalSearch').focus(); }
});

document.getElementById('taskbarToggle').addEventListener('click', () => {
  const tb = document.getElementById('taskbar');
  tb.classList.toggle('open');
  document.getElementById('taskChevron').innerHTML = tb.classList.contains('open') ? '&#9660; Collapse' : '&#9650; Expand';
});

function renderAreaChart(svgId, seriesList, maxY, ySuffix) {
  const svg = document.getElementById(svgId);
  if (!svg) return;
  const W = 500, H = 150, padL = 34, padR = 6, padT = 10, padB = 18;
  const plotW = W - padL - padR, plotH = H - padT - padB;
  const grid = [0, 0.5, 1].map(f => {
    const y = padT + plotH * (1 - f);
    const val = Math.round(maxY * f);
    return `<line class="grid-line" x1="${padL}" y1="${y}" x2="${W-padR}" y2="${y}"/><text class="axis-label" x="2" y="${y+3}">${val}${ySuffix}</text>`;
  }).join('');

  const paths = seriesList.map(s => {
    const pts = s.values || [];
    if (pts.length < 2) return '';
    const step = plotW / Math.max(1, pts.length - 1);
    const coords = pts.map((v, i) => {
      const x = padL + i * step;
      const y = padT + plotH * (1 - Math.min(1, Math.max(0, v / (maxY || 1))));
      return [x.toFixed(1), y.toFixed(1)];
    });
    const line = coords.map((c, i) => (i === 0 ? `M${c[0]},${c[1]}` : `L${c[0]},${c[1]}`)).join(' ');
    const area = `${line} L${coords[coords.length-1][0]},${padT+plotH} L${coords[0][0]},${padT+plotH} Z`;
    return `<path d="${area}" fill="${s.fill}"/><path d="${line}" fill="none" stroke="${s.stroke}" stroke-width="1.8"/>`;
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
  document.getElementById('subCpu').textContent = `${m.cpu_cores} logical cores · ${m.os}/${m.arch}`;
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
    return `<tr><td><strong>${n.hostname}</strong></td><td>${n.role}</td><td>${n.hardware.cpu_cores}c · ${mem} · ${n.hardware.os}</td><td><span class="badge ${n.status}">${n.status}</span></td></tr>`;
  }).join('');

  const tn = state.truenas;
  let treeHTML = `<div class="tree-row selected" onclick="switchView('summary','Datacenter')"><span class="dot ok"></span><span>Datacenter</span><span class="tree-metric">${nodes.length}</span></div><div class="tree-children">`;
  for (const n of nodes) {
    const dotCls = n.status === 'online' ? 'ok' : (n.status === 'sleeping' ? 'warn' : 'err');
    const cpuLabel = n.id === 'hub-local' && state.metrics ? state.metrics.current.cpu_pct.toFixed(0) + '%' : '';
    treeHTML += `<div class="tree-row" onclick="switchView('summary','${n.hostname}')"><span class="dot ${dotCls}"></span><span>${n.hostname}</span><span class="tree-metric">${cpuLabel}</span></div>`;
  }
  if (tn.connected) {
    const tnHost = tn.system ? tn.system.hostname : tn.host;
    treeHTML += `<div class="tree-row" onclick="switchView('storage','${tnHost}')"><span class="dot ok"></span><span>${tnHost} (TrueNAS)</span></div><div class="tree-children">`;
    for (const p of (tn.pools || [])) {
      treeHTML += `<div class="tree-row" onclick="switchView('storage','Pool: ${p.name}')"><span class="dot ${p.healthy ? 'ok' : 'err'}"></span><span>${p.name}</span><span class="tree-metric">${fmtBytes(p.size)}</span></div>`;
    }
    for (const a of (tn.apps || [])) {
      treeHTML += `<div class="tree-row" onclick="switchView('apps','App: ${a.name}')"><span class="dot ${a.state === 'RUNNING' ? 'ok' : 'dim'}"></span><span>${a.name}</span></div>`;
    }
    for (const v of (tn.instances || [])) {
      treeHTML += `<div class="tree-row" onclick="switchView('vms','VM: ${v.name}')"><span class="dot ${v.status === 'RUNNING' ? 'ok' : 'dim'}"></span><span>${v.name}</span></div>`;
    }
    treeHTML += `</div>`;
  }
  treeHTML += `</div>`;
  document.getElementById('clusterTree').innerHTML = treeHTML;
}

function renderTrueNASViews() {
  const tn = state.truenas;
  const dot = document.getElementById('tnDot');
  const lbl = document.getElementById('tnPillLabel');
  const banner = document.getElementById('tnBanner');

  document.getElementById('navPoolsCount').textContent = (tn.pools || []).length;
  document.getElementById('navSharesCount').textContent = (tn.shares || []).length;
  document.getElementById('navAppsCount').textContent = (tn.apps || []).length;
  document.getElementById('navVMsCount').textContent = (tn.instances || []).length;

  if (tn.connected) {
    dot.className = 'dot ok';
    lbl.textContent = tn.system ? tn.system.hostname : 'TrueNAS Connected';
    banner.style.display = 'none';
    const total = (tn.pools || []).reduce((a, p) => a + (p.size || 0), 0);
    const alloc = (tn.pools || []).reduce((a, p) => a + (p.allocated || 0), 0);
    const pct = total > 0 ? (alloc / total) * 100 : 0;
    setRing('ringPool', pct);
    document.getElementById('valPool').textContent = total > 0 ? pct.toFixed(1) + '%' : '0 Pools';
    document.getElementById('subPool').textContent = total > 0 ? `${fmtBytes(alloc)} / ${fmtBytes(total)}` : 'No pools yet';
  } else {
    dot.className = 'dot dim';
    lbl.textContent = 'Connect TrueNAS';
    banner.style.display = 'flex';
    setRing('ringPool', 0);
    document.getElementById('valPool').textContent = '--';
    document.getElementById('subPool').textContent = 'Not connected';
  }

  // Summary Workloads Card
  if (!tn.connected) {
    document.getElementById('workloadsSummary').innerHTML = `<div style="color:var(--muted);font-size:12.5px;padding:12px 0;">Connect your TrueNAS SCALE server to view and control running Docker apps and Incus VMs here.</div>`;
  } else {
    const rows = [
      ...(tn.apps || []).map(a => `<tr><td><strong>${a.name}</strong></td><td>App</td><td><span class="badge ${a.state.toLowerCase()}">${a.state}</span></td><td style="text-align:right"><button class="btn ghost sm" onclick="tnAppAct('${a.name}','${a.state==='RUNNING'?'stop':'start'}')">${a.state==='RUNNING'?'Stop':'Start'}</button></td></tr>`),
      ...(tn.instances || []).map(v => `<tr><td><strong>${v.name}</strong></td><td>${v.type}</td><td><span class="badge ${v.status.toLowerCase()}">${v.status}</span></td><td style="text-align:right"><button class="btn ghost sm" onclick="tnVmAct('${v.id}','${v.status==='RUNNING'?'stop':'start'}')">${v.status==='RUNNING'?'Stop':'Start'}</button></td></tr>`)
    ];
    document.getElementById('workloadsSummary').innerHTML = rows.length
      ? `<table><thead><tr><th>Name</th><th>Type</th><th>State</th><th></th></tr></thead><tbody>${rows.join('')}</tbody></table>`
      : `<div style="color:var(--muted);font-size:12.5px;">No apps or VMs deployed on TrueNAS yet.</div>`;
  }

  // Storage View
  if (!tn.connected) {
    document.getElementById('storageContent').innerHTML = `<div class="empty"><h3>TrueNAS SCALE Not Connected</h3><p>Link your TrueNAS SCALE server to inspect physical drive bays, SMART temperatures, SAS sector formats, and ZFS pools.</p><button class="btn" onclick="openModal('modalTrueNAS')">Connect TrueNAS SCALE</button></div>`;
  } else {
    const poolsHTML = (tn.pools || []).map(p => {
      const pct = p.size ? ((p.allocated / p.size) * 100).toFixed(1) : 0;
      return `<div class="card" style="margin-bottom:12px;"><div class="card-head"><div class="card-title">${p.name}</div><span class="badge ${p.healthy?'ok':'err'}">${p.status}</span></div><div style="display:flex;justify-content:space-between;color:var(--muted);font-size:12px;margin-bottom:6px;"><span>${fmtBytes(p.allocated)} used</span><span>${fmtBytes(p.free)} free of ${fmtBytes(p.size)}</span></div><div class="bar-track"><div class="bar-fill" style="width:${pct}%"></div></div></div>`;
    }).join('');
    const disksHTML = `<div class="card"><div class="card-head"><div class="card-title">Drive Bays (${(tn.disks||[]).length})</div></div><div class="drive-grid">${(tn.disks||[]).map(d => {
      const sasWarn = (d.sectorsize === 520 || d.sectorsize === 528) ? `<span class="badge warn">520B SAS</span>` : `<span class="badge info">${d.type || 'DISK'}</span>`;
      return `<div class="drive-bay"><div style="display:flex;justify-content:space-between;align-items:center;"><strong>/dev/${d.name}</strong>${sasWarn}</div><div style="color:var(--muted);font-size:12px;">${d.model || 'Disk'}</div><div style="display:flex;justify-content:space-between;font-size:11.5px;color:var(--dim);"><span>${fmtBytes(d.size)}</span><span>${d.pool ? 'Pool: ' + d.pool : 'Available'}</span></div></div>`;
    }).join('')}</div></div>`;
    document.getElementById('storageContent').innerHTML = poolsHTML + disksHTML;
  }

  // Folders View
  if (!tn.connected) {
    document.getElementById('foldersContent').innerHTML = `<div class="empty"><h3>TrueNAS SCALE Not Connected</h3><p>Connect TrueNAS SCALE to browse and create SMB, NFS, and macOS Time Machine shared folders.</p><button class="btn" onclick="openModal('modalTrueNAS')">Connect TrueNAS SCALE</button></div>`;
  } else {
    document.getElementById('foldersContent').innerHTML = `<div class="card"><table><thead><tr><th>Folder</th><th>Path</th><th>Access</th><th>Time Machine</th><th>Status</th></tr></thead><tbody>${
      (tn.shares || []).map(s => `<tr><td><strong>${s.name}</strong></td><td style="font-family:monospace;color:var(--muted)">${s.path}</td><td>${s.guestok ? 'Public' : 'Private'}</td><td>${s.timemachine ? 'Enabled' : 'Off'}</td><td><span class="badge ${s.enabled?'ok':'offline'}">${s.enabled?'Active':'Disabled'}</span></td></tr>`).join('') || '<tr><td colspan="5" style="color:var(--muted)">No SMB shares configured yet.</td></tr>'
    }</tbody></table></div>`;
  }

  // Installed Apps on TrueNAS
  document.getElementById('installedAppsWrap').innerHTML = tn.connected && (tn.apps || []).length
    ? `<div class="card"><div class="card-head"><div class="card-title">Installed on TrueNAS (${tn.apps.length})</div></div><table><thead><tr><th>Application</th><th>Version</th><th>Status</th><th></th></tr></thead><tbody>${
        tn.apps.map(a => `<tr><td><strong>${a.name}</strong></td><td>${a.human_version || '--'}</td><td><span class="badge ${a.state.toLowerCase()}">${a.state}</span></td><td style="text-align:right"><button class="btn ghost sm" onclick="tnAppAct('${a.name}','${a.state==='RUNNING'?'stop':'start'}')">${a.state==='RUNNING'?'Stop':'Start'}</button></td></tr>`).join('')
      }</tbody></table></div>`
    : '';

  // Live VMs on TrueNAS
  document.getElementById('liveVmsWrap').innerHTML = tn.connected && (tn.instances || []).length
    ? `<div class="card"><div class="card-head"><div class="card-title">Active Instances on TrueNAS (${tn.instances.length})</div></div><table><thead><tr><th>Name</th><th>Type</th><th>vCPU</th><th>Memory</th><th>Status</th><th></th></tr></thead><tbody>${
        tn.instances.map(v => `<tr><td><strong>${v.name}</strong></td><td>${v.type}</td><td>${v.cpu || '--'}</td><td>${fmtBytes(v.memory)}</td><td><span class="badge ${v.status.toLowerCase()}">${v.status}</span></td><td style="text-align:right"><button class="btn ghost sm" onclick="tnVmAct('${v.id}','${v.status==='RUNNING'?'stop':'start'}')">${v.status==='RUNNING'?'Stop':'Start'}</button></td></tr>`).join('')
      }</tbody></table></div>`
    : '';

  // Health View
  if (!tn.connected) {
    document.getElementById('healthContent').innerHTML = `<div class="empty"><h3>Host Telemetry Active · TrueNAS Alerts Not Linked</h3><p>Connect your TrueNAS SCALE node to stream live ZFS scrub, SMART, UPS, and hardware alerts alongside SolarOS diagnostics.</p><button class="btn" onclick="openModal('modalTrueNAS')">Connect TrueNAS SCALE</button></div>`;
  } else {
    const alerts = tn.alerts || [];
    document.getElementById('healthContent').innerHTML = `<div class="card"><div class="card-head"><div class="card-title">TrueNAS System Alerts (${alerts.length})</div></div>${
      alerts.length ? alerts.map(a => `<div style="padding:9px 0;border-bottom:1px solid var(--border);display:flex;gap:10px;align-items:center;"><span class="badge ${a.level==='CRITICAL'?'err':(a.level==='WARNING'?'warn':'info')}">${a.level}</span><span>${a.formatted}</span></div>`).join('')
      : '<div style="color:#4ade80;font-size:13px;">All TrueNAS checks healthy — zero active alerts.</div>'
    }</div>`;
  }
}

function renderCatalog() {
  const apps = state.catalog.apps || [];
  const cats = ['all', ...new Set(apps.map(a => a.category))];
  document.getElementById('appFilterBar').innerHTML = cats.map(c =>
    `<button class="chip ${state.category===c?'active':''}" onclick="setCategory('${c}')">${c.charAt(0).toUpperCase()+c.slice(1)}</button>`
  ).join('');

  const q = (document.getElementById('globalSearch').value || '').toLowerCase();
  const filtered = apps.filter(a => (state.category === 'all' || a.category === state.category) && (!q || a.name.toLowerCase().includes(q) || a.description.toLowerCase().includes(q)));
  document.getElementById('appCatalogGrid').innerHTML = filtered.map(a =>
    `<div class="app-tile"><div class="app-head"><div class="app-name">${a.name}</div><span class="badge info">${a.category}</span></div>` +
    `<div class="app-desc">${a.description}</div>` +
    `<div class="app-foot"><span style="font-size:11.5px;color:var(--dim)">${a.preferred_node_role || 'storage-hub'}${a.port ? ' · :' + a.port : ''}</span><span style="font-size:11.5px;color:#60a5fa">${a.default_subdomain ? a.default_subdomain + '.domain' : 'LAN'}</span></div></div>`
  ).join('');

  document.getElementById('gamesCatalogGrid').innerHTML = (state.catalog.games || []).map(g =>
    `<div class="app-tile"><div class="app-head"><div class="app-name">${g.name}</div><span class="badge ok">${g.protocol.toUpperCase()} ${g.default_port}</span></div>` +
    `<div class="app-desc">${g.description}</div>` +
    `<div class="app-foot"><span style="font-size:11.5px;color:var(--dim)">${(g.recommended_ram_mb/1024).toFixed(0)} GB RAM rec</span><span style="font-size:11.5px;color:var(--muted)">Mods: ${g.mod_source || 'none'}</span></div></div>`
  ).join('');

  document.getElementById('vmTemplatesGrid').innerHTML = (state.catalog.vms || []).map(v =>
    `<div class="app-tile"><div class="app-head"><div class="app-name">${v.name}</div><span class="badge info">${v.category}</span></div>` +
    `<div class="app-desc">${v.description}</div>` +
    `<div class="app-foot"><span style="font-size:11.5px;color:var(--dim)">${v.default_cpus} vCPU · ${(v.default_ram_mb/1024).toFixed(0)} GB · ${v.default_disk_gb} GB</span>${v.require_tpm ? '<span class="badge info">TPM 2.0</span>' : ''}</div></div>`
  ).join('');
}

function renderTasks() {
  const list = state.tasks || [];
  document.getElementById('taskSummary').textContent = list.length ? `${list[0].action} (${list[0].status.toUpperCase()})` : 'Idle';
  document.getElementById('tasksTableBody').innerHTML = list.map(t =>
    `<tr><td style="color:var(--dim)">${new Date(t.started_at).toLocaleTimeString()}</td><td>${t.node}</td><td>${t.action}</td><td><span class="badge ${t.status}">${t.status}</span></td><td style="color:var(--muted)">${t.output || '--'}</td></tr>`
  ).join('');
}

window.setCategory = c => { state.category = c; renderCatalog(); };
window.tnAppAct = async (name, action) => {
  await fetch(`/api/v1/truenas/apps/${encodeURIComponent(name)}/${action}`, { method: 'POST' });
  await refreshAll();
};
window.tnVmAct = async (id, action) => {
  await fetch(`/api/v1/truenas/vms/${encodeURIComponent(id)}/${action}`, { method: 'POST' });
  await refreshAll();
};

async function pollMetrics() {
  try {
    state.metrics = await (await fetch('/api/v1/system/metrics')).json();
    renderMetrics();
  } catch (_) {}
}

async function refreshAll() {
  const [nodesRes, tnRes, catRes, tasksRes] = await Promise.all([
    fetch('/api/v1/cluster/nodes').then(r => r.json()),
    fetch('/api/v1/truenas/snapshot').then(r => r.json()),
    fetch('/api/v1/catalog').then(r => r.json()),
    fetch('/api/v1/tasks').then(r => r.json())
  ]);
  state.nodes = nodesRes.nodes || [];
  state.truenas = tnRes || state.truenas;
  state.catalog = catRes || state.catalog;
  state.tasks = tasksRes.tasks || [];
  renderClusterAndTree();
  renderTrueNASViews();
  renderCatalog();
  renderTasks();
}

// Modal Triggers
['truenasPill', 'summaryConnectBtn', 'bannerConnectBtn'].forEach(id => {
  const el = document.getElementById(id);
  if (el) el.addEventListener('click', () => openModal('modalTrueNAS'));
});
['openJoinBtn', 'tableAddNodeBtn'].forEach(id => {
  const el = document.getElementById(id);
  if (el) el.addEventListener('click', async () => {
    openModal('modalJoin');
    const tok = await (await fetch('/api/v1/cluster/tokens', { method: 'POST' })).json();
    document.getElementById('joinCmdBox').textContent = `solar-agent --hub ${location.origin} --token ${tok.token} --role ai-compute`;
    refreshAll();
  });
});
document.getElementById('copyJoinBtn').addEventListener('click', () => {
  navigator.clipboard.writeText(document.getElementById('joinCmdBox').textContent);
});
document.getElementById('tnSubmitBtn').addEventListener('click', async () => {
  const errEl = document.getElementById('tnError');
  errEl.style.display = 'none';
  const res = await fetch('/api/v1/truenas/connect', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      host: document.getElementById('tnHostInput').value,
      api_key: document.getElementById('tnKeyInput').value,
      insecure_skip_verify: document.getElementById('tnInsecure').checked
    })
  });
  const data = await res.json();
  if (!res.ok) {
    errEl.textContent = data.error || 'Connection failed';
    errEl.style.display = 'block';
    return;
  }
  closeModals();
  refreshAll();
});

document.getElementById('newShareBtn').addEventListener('click', () => openModal('modalShare'));
document.getElementById('shSubmitBtn').addEventListener('click', async () => {
  const errEl = document.getElementById('shErr');
  errEl.style.display = 'none';
  const res = await fetch('/api/v1/truenas/shares', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      name: document.getElementById('shName').value,
      path: document.getElementById('shPath').value,
      guest_ok: document.getElementById('shGuest').checked,
      time_machine: document.getElementById('shTM').checked
    })
  });
  const data = await res.json();
  if (!res.ok) { errEl.textContent = data.error; errEl.style.display = 'block'; return; }
  closeModals();
  refreshAll();
});

document.getElementById('openModBrowserBtn').addEventListener('click', () => { openModal('modalMods'); searchMods(); });
document.getElementById('modGoBtn').addEventListener('click', searchMods);
async function searchMods() {
  const q = document.getElementById('modSearchInput').value;
  const loader = document.getElementById('modLoader').value;
  const list = document.getElementById('modList');
  list.innerHTML = '<div style="color:var(--muted);padding:12px;">Searching Modrinth...</div>';
  const res = await (await fetch(`/api/v1/arcade/mods/search?loader=${encodeURIComponent(loader)}&version=1.21.4&q=${encodeURIComponent(q)}`)).json();
  list.innerHTML = (res.hits || []).map(m =>
    `<div style="padding:10px;border-bottom:1px solid var(--border);display:flex;justify-content:space-between;gap:12px;"><div><strong>${m.title}</strong><div style="color:var(--muted);font-size:12px;margin-top:2px;">${m.description}</div></div><span class="badge ok" style="height:fit-content;">${(m.downloads/1e6).toFixed(1)}M</span></div>`
  ).join('') || `<div style="color:var(--muted);padding:12px;">${res.error || 'No results.'}</div>`;
}

document.getElementById('openIsoModalBtn').addEventListener('click', () => openModal('modalVM'));
document.getElementById('vmDetectBtn').addEventListener('click', async () => {
  const iso = document.getElementById('vmIsoInput').value;
  const res = await (await fetch('/api/v1/vms/detect-iso', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ iso }) })).json();
  const out = document.getElementById('vmDetectOut');
  out.style.display = 'block';
  out.textContent = JSON.stringify(res, null, 2);
});

document.getElementById('openSeedModalBtn').addEventListener('click', () => openModal('modalSeed'));
document.getElementById('seedExportBtn').addEventListener('click', async () => {
  const pass = document.getElementById('seedPassInput').value;
  const res = await (await fetch('/api/v1/seed/export', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ passphrase: pass }) })).json();
  closeModals();
  const box = document.getElementById('seedOutputBox');
  box.style.display = 'block';
  box.textContent = res.recovery_kit ? `${res.recovery_kit}\nEncrypted payload: ${res.encrypted_bytes} bytes` : (res.error || 'Failed');
  refreshAll();
});

document.getElementById('openComposeBtn').addEventListener('click', () => openModal('modalCompose'));
document.getElementById('cmpWrapBtn').addEventListener('click', async () => {
  const res = await (await fetch('/api/v1/catalog/wrap-compose', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ stack_id: document.getElementById('cmpId').value || 'custom', yaml: document.getElementById('cmpYaml').value })
  })).json();
  const out = document.getElementById('cmpOut');
  out.style.display = 'block';
  out.textContent = res.normalized_yaml || res.error;
});

document.getElementById('refreshAllBtn').addEventListener('click', refreshAll);
document.getElementById('storageRefreshBtn').addEventListener('click', refreshAll);
document.getElementById('runHealthBtn').addEventListener('click', refreshAll);
document.getElementById('globalSearch').addEventListener('input', renderCatalog);

pollMetrics();
refreshAll();
setInterval(pollMetrics, 2000);
setInterval(refreshAll, 15000);
