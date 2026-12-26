/* SAMA XW360W LCD Management Console & Visual DIY Studio */

const state = {
  config: {},
  presets: [],
  layouts: [],
  metricSources: [],
  assets: [],
  services: {},
  hardware: {},
  metrics: {},
  activeTab: "presets",
  previewSlide: "cpu",
  diyLayout: null,
  selectedElemId: null,
  diyPreviewTimer: null,
  diyPreviewUrl: null,
  drag: null,
};

const $ = (sel) => document.querySelector(sel);
const $$ = (sel) => Array.from(document.querySelectorAll(sel));

function toast(message, isError = false) {
  const el = document.createElement("div");
  el.className = "toast" + (isError ? " err" : "");
  el.textContent = message;
  $("#toast-container").appendChild(el);
  setTimeout(() => el.remove(), 3200);
}

async function apiJson(url, options = {}) {
  const res = await fetch(url, {
    headers: { "Content-Type": "application/json", ...(options.headers || {}) },
    ...options,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return data;
}

function fmtNum(val, suffix = "", digits = 0) {
  if (val === null || val === undefined || Number.isNaN(Number(val))) return "--" + suffix;
  return Number(val).toFixed(digits) + suffix;
}

/* ==================== Navigation ==================== */
function switchTab(tabId) {
  state.activeTab = tabId;
  $$(".tab").forEach((b) => b.classList.toggle("active", b.dataset.tab === tabId));
  $$(".tab-panel").forEach((p) => p.classList.toggle("active", p.id === `tab-${tabId}`));
  if (tabId === "diy" && state.diyLayout) {
    scheduleDiyPreview(true);
  } else if (tabId === "service") {
    refreshLogs();
  }
}

$$(".tab").forEach((btn) => btn.addEventListener("click", () => switchTab(btn.dataset.tab)));

/* ==================== Topbar & Live Preview ==================== */
function renderTopbar() {
  const m = state.metrics || {};
  $("#top-metrics").textContent =
    `CPU ${fmtNum(m.cpu_temp, "°C")} (${fmtNum(m.cpu_load, "%")}) · GPU ${fmtNum(m.gpu_temp, "°C")} (${fmtNum(m.gpu_load, "%")})`;

  const lcd = (state.services || {})["sama-xw360w-lcd.service"] || {};
  const dot = $("#brand-status-dot");
  const pill = $("#top-service-pill");
  dot.classList.remove("stopped", "failed");
  pill.classList.remove("ok", "warn", "err");
  if (lcd.active) {
    pill.textContent = "水冷屏运行中";
    pill.classList.add("ok");
  } else if (lcd.active_state === "failed") {
    dot.classList.add("failed");
    pill.textContent = "服务异常";
    pill.classList.add("err");
  } else {
    dot.classList.add("stopped");
    pill.textContent = "服务未启动";
    pill.classList.add("warn");
  }
}

function refreshLivePreview() {
  const cfg = state.config || {};
  const style = cfg.style || "logo_carousel";
  const badge = $("#current-style-badge");
  const preset = state.presets.find((p) => p.id === style);
  if (preset) {
    badge.textContent = preset.name;
  } else if (style === "custom") {
    const lay = state.layouts.find((l) => l.id === cfg.custom_layout);
    badge.textContent = lay ? `DIY: ${lay.name}` : "DIY 自定义";
  } else {
    badge.textContent = style;
  }

  $("#carousel-slide-bar").classList.toggle("hidden", style !== "logo_carousel");
  const ts = Date.now();
  const params = new URLSearchParams({ t: String(ts), slide: state.previewSlide });
  $("#live-preview-img").src = `/api/preview/current.png?${params.toString()}`;

  const m = state.metrics || {};
  $("#quick-telemetry").innerHTML = `
    <div class="qt-box"><span>CPU 温度 / 负载</span><strong>${fmtNum(m.cpu_temp, "°C")} · ${fmtNum(m.cpu_load, "%")}</strong></div>
    <div class="qt-box"><span>GPU 温度 / 负载</span><strong>${fmtNum(m.gpu_temp, "°C")} · ${fmtNum(m.gpu_load, "%")}</strong></div>
    <div class="qt-box"><span>内存占用</span><strong>${fmtNum(m.ram_percent, "%")} (${fmtNum(m.ram_used_gb, "G", 1)})</strong></div>
    <div class="qt-box"><span>亮度 / 刷新</span><strong>${cfg.brightness ?? 85}% · ${cfg.sample_interval ?? 1}s</strong></div>
  `;
}

$$("#carousel-slide-bar button").forEach((btn) => {
  btn.addEventListener("click", () => {
    state.previewSlide = btn.dataset.slide;
    $$("#carousel-slide-bar button").forEach((b) => b.classList.toggle("active", b === btn));
    refreshLivePreview();
  });
});

/* ==================== Presets Tab ==================== */
function renderPresetsTab() {
  const cfg = state.config || {};
  const grid = $("#preset-grid");
  grid.innerHTML = "";

  state.presets.forEach((p) => {
    const isActive = cfg.style === p.id;
    const card = document.createElement("div");
    card.className = "preset-card" + (isActive ? " selected" : "");
    card.innerHTML = `
      <div class="preset-thumb">
        <img src="/api/preview/preset/${p.id}.png?simulate=1" alt="${p.name}" />
      </div>
      <h3>${p.name}</h3>
      <div class="tag-row">${(p.tags || []).map((t) => `<span class="tag">${t}</span>`).join("")}</div>
      <p>${p.description}</p>
      <div class="preset-actions">
        <button class="btn btn-sm ${isActive ? "btn-secondary" : "btn-primary"}" data-apply="${p.id}">
          ${isActive ? "当前使用中" : "应用样式"}
        </button>
        <button class="btn btn-sm btn-ghost" data-clone="${p.id}">以此 DIY</button>
      </div>
    `;
    card.querySelector("[data-apply]").addEventListener("click", () => applyStyle(p.id, null));
    card.querySelector("[data-clone]").addEventListener("click", () => loadTemplateIntoDiy(p.id));
    grid.appendChild(card);
  });

  const savedGrid = $("#saved-diy-grid");
  savedGrid.innerHTML = "";
  if (!state.layouts.length) {
    savedGrid.innerHTML = `<div class="hint">暂无已保存的自定义 DIY 布局，点击右上角「+ 新建 DIY 布局」或任意预设的「以此 DIY」开始创作。</div>`;
    return;
  }

  state.layouts.forEach((lay) => {
    const isActive = cfg.style === "custom" && cfg.custom_layout === lay.id;
    const card = document.createElement("div");
    card.className = "diy-card" + (isActive ? " selected" : "");
    card.innerHTML = `
      <div class="diy-card-top">
        <img src="/api/preview/preset/custom.png?custom_layout=${encodeURIComponent(lay.id)}&simulate=1&t=${Date.now()}" alt="${lay.name}" />
        <div>
          <h4>${lay.name}</h4>
          <span>${lay.elements.length} 个元素 · ${lay.id}</span>
        </div>
      </div>
      <div class="diy-card-actions">
        <button class="btn btn-xs ${isActive ? "btn-secondary" : "btn-primary"}" data-use="${lay.id}">${isActive ? "使用中" : "应用"}</button>
        <button class="btn btn-xs btn-ghost" data-edit="${lay.id}">编辑</button>
        <button class="btn btn-xs btn-danger" data-del="${lay.id}">删除</button>
      </div>
    `;
    card.querySelector("[data-use]").addEventListener("click", () => applyStyle("custom", lay.id));
    card.querySelector("[data-edit]").addEventListener("click", () => {
      openLayoutInDiy(lay);
      switchTab("diy");
    });
    card.querySelector("[data-del]").addEventListener("click", () => deleteDiyLayout(lay.id, lay.name));
    savedGrid.appendChild(card);
  });
}

async function applyStyle(styleId, customLayoutId) {
  try {
    const payload = { style: styleId };
    if (customLayoutId !== null && customLayoutId !== undefined) {
      payload.custom_layout = customLayoutId;
    }
    const res = await apiJson("/api/config", { method: "POST", body: JSON.stringify(payload) });
    state.config = res.config;
    renderPresetsTab();
    refreshLivePreview();
    toast("样式已切换并热更新到水冷屏");
  } catch (err) {
    toast(`切换样式失败：${err.message}`, true);
  }
}

async function deleteDiyLayout(id, name) {
  if (!confirm(`确定删除自定义布局「${name}」吗？`)) return;
  try {
    await apiJson(`/api/layouts/${encodeURIComponent(id)}`, { method: "DELETE" });
    await reloadState();
    toast(`已删除布局「${name}」`);
  } catch (err) {
    toast(`删除失败：${err.message}`, true);
  }
}

/* ==================== Display & Startup Forms ==================== */
function bindRange(inputSel, valSel, fmt) {
  const inp = $(inputSel);
  const out = $(valSel);
  const sync = () => { out.textContent = fmt(inp.value); };
  inp.addEventListener("input", sync);
  return sync;
}

const syncRanges = [
  bindRange("#cfg-sample-interval", "#cfg-sample-interval-val", (v) => `${Number(v).toFixed(2).replace(/\.00$/, ".0")}s`),
  bindRange("#cfg-fps", "#cfg-fps-val", (v) => `${v} FPS`),
  bindRange("#cfg-slide-seconds", "#cfg-slide-seconds-val", (v) => `${Number(v).toFixed(1)}s`),
  bindRange("#cfg-transition-seconds", "#cfg-transition-seconds-val", (v) => `${Number(v).toFixed(2)}s`),
  bindRange("#cfg-sweep", "#cfg-sweep-val", (v) => `${Number(v).toFixed(1)}s`),
  bindRange("#cfg-brightness", "#cfg-brightness-val", (v) => `${v}%`),
  bindRange("#cfg-startup-delay", "#cfg-startup-delay-val", (v) => `${v}s`),
];

let selectedOrientation = "portrait";
$$("#cfg-orientation-group .orient-btn").forEach((btn) => {
  btn.addEventListener("click", () => {
    selectedOrientation = btn.dataset.orient;
    $$("#cfg-orientation-group .orient-btn").forEach((b) => b.classList.toggle("active", b === btn));
  });
});

function populateConfigForms() {
  const c = state.config || {};
  $("#cfg-sample-interval").value = c.sample_interval ?? 1.0;
  $("#cfg-fps").value = c.fps ?? 18;
  $("#cfg-slide-seconds").value = c.slide_seconds ?? 4.0;
  $("#cfg-transition-seconds").value = c.transition_seconds ?? 0.45;
  $("#cfg-sheen").checked = Boolean(c.sheen ?? true);
  $("#cfg-sweep").value = c.sweep ?? 1.0;
  $("#cfg-brightness").value = c.brightness ?? 85;
  $("#cfg-wake-resume").checked = Boolean(c.wake_on_resume ?? true);
  $("#cfg-startup-delay").value = c.startup_delay ?? 0;
  $("#cfg-log-level").value = c.log_level || "INFO";
  $("#cfg-manager-port").value = c.manager_port ?? 18360;
  syncRanges.forEach((fn) => fn());

  selectedOrientation = c.orientation || "portrait";
  $$("#cfg-orientation-group .orient-btn").forEach((b) =>
    b.classList.toggle("active", b.dataset.orient === selectedOrientation)
  );

  const logoSel = $("#cfg-logo");
  logoSel.innerHTML = "";
  (state.assets || []).forEach((a) => {
    const opt = document.createElement("option");
    opt.value = a.path;
    opt.textContent = `${a.name} (${a.path})`;
    logoSel.appendChild(opt);
  });
  if (c.logo) logoSel.value = c.logo;
}

async function saveDisplaySettings(restart) {
  const payload = {
    sample_interval: Number($("#cfg-sample-interval").value),
    fps: Number($("#cfg-fps").value),
    slide_seconds: Number($("#cfg-slide-seconds").value),
    transition_seconds: Number($("#cfg-transition-seconds").value),
    sheen: $("#cfg-sheen").checked,
    sweep: Number($("#cfg-sweep").value),
    brightness: Number($("#cfg-brightness").value),
    orientation: selectedOrientation,
    logo: $("#cfg-logo").value || "assets/about-logo.png",
    restart_service: restart,
  };
  try {
    const res = await apiJson("/api/config", { method: "POST", body: JSON.stringify(payload) });
    state.config = res.config;
    refreshLivePreview();
    toast(restart ? "配置已保存并重启水冷屏服务" : "配置已保存，运行中服务将自动热生效");
  } catch (err) {
    toast(`保存失败：${err.message}`, true);
  }
}

async function saveStartupSettings(restart) {
  const payload = {
    wake_on_resume: $("#cfg-wake-resume").checked,
    startup_delay: Number($("#cfg-startup-delay").value),
    log_level: $("#cfg-log-level").value,
    manager_port: Number($("#cfg-manager-port").value),
    restart_service: restart,
  };
  try {
    const res = await apiJson("/api/config", { method: "POST", body: JSON.stringify(payload) });
    state.config = res.config;
    toast(restart ? "启动配置已保存并重启服务" : "启动配置已保存");
  } catch (err) {
    toast(`保存失败：${err.message}`, true);
  }
}

$("#btn-save-display").addEventListener("click", () => saveDisplaySettings(false));
$("#btn-save-display-restart").addEventListener("click", () => saveDisplaySettings(true));
$("#btn-save-startup").addEventListener("click", () => saveStartupSettings(false));
$("#btn-save-startup-restart").addEventListener("click", () => saveStartupSettings(true));

/* ==================== Asset Upload ==================== */
let pendingUploadCallback = null;

function triggerImageUpload(callback) {
  pendingUploadCallback = callback;
  const inp = $("#upload-asset-input");
  inp.value = "";
  inp.click();
}

$("#btn-upload-logo").addEventListener("click", () => {
  triggerImageUpload((asset) => {
    populateConfigForms();
    $("#cfg-logo").value = asset.path;
    toast(`已上传图片：${asset.name}`);
  });
});

$("#upload-asset-input").addEventListener("change", async (e) => {
  const file = e.target.files[0];
  if (!file) return;
  const reader = new FileReader();
  reader.onload = async () => {
    try {
      const res = await apiJson("/api/assets/upload", {
        method: "POST",
        body: JSON.stringify({ filename: file.name, data_base64: reader.result }),
      });
      state.assets = res.assets || [];
      if (pendingUploadCallback) pendingUploadCallback(res.asset);
      pendingUploadCallback = null;
    } catch (err) {
      toast(`上传失败：${err.message}`, true);
    }
  };
  reader.readAsDataURL(file);
});

/* ==================== Service & Logs Tab ==================== */
function renderServiceTab() {
  const container = $("#service-cards");
  container.innerHTML = "";
  const titles = {
    "sama-xw360w-lcd.service": "水冷屏显示主服务 (sama-xw360w-lcd.service)",
    "sama-xw360w-lcd-tray.service": "系统托盘与管理服务 (sama-xw360w-lcd-tray.service)",
  };

  Object.entries(titles).forEach(([unit, title]) => {
    const s = (state.services || {})[unit] || {};
    const statusText = s.active ? "运行中 (active)" : `${s.active_state || "inactive"} (${s.sub_state || "dead"})`;
    const box = document.createElement("div");
    box.className = "svc-box";
    box.innerHTML = `
      <div class="svc-head">
        <h3>${title}</h3>
        <span class="status-pill ${s.active ? "ok" : s.active_state === "failed" ? "err" : "warn"}">${statusText}</span>
      </div>
      <div class="svc-meta">
        已安装: ${s.installed ? "是" : "否"} · 开机自启: ${s.enabled ? "已开启" : "未开启"} · PID: ${s.main_pid || "-"}
      </div>
      <div class="svc-actions">
        <button class="btn btn-xs btn-primary" data-act="start">启动</button>
        <button class="btn btn-xs btn-secondary" data-act="restart">重启</button>
        <button class="btn btn-xs btn-danger" data-act="stop">停止</button>
        <button class="btn btn-xs btn-ghost" data-act="${s.enabled ? "disable" : "enable"}">
          ${s.enabled ? "关闭登录自启" : "开启登录自启"}
        </button>
      </div>
    `;
    box.querySelectorAll("[data-act]").forEach((b) => {
      b.addEventListener("click", () => runServiceAction(unit, b.dataset.act));
    });
    container.appendChild(box);
  });

  const hw = state.hardware || {};
  const disp = hw.display || {};
  const wake = hw.wake || {};
  $("#hardware-box").innerHTML = `
    <strong>USB 硬件状态检测</strong><br/>
    显示串口 (1d6b:0121): ${disp.connected ? `✅ 已连接 ${disp.detail}` : `⚠️ ${disp.detail || "未检测到"}`}<br/>
    唤醒串口 (1a86:ca21): ${wake.present ? `✅ 已就绪 (${wake.target})` : "未检测到"}
  `;
}

async function runServiceAction(unit, action) {
  try {
    const res = await apiJson(`/api/service/${encodeURIComponent(unit)}/${encodeURIComponent(action)}`, {
      method: "POST",
      body: "{}",
    });
    state.services[unit] = res.status;
    renderTopbar();
    renderServiceTab();
    toast(res.ok ? `已执行 ${action}` : `操作未完全成功：${res.message}`, !res.ok);
    setTimeout(refreshLogs, 400);
  } catch (err) {
    toast(`服务操作失败：${err.message}`, true);
  }
}

$("#btn-quick-restart").addEventListener("click", () => runServiceAction("sama-xw360w-lcd.service", "restart"));

$("#btn-install-services").addEventListener("click", async () => {
  try {
    const res = await apiJson("/api/service/install", { method: "POST", body: "{}" });
    state.services = res.services || state.services;
    renderServiceTab();
    toast(res.message || "systemd 用户服务文件已安装并重载");
  } catch (err) {
    toast(`安装服务文件失败：${err.message}`, true);
  }
});

async function refreshLogs() {
  const unit = $("#log-unit-select").value;
  try {
    const res = await apiJson(`/api/logs?unit=${encodeURIComponent(unit)}&lines=80`);
    const viewer = $("#log-viewer");
    if (res.lines && res.lines.length) {
      viewer.textContent = res.lines.join("\n");
      viewer.scrollTop = viewer.scrollHeight;
    } else {
      viewer.textContent = res.error || "（暂无日志记录）";
    }
  } catch (err) {
    $("#log-viewer").textContent = `日志读取失败：${err.message}`;
  }
}
$("#btn-refresh-logs").addEventListener("click", refreshLogs);
$("#log-unit-select").addEventListener("change", refreshLogs);

/* ==================== DIY Visual Studio ==================== */
const ELEMENT_DEFAULTS = {
  metric: () => ({
    type: "metric", x: 240, y: 240, visible: true, opacity: 1.0,
    source: "cpu_temp", prefix: "", font_size: 46, unit_size: 22,
    font_style: "mono_bold", color: "#F0F6FC", accent_color: "#9ECE6A",
    dynamic_color: true, show_unit: true, align: "center",
  }),
  text: () => ({
    type: "text", x: 240, y: 120, visible: true, opacity: 1.0,
    text: "CUSTOM TEXT", font_size: 20, font_style: "mono_bold",
    color: "#7DCFFF", align: "center", bg_pill: true, pill_bg: "#162330",
  }),
  bar: () => ({
    type: "bar", x: 240, y: 340, visible: true, opacity: 1.0,
    source: "cpu_load", width: 220, height: 12, min_val: 0, max_val: 100,
    color: "#9ECE6A", track_color: "#1B2A39", dynamic_color: true,
  }),
  arc: () => ({
    type: "arc", x: 240, y: 240, visible: true, opacity: 1.0,
    source: "cpu_load", radius: 170, thickness: 14, start_angle: 135, sweep_angle: 270,
    min_val: 0, max_val: 100, color: "#7DCFFF", track_color: "#1B2A39",
    dynamic_color: true, show_value: false, font_size: 26,
  }),
  sparkline: () => ({
    type: "sparkline", x: 240, y: 320, visible: true, opacity: 1.0,
    source: "cpu_load", width: 240, height: 80, max_val: 100,
    line_color: "#9ECE6A", fill_color: "#244329", bg_color: "#101923", border_color: "#26445A",
  }),
  image: () => ({
    type: "image", x: 240, y: 150, visible: true, opacity: 1.0,
    path: (state.assets[0] && state.assets[0].path) || "assets/about-logo.png",
    width: 160, height: 160, keep_aspect: true, circular_mask: false,
  }),
  shape: () => ({
    type: "shape", shape: "rect", x: 240, y: 240, visible: true, opacity: 1.0,
    width: 160, height: 76, radius: 12, fill_color: "#121C27", border_color: "#2E4C63", border_width: 1,
  }),
  clock: () => ({
    type: "clock", style: "digital", x: 240, y: 92, visible: true, opacity: 1.0,
    font_size: 36, radius: 64, color: "#F0F6FC", accent_color: "#7DCFFF", show_seconds: false,
  }),
};

const TYPE_LABELS = {
  metric: "指标", text: "文字", bar: "进度条", arc: "圆弧",
  sparkline: "波形", image: "图片", shape: "形状", clock: "时钟",
};

function openLayoutInDiy(layout) {
  state.diyLayout = JSON.parse(JSON.stringify(layout));
  state.selectedElemId = state.diyLayout.elements[0] ? state.diyLayout.elements[0].id : null;
  syncDiyLayoutSelect();
  $("#diy-layout-name").value = state.diyLayout.name || "";
  renderDiyLayers();
  renderDiyOverlay();
  renderDiyInspectors();
  scheduleDiyPreview(true);
}

async function loadTemplateIntoDiy(templateId) {
  try {
    const res = await apiJson(`/api/template/${encodeURIComponent(templateId)}`);
    const lay = res.layout;
    lay.id = `${lay.id}-${Math.floor(Date.now() / 1000) % 10000}`;
    openLayoutInDiy(lay);
    switchTab("diy");
    toast(`已载入模板：${lay.name}`);
  } catch (err) {
    toast(`载入模板失败：${err.message}`, true);
  }
}

function syncDiyLayoutSelect() {
  const sel = $("#diy-layout-select");
  sel.innerHTML = "";
  const curId = state.diyLayout ? state.diyLayout.id : null;
  let foundCur = false;
  state.layouts.forEach((l) => {
    const opt = document.createElement("option");
    opt.value = l.id;
    opt.textContent = `${l.name} (${l.id})`;
    if (l.id === curId) foundCur = true;
    sel.appendChild(opt);
  });
  if (state.diyLayout && !foundCur) {
    const opt = document.createElement("option");
    opt.value = state.diyLayout.id;
    opt.textContent = `* ${state.diyLayout.name} (未保存)`;
    sel.prepend(opt);
  }
  if (curId) sel.value = curId;
}

$("#diy-layout-select").addEventListener("change", (e) => {
  const found = state.layouts.find((l) => l.id === e.target.value);
  if (found) openLayoutInDiy(found);
});

$("#diy-layout-name").addEventListener("input", (e) => {
  if (!state.diyLayout) return;
  state.diyLayout.name = e.target.value;
});

$("#btn-new-diy-from-overview").addEventListener("click", () => loadTemplateIntoDiy("starter"));
$("#btn-diy-tpl-starter").addEventListener("click", () => loadTemplateIntoDiy("starter"));
$("#btn-diy-tpl-cockpit").addEventListener("click", () => loadTemplateIntoDiy("dual_arc_cockpit"));
$("#btn-diy-tpl-cyber").addEventListener("click", () => loadTemplateIntoDiy("cyber_hud_grid"));
$("#btn-diy-tpl-blank").addEventListener("click", () => loadTemplateIntoDiy("blank"));

$$(".tool-btn[data-add]").forEach((btn) => {
  btn.addEventListener("click", () => {
    if (!state.diyLayout) return;
    const factory = ELEMENT_DEFAULTS[btn.dataset.add];
    if (!factory) return;
    const item = factory();
    item.id = `${item.type}_${Date.now() % 100000}`;
    state.diyLayout.elements.push(item);
    state.selectedElemId = item.id;
    renderDiyLayers();
    renderDiyOverlay();
    renderDiyInspectors();
    scheduleDiyPreview(true);
  });
});

function getSelectedElement() {
  if (!state.diyLayout || !state.selectedElemId) return null;
  return state.diyLayout.elements.find((e) => e.id === state.selectedElemId) || null;
}

function elemSummary(el) {
  if (el.type === "text") return el.text || "文字";
  if (el.type === "metric") {
    const src = state.metricSources.find((s) => s.id === el.source);
    return src ? src.label : el.source;
  }
  if (el.type === "bar" || el.type === "arc" || el.type === "sparkline") {
    const src = state.metricSources.find((s) => s.id === el.source);
    return `${TYPE_LABELS[el.type]} · ${src ? src.label : el.source}`;
  }
  return `${TYPE_LABELS[el.type] || el.type}`;
}

function renderDiyLayers() {
  const list = $("#diy-layer-list");
  list.innerHTML = "";
  if (!state.diyLayout) return;
  const elems = state.diyLayout.elements;
  $("#layer-count").textContent = `${elems.length} 层`;

  elems.forEach((el, idx) => {
    const row = document.createElement("div");
    row.className = "layer-item" + (el.id === state.selectedElemId ? " active" : "") + (el.visible === false ? " dim" : "");
    row.innerHTML = `
      <span class="layer-name">${elemSummary(el)}</span>
      <div class="layer-btns">
        <button class="icon-btn" data-act="vis" title="显隐">${el.visible === false ? "○" : "●"}</button>
        <button class="icon-btn" data-act="up" title="上移">↑</button>
        <button class="icon-btn" data-act="down" title="下移">↓</button>
        <button class="icon-btn" data-act="dup" title="复制">⧉</button>
        <button class="icon-btn" data-act="del" title="删除">✕</button>
      </div>
    `;
    row.addEventListener("click", (e) => {
      if (e.target.closest(".icon-btn")) return;
      state.selectedElemId = el.id;
      renderDiyLayers();
      renderDiyOverlay();
      renderDiyInspectors();
    });
    row.querySelector('[data-act="vis"]').addEventListener("click", () => {
      el.visible = el.visible === false;
      renderDiyLayers();
      renderDiyOverlay();
      scheduleDiyPreview(true);
    });
    row.querySelector('[data-act="up"]').addEventListener("click", () => {
      if (idx <= 0) return;
      [elems[idx - 1], elems[idx]] = [elems[idx], elems[idx - 1]];
      renderDiyLayers();
      scheduleDiyPreview(true);
    });
    row.querySelector('[data-act="down"]').addEventListener("click", () => {
      if (idx >= elems.length - 1) return;
      [elems[idx + 1], elems[idx]] = [elems[idx], elems[idx + 1]];
      renderDiyLayers();
      scheduleDiyPreview(true);
    });
    row.querySelector('[data-act="dup"]').addEventListener("click", () => {
      const copy = JSON.parse(JSON.stringify(el));
      copy.id = `${copy.type}_${Date.now() % 100000}`;
      copy.x = Math.min(440, (copy.x || 240) + 16);
      copy.y = Math.min(440, (copy.y || 240) + 16);
      elems.splice(idx + 1, 0, copy);
      state.selectedElemId = copy.id;
      renderDiyLayers();
      renderDiyOverlay();
      renderDiyInspectors();
      scheduleDiyPreview(true);
    });
    row.querySelector('[data-act="del"]').addEventListener("click", () => {
      elems.splice(idx, 1);
      if (state.selectedElemId === el.id) {
        state.selectedElemId = elems[Math.max(0, idx - 1)]?.id || null;
      }
      renderDiyLayers();
      renderDiyOverlay();
      renderDiyInspectors();
      scheduleDiyPreview(true);
    });
    list.appendChild(row);
  });
}

function handleSize(el) {
  if (el.type === "bar" || el.type === "sparkline" || el.type === "image" || el.type === "shape") {
    return [Math.max(30, el.width || 120), Math.max(20, el.height || 40)];
  }
  if (el.type === "arc") {
    const d = Math.min(420, (el.radius || 90) * 2);
    return [d, d];
  }
  if (el.type === "clock" && el.style === "analog") {
    const d = (el.radius || 64) * 2;
    return [d, d];
  }
  const fs = el.font_size || 28;
  return [Math.max(70, fs * 3.2), Math.max(28, fs * 1.25)];
}

function renderDiyOverlay() {
  const overlay = $("#diy-overlay");
  overlay.innerHTML = "";
  if (!state.diyLayout) return;

  $("#diy-guides").classList.toggle("hidden", !$("#diy-show-guides").checked);

  state.diyLayout.elements.forEach((el) => {
    if (el.visible === false) return;
    const [w, h] = handleSize(el);
    const box = document.createElement("div");
    box.className = "el-handle" + (el.id === state.selectedElemId ? " selected" : "");
    box.style.left = `${el.x}px`;
    box.style.top = `${el.y}px`;
    box.style.width = `${w}px`;
    box.style.height = `${h}px`;
    box.innerHTML = `<span class="el-tag">${elemSummary(el)} (${el.x}, ${el.y})</span>`;
    box.addEventListener("pointerdown", (ev) => {
      ev.preventDefault();
      state.selectedElemId = el.id;
      renderDiyLayers();
      renderDiyOverlay();
      renderDiyInspectors();
      const rect = $("#diy-canvas-wrap").getBoundingClientRect();
      state.drag = {
        elem: el,
        startX: ev.clientX,
        startY: ev.clientY,
        origX: el.x,
        origY: el.y,
        scale: 480 / rect.width,
      };
    });
    overlay.appendChild(box);
  });
}

window.addEventListener("pointermove", (ev) => {
  if (!state.drag) return;
  const { elem, startX, startY, origX, origY, scale } = state.drag;
  let nx = origX + (ev.clientX - startX) * scale;
  let ny = origY + (ev.clientY - startY) * scale;
  if ($("#diy-snap-grid").checked) {
    nx = Math.round(nx / 4) * 4;
    ny = Math.round(ny / 4) * 4;
  }
  if (Math.abs(nx - 240) <= 6) nx = 240;
  if (Math.abs(ny - 240) <= 6) ny = 240;
  elem.x = Math.max(10, Math.min(470, Math.round(nx)));
  elem.y = Math.max(10, Math.min(470, Math.round(ny)));
  $("#diy-cursor-coord").textContent = `坐标: X=${elem.x}, Y=${elem.y}`;
  renderDiyOverlay();
  const xInp = $("#insp-x");
  const yInp = $("#insp-y");
  if (xInp) xInp.value = elem.x;
  if (yInp) yInp.value = elem.y;
  scheduleDiyPreview(false);
});

window.addEventListener("pointerup", () => {
  if (!state.drag) return;
  state.drag = null;
  scheduleDiyPreview(true);
});

window.addEventListener("keydown", (ev) => {
  if (state.activeTab !== "diy") return;
  if (["INPUT", "SELECT", "TEXTAREA"].includes(document.activeElement?.tagName)) return;
  const el = getSelectedElement();
  if (!el) return;
  const step = ev.shiftKey ? 10 : 1;
  if (ev.key === "ArrowLeft") { el.x = Math.max(0, el.x - step); }
  else if (ev.key === "ArrowRight") { el.x = Math.min(480, el.x + step); }
  else if (ev.key === "ArrowUp") { el.y = Math.max(0, el.y - step); }
  else if (ev.key === "ArrowDown") { el.y = Math.min(480, el.y + step); }
  else return;
  ev.preventDefault();
  renderDiyOverlay();
  renderDiyInspectors();
  scheduleDiyPreview(false);
});

$("#diy-show-guides").addEventListener("change", renderDiyOverlay);

/* Inspector switching */
$$(".insp-tab").forEach((btn) => {
  btn.addEventListener("click", () => {
    $$(".insp-tab").forEach((b) => b.classList.toggle("active", b === btn));
    const isElem = btn.dataset.insp === "element";
    $("#diy-inspector-element").classList.toggle("hidden", !isElem);
    $("#diy-inspector-canvas").classList.toggle("hidden", isElem);
  });
});

function propField(label, html) {
  return `<div class="prop-group"><label>${label}</label>${html}</div>`;
}

function metricOptionsHtml(selected) {
  return state.metricSources
    .map((s) => `<option value="${s.id}" ${s.id === selected ? "selected" : ""}>${s.label} (${s.id})</option>`)
    .join("");
}

function assetOptionsHtml(selected, allowEmpty = false) {
  const opts = allowEmpty ? [`<option value="">无背景图</option>`] : [];
  state.assets.forEach((a) => {
    opts.push(`<option value="${a.path}" ${a.path === selected ? "selected" : ""}>${a.name}</option>`);
  });
  return opts.join("");
}

function renderDiyInspectors() {
  renderCanvasInspector();
  renderElementInspector();
}

function renderCanvasInspector() {
  const box = $("#diy-inspector-canvas");
  if (!state.diyLayout) { box.innerHTML = ""; return; }
  const c = state.diyLayout.canvas;
  box.innerHTML = `
    ${propField("背景底色", `<div class="color-pair"><input type="color" id="c-bg-color" value="${c.background_color}" /><input type="text" id="c-bg-hex" value="${c.background_color}" /></div>`)}
    ${propField("背景图片", `<div class="inline-actions"><select id="c-bg-img">${assetOptionsHtml(c.background_image || "", true)}</select><button type="button" class="btn btn-xs btn-ghost" id="c-bg-upload">上传</button></div>`)}
    ${propField(`背景图透明度 (${Math.round((c.background_opacity ?? 0.45) * 100)}%)`, `<input type="range" id="c-bg-op" min="0" max="1" step="0.05" value="${c.background_opacity ?? 0.45}" />`)}
    ${propField("圆屏表圈样式", `
      <select id="c-bezel-style">
        <option value="none" ${c.bezel_style === "none" ? "selected" : ""}>无边框</option>
        <option value="single" ${c.bezel_style === "single" ? "selected" : ""}>简约单环</option>
        <option value="double" ${c.bezel_style === "double" ? "selected" : ""}>双层表圈</option>
        <option value="ticks" ${c.bezel_style === "ticks" ? "selected" : ""}>仪表刻度环</option>
        <option value="neon" ${c.bezel_style === "neon" ? "selected" : ""}>霓虹发光环</option>
      </select>
    `)}
    ${propField("表圈颜色", `<div class="color-pair"><input type="color" id="c-bezel-color" value="${c.bezel_color}" /><input type="text" id="c-bezel-hex" value="${c.bezel_color}" /></div>`)}
    ${propField(`表圈宽度 (${c.bezel_width}px)`, `<input type="range" id="c-bezel-w" min="1" max="12" value="${c.bezel_width}" />`)}
    <label class="checkbox-inline"><input type="checkbox" id="c-clip" ${c.clip_circle ? "checked" : ""} /> 内容圆形安全区裁切</label>
  `;

  const bindCanvas = (sel, key, transform = (v) => v, evName = "input") => {
    box.querySelector(sel).addEventListener(evName, (e) => {
      c[key] = transform(e.target.type === "checkbox" ? e.target.checked : e.target.value);
      scheduleDiyPreview(false);
    });
  };
  bindCanvas("#c-bg-color", "background_color", (v) => { box.querySelector("#c-bg-hex").value = v; return v; });
  bindCanvas("#c-bg-hex", "background_color", (v) => v, "change");
  bindCanvas("#c-bg-img", "background_image", (v) => v || null, "change");
  bindCanvas("#c-bg-op", "background_opacity", Number);
  bindCanvas("#c-bezel-style", "bezel_style", (v) => v, "change");
  bindCanvas("#c-bezel-color", "bezel_color", (v) => { box.querySelector("#c-bezel-hex").value = v; return v; });
  bindCanvas("#c-bezel-hex", "bezel_color", (v) => v, "change");
  bindCanvas("#c-bezel-w", "bezel_width", Number);
  bindCanvas("#c-clip", "clip_circle", Boolean, "change");
  box.querySelector("#c-bg-upload").addEventListener("click", () => {
    triggerImageUpload((asset) => {
      c.background_image = asset.path;
      renderCanvasInspector();
      scheduleDiyPreview(true);
    });
  });
}

function renderElementInspector() {
  const box = $("#diy-inspector-element");
  const el = getSelectedElement();
  if (!el) {
    box.innerHTML = `<div class="hint">在画布或图层列表中选择一个元素以编辑其属性，或从左侧添加新组件。</div>`;
    return;
  }

  let extra = "";
  if (el.type === "text") {
    extra = `
      ${propField("文字内容", `<input type="text" data-k="text" value="${(el.text || "").replace(/"/g, "&quot;")}" />`)}
      <div class="prop-row-2">
        ${propField("字号", `<input type="number" data-k="font_size" min="10" max="110" value="${el.font_size || 20}" />`)}
        ${propField("字体", `<select data-k="font_style"><option value="mono_bold" ${el.font_style === "mono_bold" ? "selected" : ""}>等宽粗体</option><option value="mono" ${el.font_style === "mono" ? "selected" : ""}>等宽常规</option><option value="sans_bold" ${el.font_style === "sans_bold" ? "selected" : ""}>无衬线粗体</option><option value="sans" ${el.font_style === "sans" ? "selected" : ""}>无衬线常规</option></select>`)}
      </div>
      ${propField("文字颜色", `<input type="color" data-k="color" value="${el.color || "#7DCFFF"}" />`)}
      <label class="checkbox-inline"><input type="checkbox" data-k="bg_pill" ${el.bg_pill ? "checked" : ""} /> 胶囊标签背景</label>
    `;
  } else if (el.type === "metric") {
    extra = `
      ${propField("数据源", `<select data-k="source">${metricOptionsHtml(el.source)}</select>`)}
      ${propField("前缀标签（可选）", `<input type="text" data-k="prefix" value="${(el.prefix || "").replace(/"/g, "&quot;")}" placeholder="例如 CPU " />`)}
      <div class="prop-row-2">
        ${propField("主字号", `<input type="number" data-k="font_size" min="12" max="110" value="${el.font_size || 44}" />`)}
        ${propField("单位字号", `<input type="number" data-k="unit_size" min="8" max="64" value="${el.unit_size || 20}" />`)}
      </div>
      <div class="prop-row-2">
        ${propField("主文字色", `<input type="color" data-k="color" value="${el.color || "#F0F6FC"}" />`)}
        ${propField("强调/单位色", `<input type="color" data-k="accent_color" value="${el.accent_color || "#9ECE6A"}" />`)}
      </div>
      <label class="checkbox-inline"><input type="checkbox" data-k="show_unit" ${el.show_unit !== false ? "checked" : ""} /> 显示单位</label>
      <label class="checkbox-inline"><input type="checkbox" data-k="dynamic_color" ${el.dynamic_color ? "checked" : ""} /> 高温/高负载自动变色</label>
    `;
  } else if (el.type === "bar") {
    extra = `
      ${propField("数据源", `<select data-k="source">${metricOptionsHtml(el.source)}</select>`)}
      <div class="prop-row-2">
        ${propField("宽度", `<input type="number" data-k="width" min="30" max="400" value="${el.width || 200}" />`)}
        ${propField("高度", `<input type="number" data-k="height" min="4" max="36" value="${el.height || 10}" />`)}
      </div>
      <div class="prop-row-2">
        ${propField("填充色", `<input type="color" data-k="color" value="${el.color || "#9ECE6A"}" />`)}
        ${propField("轨道色", `<input type="color" data-k="track_color" value="${el.track_color || "#1B2A39"}" />`)}
      </div>
      <label class="checkbox-inline"><input type="checkbox" data-k="dynamic_color" ${el.dynamic_color ? "checked" : ""} /> 随负载/温度自动变色</label>
    `;
  } else if (el.type === "arc") {
    extra = `
      ${propField("数据源", `<select data-k="source">${metricOptionsHtml(el.source)}</select>`)}
      <div class="prop-row-2">
        ${propField("半径", `<input type="number" data-k="radius" min="24" max="220" value="${el.radius || 170}" />`)}
        ${propField("线宽", `<input type="number" data-k="thickness" min="3" max="36" value="${el.thickness || 14}" />`)}
      </div>
      <div class="prop-row-2">
        ${propField("起始角(°)", `<input type="number" data-k="start_angle" min="0" max="360" value="${el.start_angle ?? 135}" />`)}
        ${propField("扫过角(°)", `<input type="number" data-k="sweep_angle" min="15" max="360" value="${el.sweep_angle ?? 270}" />`)}
      </div>
      <div class="prop-row-2">
        ${propField("填充色", `<input type="color" data-k="color" value="${el.color || "#7DCFFF"}" />`)}
        ${propField("底轨色", `<input type="color" data-k="track_color" value="${el.track_color || "#1B2A39"}" />`)}
      </div>
      <label class="checkbox-inline"><input type="checkbox" data-k="dynamic_color" ${el.dynamic_color ? "checked" : ""} /> 随数值自动变色</label>
      <label class="checkbox-inline"><input type="checkbox" data-k="show_value" ${el.show_value ? "checked" : ""} /> 圆心显示数值</label>
    `;
  } else if (el.type === "sparkline") {
    extra = `
      ${propField("数据源", `<select data-k="source">${metricOptionsHtml(el.source)}</select>`)}
      <div class="prop-row-2">
        ${propField("宽度", `<input type="number" data-k="width" min="60" max="380" value="${el.width || 240}" />`)}
        ${propField("高度", `<input type="number" data-k="height" min="30" max="180" value="${el.height || 80}" />`)}
      </div>
      <div class="prop-row-2">
        ${propField("曲线色", `<input type="color" data-k="line_color" value="${el.line_color || "#9ECE6A"}" />`)}
        ${propField("填充色", `<input type="color" data-k="fill_color" value="${el.fill_color || "#244329"}" />`)}
      </div>
      <div class="prop-row-2">
        ${propField("框底色", `<input type="color" data-k="bg_color" value="${el.bg_color || "#101923"}" />`)}
        ${propField("边框色", `<input type="color" data-k="border_color" value="${el.border_color || "#26445A"}" />`)}
      </div>
    `;
  } else if (el.type === "image") {
    extra = `
      ${propField("图片素材", `<div class="inline-actions"><select data-k="path">${assetOptionsHtml(el.path || "")}</select><button type="button" class="btn btn-xs btn-ghost" id="insp-img-upload">上传</button></div>`)}
      <div class="prop-row-2">
        ${propField("宽度", `<input type="number" data-k="width" min="16" max="440" value="${el.width || 160}" />`)}
        ${propField("高度", `<input type="number" data-k="height" min="16" max="440" value="${el.height || 160}" />`)}
      </div>
      <label class="checkbox-inline"><input type="checkbox" data-k="keep_aspect" ${el.keep_aspect !== false ? "checked" : ""} /> 保持宽高比</label>
      <label class="checkbox-inline"><input type="checkbox" data-k="circular_mask" ${el.circular_mask ? "checked" : ""} /> 圆形头像裁切</label>
    `;
  } else if (el.type === "shape") {
    extra = `
      ${propField("形状类型", `<select data-k="shape"><option value="rect" ${el.shape === "rect" ? "selected" : ""}>圆角卡片</option><option value="line" ${el.shape === "line" ? "selected" : ""}>分割线</option><option value="circle" ${el.shape === "circle" ? "selected" : ""}>圆形</option></select>`)}
      <div class="prop-row-2">
        ${propField("宽 / 直径", `<input type="number" data-k="width" min="4" max="440" value="${el.width || 160}" />`)}
        ${propField("高度", `<input type="number" data-k="height" min="1" max="440" value="${el.height || 76}" />`)}
      </div>
      <div class="prop-row-2">
        ${propField("填充色", `<input type="color" data-k="fill_color" value="${el.fill_color || "#121C27"}" />`)}
        ${propField("边框色", `<input type="color" data-k="border_color" value="${el.border_color || "#2E4C63"}" />`)}
      </div>
      <div class="prop-row-2">
        ${propField("圆角", `<input type="number" data-k="radius" min="0" max="120" value="${el.radius ?? 12}" />`)}
        ${propField("边框粗细", `<input type="number" data-k="border_width" min="0" max="10" value="${el.border_width ?? 1}" />`)}
      </div>
    `;
  } else if (el.type === "clock") {
    extra = `
      ${propField("时钟风格", `<select data-k="style"><option value="digital" ${el.style === "digital" ? "selected" : ""}>数字时钟</option><option value="analog" ${el.style === "analog" ? "selected" : ""}>指针表盘</option></select>`)}
      <div class="prop-row-2">
        ${propField("字号(数字)", `<input type="number" data-k="font_size" min="14" max="90" value="${el.font_size || 36}" />`)}
        ${propField("半径(指针)", `<input type="number" data-k="radius" min="24" max="160" value="${el.radius || 64}" />`)}
      </div>
      <div class="prop-row-2">
        ${propField("主色", `<input type="color" data-k="color" value="${el.color || "#F0F6FC"}" />`)}
        ${propField("强调色", `<input type="color" data-k="accent_color" value="${el.accent_color || "#7DCFFF"}" />`)}
      </div>
      <label class="checkbox-inline"><input type="checkbox" data-k="show_seconds" ${el.show_seconds ? "checked" : ""} /> 显示秒</label>
    `;
  }

  box.innerHTML = `
    <div class="prop-row-2">
      ${propField("中心 X (0-480)", `<input type="number" id="insp-x" data-k="x" min="0" max="480" value="${el.x}" />`)}
      ${propField("中心 Y (0-480)", `<input type="number" id="insp-y" data-k="y" min="0" max="480" value="${el.y}" />`)}
    </div>
    <div class="inline-actions">
      <button type="button" class="btn btn-xs btn-ghost" id="btn-center-h">水平居中</button>
      <button type="button" class="btn btn-xs btn-ghost" id="btn-center-v">垂直居中</button>
    </div>
    ${propField(`不透明度 (${Math.round((el.opacity ?? 1) * 100)}%)`, `<input type="range" data-k="opacity" min="0.1" max="1" step="0.05" value="${el.opacity ?? 1}" />`)}
    ${extra}
  `;

  box.querySelector("#btn-center-h").addEventListener("click", () => {
    el.x = 240;
    box.querySelector("#insp-x").value = 240;
    renderDiyOverlay();
    scheduleDiyPreview(true);
  });
  box.querySelector("#btn-center-v").addEventListener("click", () => {
    el.y = 240;
    box.querySelector("#insp-y").value = 240;
    renderDiyOverlay();
    scheduleDiyPreview(true);
  });

  const uploadBtn = box.querySelector("#insp-img-upload");
  if (uploadBtn) {
    uploadBtn.addEventListener("click", () => {
      triggerImageUpload((asset) => {
        el.path = asset.path;
        renderElementInspector();
        scheduleDiyPreview(true);
      });
    });
  }

  box.querySelectorAll("[data-k]").forEach((inp) => {
    const key = inp.dataset.k;
    const handler = () => {
      if (inp.type === "checkbox") {
        el[key] = inp.checked;
      } else if (inp.type === "number" || inp.type === "range") {
        el[key] = Number(inp.value);
      } else {
        el[key] = inp.value;
      }
      renderDiyLayers();
      renderDiyOverlay();
      scheduleDiyPreview(false);
    };
    inp.addEventListener(inp.tagName === "SELECT" || inp.type === "checkbox" ? "change" : "input", handler);
  });
}

/* Simulation controls */
$("#diy-sim-mode").addEventListener("change", (e) => {
  $("#diy-sim-panel").classList.toggle("hidden", !e.target.checked);
  scheduleDiyPreview(true);
});

[
  ["#sim-cpu-load", "#sim-cpu-load-v", "%"],
  ["#sim-cpu-temp", "#sim-cpu-temp-v", "°C"],
  ["#sim-gpu-load", "#sim-gpu-load-v", "%"],
  ["#sim-gpu-temp", "#sim-gpu-temp-v", "°C"],
  ["#sim-ram", "#sim-ram-v", "%"],
].forEach(([sel, out, unit]) => {
  $(sel).addEventListener("input", () => {
    $(out).textContent = $(sel).value + unit;
    scheduleDiyPreview(false);
  });
});

function scheduleDiyPreview(immediate) {
  if (state.diyPreviewTimer) clearTimeout(state.diyPreviewTimer);
  state.diyPreviewTimer = setTimeout(fetchDiyPreview, immediate ? 20 : 120);
}

async function fetchDiyPreview() {
  if (!state.diyLayout) return;
  const payload = { layout: state.diyLayout };
  if ($("#diy-sim-mode").checked) {
    payload.metrics = {
      cpu_load: Number($("#sim-cpu-load").value),
      cpu_temp: Number($("#sim-cpu-temp").value),
      gpu_load: Number($("#sim-gpu-load").value),
      gpu_temp: Number($("#sim-gpu-temp").value),
      ram_percent: Number($("#sim-ram").value),
      ram_used_gb: Number(($("#sim-ram").value * 0.32).toFixed(1)),
      gpu_power_w: Math.round(40 + Number($("#sim-gpu-load").value) * 2.4),
      cpu_power_w: Math.round(20 + Number($("#sim-cpu-load").value) * 1.1),
      pump_rpm: 2650,
      cpu_clock_mhz: 4850,
    };
  }
  try {
    const res = await fetch("/api/preview/custom", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    if (!res.ok) return;
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    if (state.diyPreviewUrl) URL.revokeObjectURL(state.diyPreviewUrl);
    state.diyPreviewUrl = url;
    $("#diy-preview-img").src = url;
  } catch (err) {
    console.warn("DIY preview failed", err);
  }
}

async function saveDiyLayout(applyNow) {
  if (!state.diyLayout) return;
  state.diyLayout.name = ($("#diy-layout-name").value || state.diyLayout.name || "我的 DIY 布局").trim();
  try {
    const res = await apiJson("/api/layouts", {
      method: "POST",
      body: JSON.stringify({ layout: state.diyLayout, apply: applyNow }),
    });
    state.diyLayout = res.layout;
    if (res.config) state.config = res.config;
    await reloadState(false);
    openLayoutInDiy(res.layout);
    toast(applyNow ? `已保存「${res.layout.name}」并应用到水冷屏！` : `已保存布局「${res.layout.name}」`);
  } catch (err) {
    toast(`保存 DIY 布局失败：${err.message}`, true);
  }
}

$("#btn-diy-save").addEventListener("click", () => saveDiyLayout(false));
$("#btn-diy-apply").addEventListener("click", () => saveDiyLayout(true));

$("#btn-diy-export").addEventListener("click", () => {
  if (!state.diyLayout) return;
  const blob = new Blob([JSON.stringify(state.diyLayout, null, 2)], { type: "application/json" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = `${state.diyLayout.id || "diy-layout"}.json`;
  a.click();
  URL.revokeObjectURL(a.href);
});

$("#btn-diy-import").addEventListener("click", () => $("#diy-import-file").click());
$("#diy-import-file").addEventListener("change", (e) => {
  const file = e.target.files[0];
  if (!file) return;
  const reader = new FileReader();
  reader.onload = () => {
    try {
      const parsed = JSON.parse(reader.result);
      openLayoutInDiy(parsed);
      toast("已导入 JSON 布局，点击保存即可持久化");
    } catch (err) {
      toast(`JSON 解析失败：${err.message}`, true);
    }
  };
  reader.readAsText(file);
  e.target.value = "";
});

/* ==================== Bootstrap & Polling ==================== */
async function reloadState(initDiy = true) {
  const data = await apiJson("/api/state");
  state.config = data.config;
  state.presets = data.presets;
  state.layouts = data.layouts;
  state.metricSources = data.metric_sources;
  state.assets = data.assets;
  state.services = data.services;
  state.hardware = data.hardware;
  state.metrics = data.metrics;

  renderTopbar();
  renderPresetsTab();
  populateConfigForms();
  renderServiceTab();
  refreshLivePreview();

  if (initDiy) {
    const activeCustom = state.layouts.find((l) => l.id === state.config.custom_layout) || state.layouts[0];
    if (activeCustom) {
      openLayoutInDiy(activeCustom);
    } else {
      const tpl = await apiJson("/api/template/starter");
      openLayoutInDiy(tpl.layout);
    }
  } else {
    syncDiyLayoutSelect();
  }
}

async function pollLive() {
  try {
    const health = await apiJson("/api/health");
    state.metrics = health.metrics || state.metrics;
    if (health.lcd_service) {
      state.services["sama-xw360w-lcd.service"] = health.lcd_service;
    }
    renderTopbar();
    if (state.activeTab === "presets") {
      refreshLivePreview();
    } else if (state.activeTab === "diy" && !$("#diy-sim-mode").checked && !state.drag) {
      fetchDiyPreview();
    }
  } catch {
    // Ignore transient poll errors
  }
}

reloadState(true)
  .then(() => {
    const tabParam = new URLSearchParams(window.location.search).get("tab");
    if (tabParam && ["presets", "diy", "display", "service"].includes(tabParam)) {
      switchTab(tabParam);
    }
  })
  .catch((err) => toast(`初始化加载失败：${err.message}`, true));
setInterval(pollLive, 2500);

let closeNotified = false;
function notifyUiClosed() {
  if (closeNotified) return;
  closeNotified = true;
  if (navigator.sendBeacon) {
    navigator.sendBeacon("/api/ui-closed", "{}");
  }
}
window.addEventListener("pagehide", notifyUiClosed);
window.addEventListener("beforeunload", notifyUiClosed);
