/* IPTV-API 面板前端（原生 JS，无外部依赖） */
const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

const ui = {
  schema: null,
  files: null,
  currentFile: "subscribe",
  currentLog: "log",
  state: null,
  logTimer: null,
  stateTimer: null,
  activeTab: "overview",
  booted: false,
};

const KEY_LABELS = {
  open_update: "总开关：允许更新",
  speed_test_mode: "测速模式",
  performance_mode: "性能模式",
  output_urls_limit: "每频道保留线路数",
  output_tier_mode: "分档输出方案",
  tier_uhd_resolution: "超清档最低分辨率",
  tier_hd_resolution: "高清档最低分辨率",
  cctv_health_check: "央视频线路可用性检测",
  cctv_cache_mb: "央视频分片缓存（MB）",
  whitelist_first: "白名单始终置顶",
  min_resolution: "最低分辨率",
  max_resolution: "最高分辨率",
  min_speed: "最低速率",
  sort_by: "结果排序优先级",
  ipv_type: "接口协议类型",
  ipv_type_prefer: "协议偏好",
  location: "接口归属地偏好",
  isp: "运营商偏好",
  update_mode: "定时模式",
  update_cron: "定时 Cron 表达式",
  update_interval: "定时间隔（小时）",
  update_times: "定时时间点（HH:MM）",
  open_epg: "启用 EPG 节目单",
  open_update_time: "显示更新时间",
  open_url_info: "在 URL 后附带说明",
  open_rtmp: "启用 RTMP 推流",
  open_supply: "接口不足时补偿",
  open_stream_screenshot: "自动截取播放画面",
  open_realtime_write: "实时写入结果文件",
  update_startup: "启动时立即更新",
  source_file: "频道模板路径",
  public_url: "对外访问地址",
  open_local: "启用本地源",
  open_subscribe: "启用订阅源",
  open_history: "使用历史结果",
  open_filter_resolution: "按分辨率过滤",
  open_filter_speed: "按速率过滤",
  open_filter_ad: "过滤广告/占位源",
  open_full_speed_test: "全量测速",
  open_auto_disable_source: "自动停用失效源",
  open_subscribe_epg: "自动提取订阅源 EPG",
  open_unmatch_category: "未匹配频道单独分类",
  open_empty_category: "保留空频道分类",
  speed_test_timeout: "单接口测速超时（秒）",
  request_timeout: "请求超时（秒）",
  open_headers: "使用 M3U 内置请求头",
  user_agent: "全局 User-Agent",
  http_proxy: "拉取订阅/EPG 用的代理",
  cdn_url: "CDN 代理地址",
  logo_url: "台标库地址",
  open_subscribe_logo: "优先用源自带台标",
  local_num: "优先本地源条数",
  subscribe_num: "优先订阅源条数",
  origin_type_prefer: "来源偏好排序",
  speed_test_filter_host: "同 Host 共用测速结果",
  speed_test_target: "快速测速目标数",
  quick_test_target: "快速测速目标数（别名）",
  stream_screenshot_timeout: "截图超时（秒）",
  stream_screenshot_width: "截图宽度（像素）",
  rtmp_idle_timeout: "RTMP 空闲停止（秒）",
  rtmp_max_streams: "RTMP 最大并发数",
  rtmp_transcode_mode: "RTMP 转码模式",
  resolution_speed_map: "分辨率-速率映射",
  time_zone: "时区",
  update_time_position: "更新时间显示位置",
  language: "界面语言",
  urls_limit: "每源最多保留线路数",
  open_m3u_result: "生成 M3U 结果文件",
  open_request: "使用请求头伪装",
  open_use_cache: "使用缓存",
  public_scheme: "对外协议（http/https）",
  public_domain: "对外域名/地址回退",
  logo_type: "台标图片格式",
  stream_screenshot_width: "截图宽度（像素）",
  stream_screenshot_timeout: "截图超时（秒）",
  rtmp_idle_timeout: "RTMP 空闲停止（秒）",
  rtmp_max_streams: "RTMP 最大并发数",
  rtmp_transcode_mode: "RTMP 转码模式",
  cctv_cache_mb: "央视频分片缓存（MB）",
  cctv_health_check: "央视频线路可用性检测",
  whitelist_first: "白名单始终置顶",
};

const ENUM_LABELS = {
  ipv_type: { all: "自动（IPv4/IPv6）", ipv4: "仅 IPv4", ipv6: "仅 IPv6" },
  speed_test_mode: { quick: "快速测速", full: "全量测速" },
  output_tier_mode: { off: "不启用（原样合并）", lines: "三档做线路", suffix: "频道名分档", group: "分组分档" },
  performance_mode: { auto: "自动", powersave: "省电", balance: "平衡", fast: "高速" },
  update_mode: { interval: "按间隔小时", time: "按每天时间点", cron: "Cron 表达式" },
};

const SCHEME_OPTIONS = [
  {
    value: "off",
    title: "不启用",
    tag: "默认",
    desc: "不启用分档，保持原样合并，频道下保留所有线路。",
    preview: "CCTV-1 → 原样输出，不改动播放列表结构",
  },
  {
    value: "lines",
    title: "三档做线路",
    tag: "同频道",
    desc: "频道名不变，同一频道最多 3 条线路：超清 / 高清 / 标清。线路由本机代理接管，输出 /live/<频道>/uhd|hd|sd.m3u8，不暴露上游原始地址；每档带同档位备用源池，播放中分片失败自动在同档切换。有分档时按真实档位取线，缺档用其余最佳线路补齐；保留高清 / 标清档，不受最低分辨率过滤限制。",
    preview: "CCTV-1 → 线路1 超清 · 线路2 高清 · 线路3 标清",
  },
  {
    value: "suffix",
    title: "频道名分档",
    tag: "推荐",
    desc: "每个档位生成一个频道条目，切换线路时不会混到别的清晰度。",
    preview: "CCTV-1 [超清] · CCTV-1 [高清] · CCTV-1 [标清]",
  },
  {
    value: "group",
    title: "分组分档",
    tag: "保持频道名",
    desc: "频道名不变，按原分组拆成超清 / 高清 / 标清三个分组，EPG 匹配最稳。",
    preview: "央视·超清 / 央视·高清 / 央视·标清",
  },
];

const SCHEME_KEYS = ["tier_uhd_resolution", "tier_hd_resolution", "output_urls_limit"];

const CONFIG_SECTIONS = [
  {
    title: "更新与节目单",
    desc: "自动更新频率、启动更新与 EPG。",
    keys: ["open_update", "update_mode", "update_cron", "update_interval", "update_times", "update_startup", "open_epg", "open_update_time"],
  },
  {
    title: "线路筛选与测速",
    desc: "测速模式、并发和清晰度/速度门槛。",
    keys: ["open_speed_test", "speed_test_mode", "open_full_speed_test", "performance_mode", "min_speed", "min_resolution", "max_resolution", "open_filter_resolution", "open_filter_speed", "open_supply"],
  },
  {
    title: "来源与接入",
    desc: "协议类型、来源开关和对外访问地址。",
    keys: ["ipv_type", "sort_by", "open_local", "open_subscribe", "public_url", "open_url_info"],
  },
  {
    title: "央视频网关",
    desc: "内嵌网关的缓存和更新时可用性检测。",
    keys: ["cctv_health_check", "cctv_cache_mb"],
  },
];

// 旧版兼容项和纯兼容占位项不直接展示，避免设置页堆满无效开关。
const HIDDEN_CONFIG_KEYS = new Set([
  "open_rtmp", "open_stream_screenshot", "stream_screenshot_timeout", "stream_screenshot_width",
  "rtmp_idle_timeout", "rtmp_max_streams", "rtmp_transcode_mode", "open_realtime_write",
  "open_request", "open_use_cache", "open_subscribe_epg", "open_unmatch_category",
  "open_empty_category", "urls_limit", "language", "public_scheme", "public_domain",
  "cdn_url", "local_num", "subscribe_num", "open_auto_disable_source", "open_subscribe_logo",
  "logo_type", "open_headers", "open_filter_ad", "speed_test_timeout", "request_timeout",
  "speed_test_filter_host", "speed_test_target", "quick_test_target", "speed_test_limit",
  "resolution_speed_map", "open_m3u_result", "whitelist_first", "location", "isp",
  "source_file", "final_file", "time_zone", "service_port", "open_service",
]);

let schemeMode = "off";

const LOG_NAMES = { log: "运行日志", result: "结果日志", speed: "测速日志", unmatch: "未匹配频道" };

/* ---------------- 基础工具 ---------------- */
function showToast(message, isError = false) {
  const el = $("#toast");
  el.textContent = message;
  el.classList.toggle("err", !!isError);
  el.classList.add("show");
  clearTimeout(showToast._timer);
  showToast._timer = setTimeout(() => el.classList.remove("show"), 2600);
}

function fmtTime(ts) {
  if (!ts) return "—";
  const d = new Date(ts * 1000);
  return d.toLocaleString("zh-CN", { hour12: false });
}

function fmtAgo(ts) {
  if (!ts) return "";
  const diff = Math.max(0, Date.now() / 1000 - ts);
  if (diff < 60) return "刚刚";
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
  return `${Math.floor(diff / 86400)} 天前`;
}

function fmtDuration(sec) {
  if (sec === null || sec === undefined) return "—";
  sec = Math.max(0, Math.floor(sec));
  if (sec < 60) return `${sec} 秒`;
  if (sec < 3600) return `${Math.floor(sec / 60)} 分 ${sec % 60} 秒`;
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  return `${h} 小时 ${m} 分`;
}

function fmtBytes(n) {
  if (n === null || n === undefined) return "—";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

function esc(text) {
  return String(text ?? "").replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

async function api(path, options = {}) {
  const opts = { method: "GET", ...options, headers: { "Content-Type": "application/json", ...(options.headers || {}) } };
  if (opts.body && typeof opts.body !== "string") opts.body = JSON.stringify(opts.body);
  let res;
  try {
    res = await fetch(path, opts);
  } catch (err) {
    return { ok: false, status: 0, error: "网络错误，无法连接面板" };
  }
  let data = {};
  try { data = await res.json(); } catch (err) { /* ignore */ }
  if (res.status === 401 && path !== "/api/login") {
    showLogin();
    return { ok: false, status: 401, error: "登录已失效，请重新登录" };
  }
  return { status: res.status, ...data };
}

/* ---------------- 登录 / 界面切换 ---------------- */
function showLogin() {
  clearInterval(ui.stateTimer);
  clearInterval(ui.logTimer);
  ui.stateTimer = null;
  ui.logTimer = null;
  $("#appView").classList.add("hidden");
  $("#loginView").classList.remove("hidden");
  setTimeout(() => $("#loginPassword").focus(), 50);
}

function showApp() {
  $("#loginView").classList.add("hidden");
  $("#appView").classList.remove("hidden");
  if (!ui.booted) {
    ui.booted = true;
    boot();
  }
}

$("#loginForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const password = $("#loginPassword").value;
  const res = await api("/api/login", { method: "POST", body: { password } });
  if (res.ok) {
    $("#loginPassword").value = "";
    $("#loginError").textContent = "";
    showApp();
    refreshState();
  } else {
    $("#loginError").textContent = res.error || "登录失败";
  }
});

$("#logoutBtn").addEventListener("click", async () => {
  await api("/api/logout", { method: "POST" });
  showLogin();
});

/* ---------------- 导航 ---------------- */
function switchTab(name) {
  ui.activeTab = name;
  $$("#tabs button").forEach((b) => b.classList.toggle("active", b.dataset.tab === name));
  $$("section.tab-panel").forEach((p) => p.classList.toggle("active", p.id === `tab-${name}`));
  if (name === "ysp" && window.YspPanel) window.YspPanel.onShow();
  if (name === "config" && !ui.schema) loadConfig();
  if (name === "files" && !ui.files) initFiles();
  if (name === "logs") loadLog();
  if (name === "overview") refreshState();
}

$("#tabs").addEventListener("click", (e) => {
  const btn = e.target.closest("button[data-tab]");
  if (btn) switchTab(btn.dataset.tab);
});

/* ---------------- 概览 ---------------- */
function statusMeta(state) {
  const run = state.run_state || {};
  const main = state.runtime?.processes?.main;
  if (main && !main.alive && run.status !== "running") {
    return { cls: "bad", pill: "更新进程已停止", title: "更新进程未运行" };
  }
  if (run.status === "running") return { cls: "busy", pill: "正在更新…", title: "正在采集与测速…" };
  if (run.status === "completed") return { cls: "ok", pill: "运行正常", title: "上次更新成功" };
  if (run.status === "completed_empty") return { cls: "busy", pill: "更新完成·无结果", title: "上次更新没有拿到可用结果" };
  if (run.status === "failed") return { cls: "bad", pill: "更新失败", title: "上次更新失败" };
  if (main && !main.alive) return { cls: "bad", pill: "进程异常", title: "更新进程未在运行" };
  return { cls: "", pill: "尚未运行", title: "还没有运行过更新" };
}

function renderState(state) {
  ui.state = state;
  const pill = $("#statusPill");
  const meta = statusMeta(state);
  pill.textContent = meta.pill;
  pill.className = `pill ${meta.cls}`;
  $("#verText").textContent = `v${state.version || "?"} · 面板与播放接口已就绪`;

  const run = state.run_state || {};
  $("#heroTitle").textContent = meta.title;
  const bits = [];
  if (run.status === "completed" || run.status === "completed_empty") {
    bits.push(`完成于 ${fmtTime(run.updated_at)}`);
  } else if (run.status === "running") {
    bits.push(`开始于 ${fmtTime(run.started_at)}（${fmtDuration(Date.now() / 1000 - (run.started_at || 0))}）`);
  } else if (run.status === "failed") {
    bits.push(`失败于 ${fmtTime(run.updated_at)}`);
  } else {
    bits.push("点击「立即更新」开始第一次采集");
  }
  if (run.duration_seconds) bits.push(`耗时 ${fmtDuration(run.duration_seconds)}`);
  if (run.status === "completed_empty" && run.message) bits.push(run.message);
  $("#heroSub").textContent = bits.join(" · ");

  const result = state.result || {};
  $("#statGroups").textContent = result.exists ? `${result.groups} 组` : "—";
  $("#statChannels").textContent = result.exists ? `${result.channels} 个频道` : "暂无结果文件";
  $("#statUrls").textContent = result.exists ? `${result.urls} 条` : "—";
  $("#statSize").textContent = result.exists
    ? `${fmtBytes(result.size)} · ${fmtAgo(result.mtime)}`
    : "等待首次更新";
  const res = state.resources || {};
  $("#statCpu").textContent = res.cpu_percent === null || res.cpu_percent === undefined ? "—" : `${res.cpu_percent}%`;
  $("#statMem").textContent = res.mem_bytes === null || res.mem_bytes === undefined
    ? "—" : `${(res.mem_bytes / 1024 / 1024).toFixed(0)} MB`;
  $("#statMemLimit").textContent = res.mem_limit
    ? `上限 ${(res.mem_limit / 1024 / 1024 / 1024).toFixed(1)} GB` : "无限制";

  const links = state.links || {};
  ["linkM3u", "linkTxt", "linkEpg", "linkCctvM3u", "linkCctvPlaylist", "linkCctvHealth", "linkCctvDiag"].forEach((id, idx) => {
    const key = ["m3u", "txt", "epg", "cctv_m3u", "cctv_playlist", "cctv_health", "cctv_diag"][idx];
    $(`#${id}`).textContent = links[key] || "—";
  });

  const procs = state.runtime?.processes || {};
  const names = { main: "更新进程", service: "Web 服务", nginx: "Nginx 反代", ysp: "央视频网关" };
  $("#procList").innerHTML = Object.entries(names).filter(([key]) => procs[key]).map(([key, label]) => {
    const p = procs[key] || {};
    const alive = !!p.alive;
    const up = p.started_at ? `已运行 ${fmtDuration(Date.now() / 1000 - p.started_at)}` : "";
    const pid = p.pid ? `PID ${p.pid}` : "未运行";
    const restarts = p.restarts ? ` · 自动重启 ${p.restarts} 次` : "";
    return `<div class="proc-row">
      <span class="dot ${alive ? "on" : "off"}"></span>
      <span class="proc-name">${label}</span>
      <span class="proc-meta">${pid}${up ? " · " + up : ""}${restarts}</span>
    </div>`;
  }).join("");

  const events = state.runtime?.events || [];
  $("#eventList").innerHTML = events.length
    ? events.slice(0, 12).map((ev) => `<li><span class="t">${fmtTime(ev.time).split(" ")[1] || ""}</span><span>${esc(ev.text)}</span></li>`).join("")
    : `<li class="small muted">暂无事件</li>`;
}

async function refreshState() {
  const res = await api("/api/state");
  if (res.ok) renderState(res);
}

$("#refreshBtn").addEventListener("click", async () => {
  await refreshState();
  showToast("已刷新");
});

$("#updateBtn").addEventListener("click", async (e) => {
  const btn = e.currentTarget;
  btn.disabled = true;
  try {
    const res = await api("/api/update", { method: "POST" });
    if (res.ok) {
      showToast(res.message || "已开始更新");
      setTimeout(refreshState, 800);
      switchTab("overview");
    } else {
      showToast(res.error || "操作失败", true);
    }
  } finally {
    btn.disabled = false;
  }
});

$("#restartBtn").addEventListener("click", async (e) => {
  if (!confirm("重启更新进程与 Web 服务？如果开启了「启动时立即更新」，会立即开始一次更新。")) return;
  const btn = e.currentTarget;
  btn.disabled = true;
  try {
    const res = await api("/api/restart", { method: "POST" });
    showToast(res.ok ? (res.message || "服务已重启") : (res.error || "重启失败"), !res.ok);
    setTimeout(refreshState, 800);
  } finally {
    btn.disabled = false;
  }
});

/* 复制按钮 */
document.addEventListener("click", async (e) => {
  const btn = e.target.closest("[data-copy]");
  if (!btn) return;
  const text = $(`#${btn.dataset.copy}`).textContent.trim();
  if (!text || text === "—") return;
  try {
    await navigator.clipboard.writeText(text);
    showToast("已复制");
  } catch (err) {
    const ta = document.createElement("textarea");
    ta.value = text;
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand("copy"); showToast("已复制"); } catch (e2) { showToast("复制失败，请手动选中", true); }
    ta.remove();
  }
});

/* ---------------- 配置 ---------------- */
async function loadConfig() {
  const res = await api("/api/config");
  if (!res.ok) return showToast(res.error || "加载配置失败", true);
  ui.schema = res;
  renderConfig();
}

function fieldControl(item) {
  const wrap = document.createElement("div");
  wrap.className = "field";
  wrap.dataset.key = item.key;

  const head = document.createElement("div");
  head.className = "field-head";
  const label = document.createElement("span");
  label.className = "field-label";
  label.textContent = KEY_LABELS[item.key] || item.key;
  const code = document.createElement("code");
  code.className = "field-key";
  code.textContent = item.key;
  const tag = document.createElement("span");
  tag.className = "changed-tag";
  tag.textContent = "已修改";
  head.append(label, code, tag);

  const control = document.createElement("div");
  control.className = "field-control";

  if (item.kind === "boolean") {
    const toggle = document.createElement("label");
    toggle.className = "toggle";
    const input = document.createElement("input");
    input.type = "checkbox";
    input.checked = String(item.value).toLowerCase() === "true";
    const slider = document.createElement("span");
    slider.className = "slider";
    toggle.append(input, slider);
    control.appendChild(toggle);
  } else if (item.kind === "enum") {
    const select = document.createElement("select");
    const modeLabels = {
      interval: "interval（按间隔小时）",
      time: "time（按每天时间点）",
      cron: "cron（Cron 表达式）",
    };
    item.choices.forEach((choice) => {
      const opt = document.createElement("option");
      opt.value = choice;
      opt.textContent = item.key === "update_mode"
        ? (modeLabels[choice] || choice)
        : (ENUM_LABELS[item.key]?.[choice] || choice);
      if (choice === item.value) opt.selected = true;
      select.appendChild(opt);
    });
    control.appendChild(select);
  } else if (item.kind === "multi") {
    const chips = document.createElement("div");
    chips.className = "chips";
    const selected = new Set(String(item.value || "").split(",").map((s) => s.trim()).filter(Boolean));
    item.choices.forEach((choice) => {
      const chip = document.createElement("label");
      chip.className = "chip" + (selected.has(choice) ? " on" : "");
      const input = document.createElement("input");
      input.type = "checkbox";
      input.value = choice;
      input.checked = selected.has(choice);
      input.addEventListener("change", () => chip.classList.toggle("on", input.checked));
      chip.append(input, document.createTextNode(choice));
      chips.appendChild(chip);
    });
    control.appendChild(chips);
  } else if (item.kind === "int" || item.kind === "float") {
    const numWrap = document.createElement("div");
    numWrap.className = "num-wrap";
    const input = document.createElement("input");
    input.type = "number";
    input.inputMode = item.kind === "int" ? "numeric" : "decimal";
    input.step = item.kind === "int" ? "1" : "0.1";
    input.value = item.value;
    numWrap.appendChild(input);
    if (item.unit) {
      const unit = document.createElement("span");
      unit.className = "small muted";
      unit.textContent = item.unit;
      numWrap.appendChild(unit);
    }
    control.appendChild(numWrap);
  } else {
    const input = document.createElement("input");
    input.type = "text";
    input.value = item.value;
    input.spellcheck = false;
    control.appendChild(input);
  }

  const desc = document.createElement("div");
  desc.className = "field-desc";
  desc.textContent = item.desc || "";

  wrap.append(head, control, desc);
  if (String(item.value) !== String(item.default)) wrap.classList.add("changed");

  wrap.addEventListener("input", () => updateFieldChanged(wrap, item));
  wrap.addEventListener("change", () => updateFieldChanged(wrap, item));
  return wrap;
}

function readField(wrap, item) {
  if (item.kind === "boolean") return wrap.querySelector('input[type="checkbox"]').checked ? "True" : "False";
  if (item.kind === "enum") return wrap.querySelector("select").value;
  if (item.kind === "multi") {
    return $$(".chip input:checked", wrap).map((i) => i.value).join(",");
  }
  return wrap.querySelector("input").value.trim();
}

function updateFieldChanged(wrap, item) {
  wrap.classList.toggle("changed", readField(wrap, item) !== String(item.default));
}

function applyUpdateModeVisibility() {
  const modeField = $('#tab-config .field[data-key="update_mode"]');
  if (!modeField) return;
  const modeItem = (ui.schema.items || []).find((i) => i.key === "update_mode");
  const mode = readField(modeField, modeItem);
  const toggle = (key, visible) => {
    const el = $('#tab-config .field[data-key="' + key + '"]');
    if (el) {
      el.hidden = !visible;
      el.style.display = visible ? "" : "none";
    }
  };
  toggle("update_cron", mode === "cron");
  toggle("update_interval", mode === "interval");
  toggle("update_times", mode === "time");
}

function renderSchemePicker() {
  const picker = $("#schemePicker");
  if (!picker) return;
  const schema = ui.schema;
  const saved = (schema.items.find((i) => i.key === "output_tier_mode") || {}).value || "off";
  picker.innerHTML = "";
  SCHEME_OPTIONS.forEach((opt) => {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "scheme-option" + (schemeMode === opt.value ? " on" : "");
    btn.dataset.scheme = opt.value;
    btn.innerHTML = `<span class="scheme-radio"></span>
      <span class="scheme-body">
        <span class="scheme-title">${esc(opt.title)} <em>${esc(opt.tag)}</em></span>
        <span class="scheme-desc">${esc(opt.desc)}</span>
        <span class="scheme-preview mono">${esc(opt.preview)}</span>
      </span>`;
    btn.addEventListener("click", () => {
      schemeMode = opt.value;
      renderSchemePicker();
      updateSchemeHint(saved);
    });
    picker.appendChild(btn);
  });
  updateSchemeHint(saved);
}

function updateSchemeHint(saved) {
  const hint = $("#schemeHint");
  const badge = $("#schemeActive");
  const label = ENUM_LABELS.output_tier_mode[schemeMode] || schemeMode;
  if (badge) {
    const changed = schemeMode !== saved;
    badge.textContent = changed ? `待保存：${label}` : `当前生效：${label}`;
    badge.className = "pill " + (changed ? "busy" : "ok");
  }
  if (hint) {
    const hints = {
      off: "不启用分档：保持原样合并，不改动旧播放列表结构。",
      lines: "三档做线路：频道名不变，同一频道最多 3 条代理线路（/live/<频道>/uhd|hd|sd.m3u8）；线路由本机代理接管并带同档位备用源池，分片失败自动同档切换；有分档按超清 / 高清 / 标清排序，缺档用其余最佳线路补齐；保留高清 / 标清档，不受最低分辨率过滤限制。",
      suffix: "频道名分档：每个档位一个频道条目，切换线路时不会混到别的清晰度。",
      group: "分组分档：频道名不变，按档位拆成独立分组，EPG 匹配最稳。",
    };
    hint.textContent = hints[schemeMode] || hints.off;
  }
}

function renderConfig() {
  const schema = ui.schema;
  const schemeFields = $("#schemeFields");
  const sectionsWrap = $("#configSections");
  const advWrap = $("#advancedFields");
  if (!schemeFields || !sectionsWrap || !advWrap) return;
  schemeFields.innerHTML = "";
  sectionsWrap.innerHTML = "";
  advWrap.innerHTML = "";
  const byKey = new Map(schema.items.map((i) => [i.key, i]));
  schemeMode = ((byKey.get("output_tier_mode") || {}).value) || "off";
  renderSchemePicker();
  SCHEME_KEYS.forEach((key) => {
    if (byKey.has(key)) schemeFields.appendChild(fieldControl(byKey.get(key)));
  });

  const used = new Set(["output_tier_mode", ...SCHEME_KEYS]);
  CONFIG_SECTIONS.forEach((section) => {
    const keys = section.keys.filter((key) => byKey.has(key));
    if (!keys.length) return;
    const card = document.createElement("div");
    card.className = "card config-section";
    const head = document.createElement("div");
    head.className = "card-head";
    head.innerHTML = `<div><h2>${esc(section.title)}</h2><div class="small muted">${esc(section.desc)}</div></div>`;
    const body = document.createElement("div");
    keys.forEach((key) => {
      used.add(key);
      body.appendChild(fieldControl(byKey.get(key)));
    });
    card.append(head, body);
    sectionsWrap.appendChild(card);
  });

  schema.items.forEach((item) => {
    if (used.has(item.key) || HIDDEN_CONFIG_KEYS.has(item.key)) return;
    advWrap.appendChild(fieldControl(item));
  });
  const advCount = advWrap.children.length;

  const modeField = sectionsWrap.querySelector('.field[data-key="update_mode"]');
  if (modeField) {
    const modeSelect = modeField.querySelector("select");
    if (modeSelect) modeSelect.addEventListener("change", applyUpdateModeVisibility);
  }
  applyUpdateModeVisibility();
  $("#advancedBox").querySelector("summary").textContent = `展开更多高级配置（旧版兼容，共 ${advCount} 项）`;
  $("#advancedBox").hidden = advCount === 0;
  const tmpl = $("#templatePathHint");
  if (tmpl) tmpl.textContent = schema.template_path || "";
}

function collectConfigValues() {
  const values = { output_tier_mode: schemeMode };
  $$("#tab-config .field").forEach((wrap) => {
    const key = wrap.dataset.key;
    const item = ui.schema.items.find((i) => i.key === key);
    if (item) values[key] = readField(wrap, item);
  });
  return values;
}

$("#saveConfigBtn").addEventListener("click", async (e) => {
  const btn = e.currentTarget;
  btn.disabled = true;
  $("#configMsg").textContent = "正在校验并保存…";
  try {
    const res = await api("/api/config", { method: "POST", body: { values: collectConfigValues() } });
    if (res.ok) {
      $("#configMsg").textContent = res.message || "已保存并应用";
      showToast(res.message || "已保存并应用");
      ui.schema = null;
      await loadConfig();
      setTimeout(refreshState, 1200);
    } else {
      $("#configMsg").textContent = res.error || "保存失败";
      showToast(res.error || "保存失败", true);
    }
  } finally {
    btn.disabled = false;
  }
});

$("#resetConfigBtn").addEventListener("click", async () => {
  if (!confirm("恢复默认配置？会删除面板保存的 user_config.ini，并重启服务、触发一次更新。")) return;
  const res = await api("/api/config/reset", { method: "POST" });
  if (res.ok) {
    showToast(res.message || "已恢复默认");
    ui.schema = null;
    await loadConfig();
    switchTab("overview");
    setTimeout(refreshState, 1000);
  } else {
    showToast(res.error || "恢复失败", true);
  }
});

/* ---------------- 源与模板 ---------------- */
async function initFiles() {
  const res = await api("/api/files");
  if (!res.ok) return showToast(res.error || "加载文件列表失败", true);
  ui.files = res.files;
  const chips = $("#fileChips");
  chips.innerHTML = "";
  ui.files.forEach((file) => {
    const btn = document.createElement("button");
    btn.textContent = file.label;
    btn.dataset.file = file.name;
    btn.classList.toggle("active", file.name === ui.currentFile);
    btn.addEventListener("click", () => selectFile(file.name));
    chips.appendChild(btn);
  });
  await selectFile(ui.currentFile);
}

async function selectFile(name) {
  ui.currentFile = name;
  $$("#fileChips button").forEach((b) => b.classList.toggle("active", b.dataset.file === name));
  const meta = ui.files.find((f) => f.name === name);
  $("#fileDesc").textContent = meta ? meta.desc : "";
  const res = await api(`/api/file?name=${encodeURIComponent(name)}`);
  if (res.ok) {
    $("#fileEditor").value = res.content || "";
    $("#filePath").textContent = `文件：${res.path}`;
  } else {
    showToast(res.error || "读取失败", true);
  }
}

async function saveCurrentFile() {
  const btn = $("#saveFileBtn");
  btn.disabled = true;
  try {
    const res = await api("/api/file", {
      method: "POST",
      body: { name: ui.currentFile, content: $("#fileEditor").value },
    });
    if (res.ok) showToast(res.message || "已保存");
    else showToast(res.error || "保存失败", true);
    return res.ok;
  } finally {
    btn.disabled = false;
  }
}

$("#saveFileBtn").addEventListener("click", saveCurrentFile);

$("#saveAndUpdateBtn").addEventListener("click", async () => {
  const ok = await saveCurrentFile();
  if (!ok) return;
  const res = await api("/api/update", { method: "POST" });
  if (res.ok) {
    showToast("已保存，并开始更新");
    switchTab("overview");
    setTimeout(refreshState, 800);
  } else {
    showToast(res.error || "触发更新失败", true);
  }
});

/* ---------------- 日志 ---------------- */
async function loadLog() {
  const btn = $(`#logChips button[data-log="${ui.currentLog}"]`);
  if (btn) {
    $$("#logChips button").forEach((b) => b.classList.toggle("active", b.dataset.log === ui.currentLog));
  }
  const res = await api(`/api/logs?name=${encodeURIComponent(ui.currentLog)}&lines=300`);
  const view = $("#logView");
  if (res.ok) {
    view.textContent = res.exists ? (res.content || "（日志为空）") : "（日志文件尚未生成）";
    view.scrollTop = view.scrollHeight;
  } else {
    view.textContent = res.error || "读取日志失败";
  }
}

$("#logChips").addEventListener("click", (e) => {
  const btn = e.target.closest("button[data-log]");
  if (!btn) return;
  ui.currentLog = btn.dataset.log;
  loadLog();
});
$("#logRefreshBtn").addEventListener("click", loadLog);

/* ---------------- 密码 ---------------- */
$("#passwordForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const oldPwd = $("#pwdOld").value;
  const newPwd = $("#pwdNew").value;
  const confirmPwd = $("#pwdConfirm").value;
  if (newPwd !== confirmPwd) return showToast("两次输入的新密码不一致", true);
  const res = await api("/api/password", { method: "POST", body: { old: oldPwd, new: newPwd } });
  if (res.ok) {
    showToast("密码已修改");
    $("#pwdOld").value = $("#pwdNew").value = $("#pwdConfirm").value = "";
  } else {
    showToast(res.error || "修改失败", true);
  }
});

/* ---------------- 启动 ---------------- */
async function boot() {
  await refreshState();
  setInterval(() => {
    if (ui.activeTab === "overview" && !document.hidden) refreshState();
  }, 5000);
  setInterval(() => {
    if (ui.activeTab === "logs" && !document.hidden) loadLog();
  }, 5000);
}

(async function start() {
  const res = await api("/api/session");
  if (res.authenticated) showApp();
  else showLogin();
})();
