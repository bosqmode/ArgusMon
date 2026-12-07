"use strict";

// ---------- history buffers (client-side, seeded from /api/history) ----------
const MAX_POINTS = 300;
const hist = { time: [], cpu: [], mem: [], swap: [], netRx: {}, netTx: {}, diskW: {} };
const gpuHist = {}; // gpuIndex -> {util: [], mem: []}
const tempHist = {}; // "chip|sensor" -> [°C]

function trim(a) { if (a.length > MAX_POINTS) a.splice(0, a.length - MAX_POINTS); }

// Escape a value for safe interpolation into HTML (text or quoted attributes).
// All server data (process names, mount points, hwmon labels, iface names,
// GPU names, socket addresses...) must pass through this before innerHTML.
function esc(v) {
  return String(v == null ? "" : v).replace(/[&<>"']/g, c => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

function pushHist(snap) {
  hist.time.push(snap.time);
  hist.cpu.push(snap.cpu.totalPct);
  hist.mem.push(snap.mem.totalMB ? (snap.mem.usedMB / snap.mem.totalMB) * 100 : 0);
  hist.swap.push(snap.mem.swapTotalMB ? (snap.mem.swapUsedMB / snap.mem.swapTotalMB) * 100 : 0);
  (snap.gpus || []).forEach(g => {
    if (!gpuHist[g.index]) gpuHist[g.index] = { util: [], mem: [] };
    gpuHist[g.index].util.push(g.utilPct);
    gpuHist[g.index].mem.push(g.memUtilPct);
  });
  (snap.net || []).forEach(n => {
    (hist.netRx[n.name] = hist.netRx[n.name] || []).push(n.rxPS);
    (hist.netTx[n.name] = hist.netTx[n.name] || []).push(n.txPS);
  });
  (snap.disks || []).forEach(d => {
    (hist.diskW[d.name] = hist.diskW[d.name] || []).push((d.writeMBs || 0) * 1e6);
  });
  (snap.temps || []).forEach(t => {
    const key = t.chip + "|" + t.name;
    (tempHist[key] = tempHist[key] || []).push(t.value);
  });
  trim(hist.time); trim(hist.cpu); trim(hist.mem); trim(hist.swap);
  for (const m in hist.netRx) trim(hist.netRx[m]);
  for (const m in hist.netTx) trim(hist.netTx[m]);
  for (const m in hist.diskW) trim(hist.diskW[m]);
  for (const m in tempHist) trim(tempHist[m]);
  for (const gi in gpuHist) { trim(gpuHist[gi].util); trim(gpuHist[gi].mem); }
}

// ---------- formatters ----------
function fmtBytes(bps) {
  if (bps == null) return "--";
  const u = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0, v = Math.abs(bps);
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return (bps < 0 ? "-" : "") + v.toFixed(v >= 100 ? 0 : 1) + " " + u[i] + "/s";
}
function fmtMB(mb) {
  if (mb == null) return "--";
  if (mb >= 1024) return (mb / 1024).toFixed(2) + " GiB";
  return mb.toFixed(0) + " MiB";
}
// compact used/total pair in a single unit: "0.2/12.0 GiB" or "512/1024 MiB"
function fmtMemPair(usedMB, totalMB) {
  if (usedMB == null || totalMB == null) return "--";
  if (totalMB >= 2048) return (usedMB / 1024).toFixed(1) + "/" + (totalMB / 1024).toFixed(1) + " GiB";
  return usedMB.toFixed(0) + "/" + totalMB.toFixed(0) + " MiB";
}
function fmtUptime(sec) {
  sec = Math.floor(sec);
  const d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60);
  return (d ? d + "d " : "") + h + "h " + m + "m";
}
const $ = id => document.getElementById(id);

// ---------- charts ----------
// Compact y-axis label for byte-rate charts (e.g. 512K, 1.5M, 2G)
function fmtAxisBytes(v) {
  const u = ["", "K", "M", "G", "T"];
  let i = 0;
  while (v >= 1000 && i < u.length - 1) { v /= 1000; i++; }
  return (i === 0 ? v.toFixed(0) : v.toFixed(v < 10 ? 1 : 0)) + u[i];
}

function fmtAxisY(v, unit) {
  if (unit === "B/s") return fmtAxisBytes(v);
  const s = v >= 100 ? v.toFixed(0) : v.toFixed(v >= 10 ? 0 : 1);
  return s + (unit || "");
}

function fmtClock(ts) {
  const d = new Date(ts);
  const p = n => String(n).padStart(2, "0");
  return p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
}

function drawChart(canvas, series, opts) {
  opts = opts || {};
  const dpr = window.devicePixelRatio || 1;
  const w = canvas.clientWidth || canvas.parentElement.clientWidth || 300;
  const h = canvas.clientHeight || parseInt(canvas.getAttribute("height")) || 90;
  if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
    canvas.width = Math.round(w * dpr); canvas.height = Math.round(h * dpr);
  }
  const ctx = canvas.getContext("2d");
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, w, h);

  // reserved bands: top = title label, left = y-axis labels, bottom = timestamps
  const top = opts.label ? 16 : 4;
  const left = opts.unit === "B/s" ? 38 : 30;
  const right = w - 4;
  const bottom = h - 14;

  let maxV = opts.max || 0;
  for (const s of series) for (const v of s.data) if (v > maxV) maxV = v;
  let minV = 0;
  if (opts.autoMin) {
    // zoom into the data range instead of starting at zero (e.g. temperatures)
    minV = Infinity;
    for (const s of series) for (const v of s.data) if (v < minV) minV = v;
    if (!isFinite(minV)) minV = 0;
    minV = Math.max(0, minV - 5);
  }
  if (maxV <= minV) maxV = minV + 1;
  maxV *= 1.05;

  // gridlines + y-axis value labels (5 lines: min..max)
  ctx.font = "9px monospace";
  ctx.textBaseline = "middle";
  for (let i = 0; i <= 4; i++) {
    const y = bottom - ((bottom - top) / 4) * i;
    ctx.strokeStyle = "#232b3d"; ctx.lineWidth = 1;
    ctx.beginPath(); ctx.moveTo(left, y); ctx.lineTo(right, y); ctx.stroke();
    ctx.fillStyle = "#5f6b8c"; ctx.textAlign = "right";
    ctx.fillText(fmtAxisY(minV + (maxV - minV) * i / 4, opts.unit), left - 4, y);
  }
  // axis lines
  ctx.strokeStyle = "#2c3650";
  ctx.beginPath(); ctx.moveTo(left, top); ctx.lineTo(left, bottom); ctx.stroke();

  const n = Math.max(2, ...series.map(s => s.data.length));
  const xAt = i => left + (i / (n - 1)) * (right - left);
  const yAt = v => bottom - ((v - minV) / (maxV - minV)) * (bottom - top);
  for (const s of series) {
    if (!s.data.length) continue;
    ctx.strokeStyle = s.color; ctx.lineWidth = 1.5;
    ctx.setLineDash(s.dash ? [4, 3] : []);
    ctx.beginPath();
    s.data.forEach((v, i) => {
      const x = xAt(i), y = yAt(v);
      if (i === 0) ctx.moveTo(x, y); else ctx.lineTo(x, y);
    });
    ctx.stroke();
    ctx.setLineDash([]);
    if (s.fill) {
      ctx.lineTo(xAt(s.data.length - 1), bottom);
      ctx.lineTo(xAt(0), bottom);
      ctx.closePath();
      ctx.fillStyle = s.fill; ctx.fill();
    }
  }

  // x-axis timestamps (right-aligned with the newest sample)
  const times = opts.times;
  if (times && times.length >= 2) {
    ctx.fillStyle = "#5f6b8c"; ctx.textAlign = "center"; ctx.textBaseline = "alphabetic";
    const off = Math.max(0, times.length - n);
    const idxs = [0, Math.floor((n - 1) / 2), n - 1];
    idxs.forEach((i, k) => {
      const ts = times[Math.min(times.length - 1, off + i)];
      let x = xAt(i);
      // keep edge labels inside the canvas
      if (k === 0) x = Math.max(x, left + 24);
      if (k === idxs.length - 1) x = Math.min(x, w - 26);
      ctx.fillText(fmtClock(ts), x, h - 3);
    });
  }

  if (opts.label) {
    ctx.fillStyle = "#5f6b8c"; ctx.font = "10px monospace";
    ctx.textAlign = "left"; ctx.textBaseline = "alphabetic";
    ctx.fillText(opts.label, 6, 11);
  }
}

function drawGauge(canvas, pct) {
  const dpr = window.devicePixelRatio || 1;
  const s = 120;
  if (canvas.width !== s * dpr) { canvas.width = s * dpr; canvas.height = s * dpr; }
  const ctx = canvas.getContext("2d");
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, s, s);
  ctx.lineWidth = 10; ctx.lineCap = "round";
  ctx.strokeStyle = "#1a2030";
  ctx.beginPath(); ctx.arc(s / 2, s / 2, s / 2 - 8, 0.75 * Math.PI, 2.25 * Math.PI); ctx.stroke();
  ctx.strokeStyle = pct > 85 ? "#ff6666" : pct > 60 ? "#ffcc66" : "#00e8c6";
  ctx.beginPath();
  ctx.arc(s / 2, s / 2, s / 2 - 8, 0.75 * Math.PI, 0.75 * Math.PI + 1.5 * Math.PI * pct / 100);
  ctx.stroke();
}

// ---------- renderers ----------
const LOAD_LABELS = ["1m", "5m", "15m"];
const LOAD_DESC = [
  "average number of processes running or waiting over the last minute",
  "average over the last 5 minutes",
  "average over the last 15 minutes",
];

function renderCPU(cpu) {
  $("cpu-pct").textContent = (cpu.totalPct || 0).toFixed(0) + "%";
  const la = cpu.loadAvg || [];
  const modelEl = $("cpu-model");
  modelEl.textContent = cpu.model || "";
  modelEl.title = cpu.model || "";
  $("cpu-mhz").innerHTML = cpu.mhxAvg > 0
    ? '<span class="la" title="current clock, average across cores (highest core: '
      + cpu.mhzMax.toFixed(0) + ' MHz)"><span class="k">MHz</span> ' + cpu.mhxAvg.toFixed(0) + "</span>"
    : "";
  $("cpu-load").innerHTML = la.map((v, i) => {
    const label = LOAD_LABELS[i] || (i + 1) + "m";
    const desc = LOAD_DESC[i] || "load average";
    const cls = cpu.cores && v > cpu.cores ? "hot" : cpu.cores && v > cpu.cores * 0.75 ? "warm" : "";
    return '<span class="la ' + cls + '" title="load average ' + label + " — " + desc
      + ' (compare with your core count: load = cores means fully busy)">'
      + '<span class="k">' + label + "</span> " + v.toFixed(2) + "</span>";
  }).join("");
  drawGauge($("cpu-gauge"), cpu.totalPct || 0);
  const coresEl = $("cpu-cores");
  const per = cpu.perCore || [];
  if (coresEl.children.length !== per.length) {
    coresEl.innerHTML = per.map((_, i) => '<div class="core" title="core ' + i + '"><div class="fill"></div></div>').join("");
  }
  [...coresEl.children].forEach((el, i) => {
    const v = per[i] || 0;
    el.firstChild.style.height = v + "%";
    el.className = "core" + (v > 85 ? " crit" : v > 60 ? " hi" : "");
    el.title = "core " + i + ": " + v.toFixed(0) + "%";
  });
  drawChart($("cpu-chart"), [{ data: hist.cpu, color: "#00e8c6", fill: "rgba(0,232,198,0.08)" }],
    { max: 100, unit: "%", label: "CPU %", times: hist.time });
}

function renderMem(mem) {
  const ramPct = mem.totalMB ? mem.usedMB / mem.totalMB * 100 : 0;
  $("ram-fill").style.width = ramPct + "%";
  $("ram-val").textContent = fmtMB(mem.usedMB) + " / " + fmtMB(mem.totalMB);
  const swapPct = mem.swapTotalMB ? mem.swapUsedMB / mem.swapTotalMB * 100 : 0;
  $("swap-fill").style.width = swapPct + "%";
  $("swap-val").textContent = mem.swapTotalMB ? fmtMB(mem.swapUsedMB) + " / " + fmtMB(mem.swapTotalMB) : "no swap";
  drawChart($("mem-chart"), [
    { data: hist.mem, color: "#00e8c6", fill: "rgba(0,232,198,0.08)" },
    { data: hist.swap, color: "#3daee9" },
  ], { max: 100, unit: "%", label: "RAM / swap %", times: hist.time });
}

// One dynamically-created panel per GPU: metrics + legend + its own chart.
const gpuSections = {}; // gpu index -> <section> element

function gpuLegendHTML(series) {
  return series.map(s => {
    const bg = s.dash
      ? "repeating-linear-gradient(90deg, " + s.color + " 0 4px, transparent 4px 7px)"
      : s.color;
    return '<span class="leg-item"><span class="leg-swatch" style="background:' + bg + '"></span>' + s.name + "</span>";
  }).join("");
}

function renderGPU(gpus) {
  const fallback = $("gpu-panel");
  const list = gpus || [];

  // drop panels for GPUs that are no longer present
  const live = new Set(list.map(g => g.index));
  for (const idx of Object.keys(gpuSections)) {
    if (!live.has(parseInt(idx, 10))) {
      gpuSections[idx].remove();
      delete gpuSections[idx];
    }
  }

  if (!list.length) {
    fallback.style.display = "";
    return;
  }
  fallback.style.display = "none";

  list.forEach((g, i) => {
    let sec = gpuSections[g.index];
    if (!sec) {
      sec = document.createElement("section");
      sec.className = "panel";
      sec.innerHTML = '<h2>GPU' + esc(g.index) + ' <span class="sub" id="gpu-title-' + esc(g.index) + '"></span></h2>'
        + '<div class="gpu-metrics" id="gpu-metrics-' + esc(g.index) + '"></div>'
        + '<div class="legend" id="gpu-legend-' + esc(g.index) + '"></div>'
        + '<canvas class="chart" id="gpu-chart-' + esc(g.index) + '" height="90"></canvas>';
      fallback.after(sec);
      gpuSections[g.index] = sec;
    }

    $("gpu-title-" + g.index).textContent = " · " + (g.name || g.vendor);
    const fan = g.fanPct >= 0 ? g.fanPct.toFixed(0) + "%"
      : (g.fanRpm != null && g.fanRpm > 0 ? g.fanRpm.toFixed(0) + " RPM" : "n/a");
    const power = g.powerW >= 0
      ? g.powerW.toFixed(1) + (g.powerLimitW > 0 ? "/" + g.powerLimitW.toFixed(0) : "") + " W"
      : "n/a";
    $("gpu-metrics-" + g.index).innerHTML = ""
      + "<div><span class=\"k\">util</span> " + g.utilPct.toFixed(0) + "%</div>"
      + "<div><span class=\"k\">vram</span> " + fmtMemPair(g.memUsedMB, g.memTotalMB) + " (" + g.memUtilPct.toFixed(0) + "%)</div>"
      + "<div><span class=\"k\">temp</span> " + (g.tempC ? g.tempC.toFixed(0) + "°C" : "n/a") + "</div>"
      + "<div><span class=\"k\">fan</span> " + fan + "</div>"
      + "<div><span class=\"k\">power</span> " + power + "</div>";

    // solid = util %, dashed = vram %; consistent scheme across all GPU cards
    const h = gpuHist[g.index] || { util: [], mem: [] };
    const series = [
      { data: h.util, color: "#00e8c6", fill: "rgba(0,232,198,0.08)", name: "util" },
      { data: h.mem, color: "#3daee9", dash: true, name: "vram" },
    ];
    $("gpu-legend-" + g.index).innerHTML = gpuLegendHTML(series);
    drawChart($("gpu-chart-" + g.index), series,
      { max: 100, unit: "%", label: "GPU" + g.index + " util / vram %", times: hist.time });
  });
}

const PALETTE = [
  "#00e8c6", "#f07178", "#ffcc66", "#3daee9", "#c3a6ff", "#8bd64c",
  "#ff9e64", "#f7768e", "#7dcfff", "#9ece6a", "#e0af68", "#bb9af7",
];

function renderNet(net) {
  $("net-ifaces").innerHTML = (net || []).map(n =>
    '<div class="net-row"><span>' + esc(n.name) + '</span><span><span class="rx">▼ ' + fmtBytes(n.rxPS)
    + '</span> &nbsp; <span class="tx">▲ ' + fmtBytes(n.txPS) + "</span></span></div>"
  ).join("") || '<div class="empty">no interfaces</div>';
  // rx/tx color pairs matching the ▼/▲ colors in the interface list;
  // extra interfaces cycle through the pairs
  const NET_PAIRS = [["#00e8c6", "#f07178"], ["#ffcc66", "#3daee9"], ["#c3a6ff", "#8bd64c"]];
  const series = [];
  Object.keys(hist.netRx).sort().forEach((name, i) => {
    const pair = NET_PAIRS[i % NET_PAIRS.length];
    series.push({ data: hist.netRx[name], color: pair[0] });
    series.push({ data: hist.netTx[name], color: pair[1] });
  });
  drawChart($("net-chart"), series, { unit: "B/s", label: "net ▼ rx / ▲ tx", times: hist.time });
}

function renderDisk(disks) {
  $("disk-list").innerHTML = (disks || []).map(d =>
    '<div class="disk-row"><div class="disk-head">'
    + '<span class="name">' + esc(d.mount) + " <span class=\"k\">(" + esc(d.name) + ", " + esc(d.fsType) + ")</span></span>"
    + '<span class="io" title="approximate write rate, derived from the used-space delta between samples">▲ ' + fmtBytes((d.writeMBs || 0) * 1e6) + "</span></div>"
    + '<div class="bar"><div class="bar-fill" style="width:' + esc(d.usedPct) + '%"></div></div>'
    + '<div style="color:var(--dim)">' + fmtMB(d.usedGB * 1024) + " / " + fmtMB(d.sizeGB * 1024) + " (" + d.usedPct + "%)</div>"
    + "</div>").join("") || '<div class="empty">no disks</div>';
  const series = [];
  Object.keys(hist.diskW).sort().forEach((name, i) => {
    series.push({ data: hist.diskW[name], color: PALETTE[i % PALETTE.length], name });
  });
  drawChart($("disk-chart"), series, { unit: "B/s", label: "disk writes (usage delta)", times: hist.time });
}

function renderSensors(temps, fans) {
  temps = temps || [];
  // color per sensor position; the swatch next to each row matches its chart line
  const colors = temps.map((_, i) => PALETTE[i % PALETTE.length]);
  $("temp-list").innerHTML = temps.map((s, i) => {
    const cls = s.value >= 80 ? "hot" : s.value >= 65 ? "warm" : "";
    return '<div class="sensor-row"><span><span class="swatch" style="background:' + colors[i]
      + '"></span>' + esc(s.name) + ' <span class="chip">[' + esc(s.chip) + "]</span></span>"
      + '<span class="val ' + cls + '">' + s.value.toFixed(1) + " " + s.unit + "</span></div>";
  }).join("") || '<div class="empty">no temperature sensors</div>';

  const series = temps.map((s, i) => ({
    data: tempHist[s.chip + "|" + s.name] || [],
    color: colors[i],
    name: s.name,
  }));
  drawChart($("temp-chart"), series, { unit: "°C", label: "temperatures", autoMin: true, times: hist.time });
  $("fan-list").innerHTML = (fans || []).map(s =>
    '<div class="sensor-row"><span>' + esc(s.name) + ' <span class="chip">[' + esc(s.chip) + "]</span></span>"
    + '<span class="val">' + s.value.toFixed(0) + " " + s.unit + "</span></div>"
  ).join("") || '<div class="empty">no fans detected</div>';
}

// Linux process states (/proc/[pid]/stat field 3) -> [label, description]
const PROC_STATES = {
  R: ["run", "running or runnable (on the CPU run queue)"],
  S: ["sleep", "interruptible sleep (waiting for an event)"],
  D: ["disk-wait", "uninterruptible sleep (usually blocked on I/O)"],
  Z: ["zombie", "terminated, waiting to be reaped by its parent"],
  T: ["stop", "stopped by a job-control signal"],
  t: ["trace", "stopped by the debugger (trace/trap)"],
  X: ["dead", "dead process that is about to vanish"],
  I: ["idle", "idle kernel thread"],
};

let procSortKey = "cpuPct", procSortDesc = true;

function initProcSort() {
  document.querySelectorAll("#proc-table th[data-key]").forEach(th => {
    th.addEventListener("click", () => {
      const key = th.dataset.key;
      if (procSortKey === key) {
        procSortDesc = !procSortDesc;
      } else {
        procSortKey = key;
        // numeric columns default to descending, text columns ascending
        procSortDesc = key !== "name" && key !== "state";
      }
      if (lastSnap) renderProcs(lastSnap.procs, lastSnap.procCount);
    });
  });
}

function renderProcHeaders() {
  document.querySelectorAll("#proc-table th[data-key]").forEach(th => {
    if (!th.dataset.label) th.dataset.label = th.textContent.trim();
    th.textContent = th.dataset.key === procSortKey
      ? th.dataset.label + (procSortDesc ? " ▼" : " ▲")
      : th.dataset.label;
  });
}

function renderProcs(procs, count) {
  renderProcHeaders();
  $("proc-count").textContent = count + " total, showing top " + (procs || []).length;
  const sorted = (procs || []).slice().sort((a, b) => {
    const va = a[procSortKey], vb = b[procSortKey];
    const c = typeof va === "string" ? va.localeCompare(vb) : va - vb;
    return procSortDesc ? -c : c;
  });
  $("proc-body").innerHTML = sorted.map(p => {
    const cls = p.cpuPct >= 50 ? "crit" : p.cpuPct >= 20 ? "hi" : "";
    const st = PROC_STATES[p.state] || [p.state, "unknown state"];
    return "<tr><td>" + esc(p.pid) + '</td><td title="' + esc(p.name) + '">' + esc(p.name)
      + '</td><td class="num cpu ' + cls + '">' + p.cpuPct.toFixed(1)
      + '</td><td class="num">' + fmtMB(p.memMB)
      + '</td><td title="' + esc(p.state) + " — " + esc(st[1]) + '">' + esc(st[0])
      + '</td><td class="num">' + esc(p.threads) + "</td></tr>";
  }).join("");
}

let lastSnap = null;
function render(snap) {
  if (!snap || !snap.cpu) return;
  lastSnap = snap;
  pushHist(snap);
  $("hostname").textContent = snap.hostname;
  $("uptime").textContent = "up " + fmtUptime(snap.uptimeSec);
  renderCPU(snap.cpu);
  renderMem(snap.mem);
  renderGPU(snap.gpus);
  renderNet(snap.net);
  renderDisk(snap.disks);
  renderSensors(snap.temps, snap.fans);
  renderProcs(snap.procs, snap.procCount);
  renderPorts(snap.listeners);
}

function renderPorts(listeners) {
  $("port-count").textContent = (listeners || []).length + " bound sockets (tcp: listening, udp: bound)";
  $("port-body").innerHTML = (listeners || []).map(l => {
    const protoCls = l.proto === "tcp" ? "proto-tcp" : "proto-udp";
    const proc = esc(l.proc) || '<span style="color:var(--dim)">unknown</span>';
    return `<tr><td class="${protoCls}">${esc(l.proto).toUpperCase()}</td><td>${esc(l.address)}</td>`
      + `<td>${l.pid || "-"}</td>`
      + `<td title="${esc(l.proc)}">${proc}</td>`
      + `<td class="num">${esc(l.port)}</td></tr>`;
  }).join("") || '<tr><td colspan="5" class="empty">no listening sockets found</td></tr>';
}

// ---------- main ----------
function connect() {
  const conn = $("conn");
  const es = new EventSource("/api/stream");
  es.onopen = () => { conn.textContent = "live"; conn.className = "conn on"; };
  es.onerror = () => { conn.textContent = "reconnecting…"; conn.className = "conn off"; };
  es.onmessage = ev => {
    try { render(JSON.parse(ev.data)); } catch (e) { console.error(e); }
  };
}

async function seedHistory() {
  try {
    const res = await fetch("/api/history");
    const snaps = await res.json();
    snaps.forEach(render);
  } catch (e) { console.error("history seed failed", e); }
}

// ---------- update-interval control ----------
const MIN_MS = 500, MAX_MS = 3600000;

function applyInterval(ms) {
  ms = Math.round(Number(ms));
  if (!isFinite(ms) || ms <= 0) return;
  ms = Math.max(MIN_MS, Math.min(MAX_MS, ms));
  $("interval-input").value = ms;
  fetch("/api/interval", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ intervalMs: ms }),
  })
    .then(r => r.json())
    .then(d => { $("interval-input").value = d.intervalMs; }) // show server-clamped value
    .catch(() => {});
}

function initIntervalCtl() {
  const input = $("interval-input"), presets = $("interval-presets");
  input.addEventListener("change", () => applyInterval(input.value));
  input.addEventListener("keydown", e => {
    if (e.key === "Enter") { e.preventDefault(); applyInterval(input.value); input.blur(); }
  });
  presets.addEventListener("change", () => { input.value = presets.value; applyInterval(presets.value); });
  // reflect the server's current interval on load
  fetch("/api/config").then(r => r.json()).then(d => {
    if (!d || !d.intervalMs) return;
    input.value = d.intervalMs;
    [...presets.options].forEach(o => { o.selected = Number(o.value) === d.intervalMs; });
  }).catch(() => {});
}

initProcSort();
initIntervalCtl();
seedHistory().then(connect);
window.addEventListener("resize", () => { if (lastSnap) render(lastSnap); });
