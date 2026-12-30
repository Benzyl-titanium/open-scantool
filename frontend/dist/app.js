(function () {
  const $ = (id) => document.getElementById(id);

  const state = {
    appInfo: {},
    config: null,
    interfaces: [],
    devices: new Map(), // key = uppercase ID
    selectedIds: new Set(),
    firmware: { running: false, port: 6900, dir: "", files: [] },
    upgradeTasks: new Map(),
    logs: [],
    configTargets: [],
  };

  function toast(msg, kind = "info") {
    const el = document.createElement("div");
    el.className = `toast toast-${kind}`;
    el.textContent = msg;
    $("toast-container").appendChild(el);
    setTimeout(() => el.remove(), 3800);
  }

  function esc(str) {
    return String(str ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  function formatBytes(bytes) {
    if (!bytes) return "0 B";
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
  }

  function formatKB(kbStr) {
    const n = parseInt(kbStr, 10);
    if (!n || isNaN(n)) return "—";
    if (n >= 1024) return `${(n / 1024).toFixed(1)} MB`;
    return `${n} KB`;
  }

  function parse4GBadge(raw) {
    if (!raw || raw.includes("faile to read")) return '<span class="muted">无/未检出</span>';
    if (raw.includes("+4g_network:OK")) return '<span class="tag tag-ok">4G在线</span>';
    if (raw.includes("ttyUSB")) return '<span class="tag tag-warn">4G模块</span>';
    return '<span class="muted">—</span>';
  }

  function getSelectedDevices() {
    const out = [];
    for (const id of state.selectedIds) {
      const dev = state.devices.get(id);
      if (dev) out.push(dev);
    }
    return out;
  }

  function toDeviceRefs(devs) {
    return devs.map((d) => ({
      id: d.id,
      targetIP: d.sourceIP && d.sourceIP !== "0.0.0.0" ? d.sourceIP : d.ip,
      name: d.name,
    }));
  }

  // --- Navigation ---
  function switchTab(tab) {
    document.querySelectorAll(".nav-item").forEach((b) => b.classList.toggle("active", b.dataset.tab === tab));
    document.querySelectorAll(".tab-panel").forEach((p) => p.classList.toggle("active", p.id === `tab-${tab}`));
    if (tab === "upgrade") {
      refreshFirmware();
      renderSelectedChips();
    } else if (tab === "ops") {
      renderSelectedChips();
    } else if (tab === "subnets") {
      renderSubnets();
      renderNICs();
    }
  }

  document.querySelectorAll(".nav-item").forEach((btn) => {
    btn.addEventListener("click", () => switchTab(btn.dataset.tab));
  });

  $("btn-theme").addEventListener("click", () => {
    const html = document.documentElement;
    const next = html.getAttribute("data-theme") === "dark" ? "light" : "dark";
    html.setAttribute("data-theme", next);
    localStorage.setItem("scantool-theme", next);
  });
  const savedTheme = localStorage.getItem("scantool-theme");
  if (savedTheme) document.documentElement.setAttribute("data-theme", savedTheme);

  // --- Render Devices ---
  function renderDevices() {
    const q = $("device-search").value.trim().toLowerCase();
    const scope = $("device-scope-filter").value;

    const all = Array.from(state.devices.values());
    $("nav-device-count").textContent = all.length;

    const filtered = all.filter((d) => {
      if (scope === "lan" && d.discoveryMode !== "lan" && d.discoveryMode !== "multicast") return false;
      if (scope === "subnet" && d.discoveryMode !== "subnet") return false;
      if (!q) return true;
      const hay = [d.name, d.ip, d.sourceIP, d.id, d.mac, d.type, d.typeLabel, d.version, d.subnetTag, d.mqtt_server_address]
        .join(" ").toLowerCase();
      return hay.includes(q);
    });

    // Sort by IP numeric order
    filtered.sort((a, b) => ipNum(a.sourceIP || a.ip) - ipNum(b.sourceIP || b.ip));

    const tbody = $("device-tbody");
    if (filtered.length === 0) {
      tbody.innerHTML = `<tr class="empty-row"><td colspan="12"><div class="empty-state">
        <p>${all.length === 0 ? "尚未发现终端设备" : "没有匹配的设备"}</p>
        <small>${all.length === 0 ? "点击“扫描全部”搜索局域网和跨网段，或在顶部输入框直接输入 CIDR 进行探测" : "请尝试调整筛选关键字"}</small>
      </div></td></tr>`;
      updateSelectionUI();
      return;
    }

    tbody.innerHTML = filtered.map((d) => {
      const key = d.id.toUpperCase();
      const checked = state.selectedIds.has(key);
      const effIP = d.sourceIP && d.sourceIP !== "0.0.0.0" ? d.sourceIP : d.ip;
      const ipDiff = d.sourceIP && d.ip && d.sourceIP !== d.ip
        ? `<div class="muted mono" style="font-size:11px">配置IP: ${esc(d.ip)}</div>` : "";
      const modeTag = d.discoveryMode === "subnet"
        ? `<span class="tag tag-subnet" title="跨网段">${esc(d.subnetTag || "跨网段")}</span>`
        : `<span class="tag tag-lan">${esc(d.subnetTag || "局域网")}</span>`;
      const autoTag = d.autoip === "1"
        ? `<span class="tag tag-dhcp">DHCP</span>`
        : `<span class="tag tag-static">静态</span>`;

      return `<tr class="${checked ? "selected" : ""}" data-id="${esc(key)}">
        <td class="col-check"><input type="checkbox" class="row-chk" data-id="${esc(key)}" ${checked ? "checked" : ""} /></td>
        <td><strong>${esc(d.name || "—")}</strong></td>
        <td>${modeTag}</td>
        <td class="mono">${esc(effIP)}${ipDiff}</td>
        <td class="mono">${esc(d.id)}</td>
        <td>${esc(d.typeLabel || d.type)}</td>
        <td class="mono">${esc(d.version || "—")}</td>
        <td>${autoTag}</td>
        <td class="mono" style="font-size:11.5px">${esc(d.gw || "—")}<div class="muted">${esc(d.netMask || "")}</div></td>
        <td class="mono" style="font-size:11.5px">${esc(d.mqtt_server_address || "—")}${d.mqtt_server_port ? ":" + esc(d.mqtt_server_port) : ""}</td>
        <td>${parse4GBadge(d["4g_module_info"])} <span class="muted">${formatKB(d.size)}</span></td>
        <td class="col-actions">
          <button class="btn btn-ghost btn-sm btn-row-cfg" data-id="${esc(key)}">配置</button>
          <button class="btn btn-ghost btn-sm btn-row-detail" data-id="${esc(key)}">详情</button>
        </td>
      </tr>`;
    }).join("");

    tbody.querySelectorAll(".row-chk").forEach((chk) => {
      chk.addEventListener("change", (e) => {
        const id = e.target.dataset.id;
        if (e.target.checked) state.selectedIds.add(id);
        else state.selectedIds.delete(id);
        e.target.closest("tr").classList.toggle("selected", e.target.checked);
        updateSelectionUI();
      });
    });

    tbody.querySelectorAll(".btn-row-cfg").forEach((btn) => {
      btn.addEventListener("click", () => {
        const d = state.devices.get(btn.dataset.id);
        if (d) openConfigModal([d]);
      });
    });

    tbody.querySelectorAll(".btn-row-detail").forEach((btn) => {
      btn.addEventListener("click", () => {
        const d = state.devices.get(btn.dataset.id);
        if (d) openDetailModal(d);
      });
    });

    updateSelectionUI();
  }

  function ipNum(ip) {
    const p = String(ip || "").split(".").map(Number);
    if (p.length !== 4 || p.some(isNaN)) return 0xffffffff;
    return (((p[0] << 24) >>> 0) + (p[1] << 16) + (p[2] << 8) + p[3]) >>> 0;
  }

  function updateSelectionUI() {
    const n = getSelectedDevices().length;
    $("selected-count").textContent = `已选 ${n} 台`;
    $("btn-open-config").disabled = n === 0;
    $("btn-goto-upgrade").disabled = n === 0;
    $("btn-goto-ops").disabled = n === 0;
    const allChecks = document.querySelectorAll(".row-chk");
    $("chk-select-all").checked = allChecks.length > 0 && Array.from(allChecks).every((c) => c.checked);
    renderSelectedChips();
  }

  function renderSelectedChips() {
    const devs = getSelectedDevices();
    const html = devs.length === 0
      ? "未选择设备（请先在“设备管理”勾选目标终端）"
      : devs.map((d) => `<span class="chip mono">${esc(d.name || d.id)} (${esc(d.sourceIP || d.ip)})</span>`).join("");
    $("upgrade-target-chips").innerHTML = html;
    $("ops-target-chips").innerHTML = html;
  }

  $("chk-select-all").addEventListener("change", (e) => {
    document.querySelectorAll(".row-chk").forEach((chk) => {
      chk.checked = e.target.checked;
      const id = chk.dataset.id;
      if (e.target.checked) state.selectedIds.add(id);
      else state.selectedIds.delete(id);
      chk.closest("tr").classList.toggle("selected", e.target.checked);
    });
    updateSelectionUI();
  });

  $("device-search").addEventListener("input", renderDevices);
  $("device-scope-filter").addEventListener("change", renderDevices);

  $("btn-clear-devices").addEventListener("click", async () => {
    await Bridge.clearDevices();
    state.devices.clear();
    state.selectedIds.clear();
    renderDevices();
  });

  $("btn-export-csv").addEventListener("click", () => {
    const rows = Array.from(state.devices.values());
    if (!rows.length) return toast("当前没有可导出的设备", "err");
    const header = ["编号", "来源", "通信IP", "配置IP", "MAC/ID", "类型", "版本", "DHCP", "网关", "掩码", "MQTT地址", "MQTT端口", "SN", "SIP服务器"];
    const lines = [header.join(",")];
    for (const d of rows) {
      const vals = [d.name, d.subnetTag, d.sourceIP || d.ip, d.ip, d.id, d.typeLabel, d.version, d.autoip, d.gw, d.netMask, d.mqtt_server_address, d.mqtt_server_port, d.sn, d.sip_server_address];
      lines.push(vals.map((v) => `"${String(v ?? "").replace(/"/g, '""')}"`).join(","));
    }
    const blob = new Blob(["\uFEFF" + lines.join("\n")], { type: "text/csv;charset=utf-8;" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `scantool-devices-${new Date().toISOString().slice(0, 10)}.csv`;
    a.click();
    toast(`已导出 ${rows.length} 台设备到 CSV`, "ok");
  });

  // --- Scan Actions ---
  async function triggerScan(mode) {
    const clearBefore = $("chk-clear-before").checked;
    if (clearBefore) {
      state.devices.clear();
      state.selectedIds.clear();
      renderDevices();
    }
    try {
      await Bridge.startScan(mode, clearBefore);
    } catch (err) {
      toast("启动扫描失败: " + err.message, "err");
    }
  }

  $("btn-scan-all").addEventListener("click", () => triggerScan("all"));
  $("btn-scan-lan").addEventListener("click", () => triggerScan("lan"));
  $("btn-scan-subnets").addEventListener("click", () => {
    const enabled = (state.config?.customSubnets || []).filter((s) => s.enabled);
    if (enabled.length === 0) {
      toast("尚未启用任何自定义网段，已跳转到网段设置页", "info");
      switchTab("subnets");
      return;
    }
    triggerScan("subnets");
  });
  $("btn-scan-stop").addEventListener("click", () => Bridge.stopScan());

  async function runQuickScan() {
    const expr = $("quick-expr").value.trim();
    if (!expr) return toast("请输入要探测的网段或 IP（如 192.168.10.0/24）", "err");
    const clearBefore = $("chk-clear-before").checked;
    if (clearBefore) {
      state.devices.clear();
      state.selectedIds.clear();
      renderDevices();
    }
    try {
      await Bridge.scanCustomExpr(expr, state.config?.deviceUDPPort || 9528, clearBefore);
      switchTab("devices");
    } catch (err) {
      toast("网段表达式无效: " + err.message, "err");
    }
  }
  $("btn-quick-scan").addEventListener("click", runQuickScan);
  $("quick-expr").addEventListener("keydown", (e) => { if (e.key === "Enter") runQuickScan(); });

  function renderProgress(p) {
    const wrap = $("scan-progress-wrap");
    const stopBtn = $("btn-scan-stop");
    if (p.running) {
      wrap.classList.remove("hidden");
      stopBtn.classList.remove("hidden");
    } else {
      stopBtn.classList.add("hidden");
      if (p.phase === "done") {
        setTimeout(() => {
          if (!$("btn-scan-stop").classList.contains("hidden")) return;
          wrap.classList.add("hidden");
        }, 2500);
      }
    }
    $("scan-progress-msg").textContent = p.message || "";
    $("scan-progress-stat").textContent = `${p.sent || 0} / ${p.total || 0} · 已发现 ${p.found || 0} 台`;
    const pct = p.total > 0 ? Math.min(100, (p.sent / p.total) * 100) : 0;
    $("scan-progress-fill").style.width = `${pct.toFixed(1)}%`;
  }

  // --- Custom Subnets & NICs ---
  function renderSubnets() {
    const list = state.config?.customSubnets || [];
    $("nav-subnet-count").textContent = list.filter((s) => s.enabled).length;
    const box = $("subnet-list");
    if (list.length === 0) {
      box.innerHTML = `<div class="empty-state"><small>暂无自定义跨网段规则，请在上方添加（如 192.168.10.0/24 或 10.0.5.1-100）</small></div>`;
      return;
    }
    box.innerHTML = list.map((s, idx) => `
      <div class="list-item">
        <div class="list-item-main">
          <input type="checkbox" class="subnet-toggle" data-idx="${idx}" ${s.enabled ? "checked" : ""} />
          <div>
            <div class="list-item-title">${esc(s.name || s.expr)}</div>
            <div class="list-item-sub mono">${esc(s.expr)} · UDP:${s.port || 9528}</div>
          </div>
        </div>
        <div class="btn-group">
          <button class="btn btn-secondary btn-sm subnet-scan-one" data-idx="${idx}">扫描</button>
          <button class="btn btn-ghost btn-sm subnet-del" data-idx="${idx}">删除</button>
        </div>
      </div>`).join("");

    box.querySelectorAll(".subnet-toggle").forEach((chk) => {
      chk.addEventListener("change", async (e) => {
        const i = Number(e.target.dataset.idx);
        state.config.customSubnets[i].enabled = e.target.checked;
        await Bridge.saveConfig(state.config);
        renderSubnets();
      });
    });

    box.querySelectorAll(".subnet-scan-one").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const s = state.config.customSubnets[Number(btn.dataset.idx)];
        try {
          await Bridge.scanCustomExpr(s.expr, s.port || state.config.deviceUDPPort, $("chk-clear-before").checked);
          switchTab("devices");
        } catch (err) {
          toast("扫描失败: " + err.message, "err");
        }
      });
    });

    box.querySelectorAll(".subnet-del").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const i = Number(btn.dataset.idx);
        state.config.customSubnets.splice(i, 1);
        await Bridge.saveConfig(state.config);
        renderSubnets();
        toast("已删除网段规则", "info");
      });
    });
  }

  let validateTimer = null;
  $("subnet-expr").addEventListener("input", () => {
    clearTimeout(validateTimer);
    const expr = $("subnet-expr").value.trim();
    const hint = $("subnet-validate-hint");
    if (!expr) { hint.textContent = ""; hint.className = "validation-hint"; return; }
    validateTimer = setTimeout(async () => {
      try {
        const cnt = await Bridge.validateSubnetExpr(expr);
        hint.textContent = `表达式有效，将探测 ${cnt} 个 IPv4 地址`;
        hint.className = "validation-hint ok";
      } catch (err) {
        hint.textContent = err.message;
        hint.className = "validation-hint err";
      }
    }, 200);
  });

  $("btn-add-subnet").addEventListener("click", async () => {
    const expr = $("subnet-expr").value.trim();
    const name = $("subnet-name").value.trim() || expr;
    const port = parseInt($("subnet-port").value, 10) || 9528;
    try {
      const cnt = await Bridge.validateSubnetExpr(expr);
      state.config.customSubnets.push({
        id: "sn_" + Date.now(),
        name,
        expr,
        port,
        enabled: true,
      });
      await Bridge.saveConfig(state.config);
      $("subnet-name").value = "";
      $("subnet-expr").value = "";
      $("subnet-validate-hint").textContent = "";
      renderSubnets();
      toast(`已添加网段「${name}」（${cnt} 个 IP）`, "ok");
    } catch (err) {
      toast(err.message, "err");
    }
  });

  function renderNICs() {
    const selected = new Set(state.config?.selectedNICs || []);
    const box = $("nic-list");
    if (!state.interfaces.length) {
      box.innerHTML = `<div class="empty-state"><small>未检测到活动 IPv4 网卡</small></div>`;
      return;
    }
    box.innerHTML = state.interfaces.map((nic) => `
      <div class="list-item">
        <div class="list-item-main">
          <input type="checkbox" class="nic-chk" data-name="${esc(nic.name)}" ${selected.has(nic.name) ? "checked" : ""} />
          <div>
            <div class="list-item-title">${esc(nic.name)} <span class="mono" style="color:var(--primary)">${esc(nic.ip)}</span></div>
            <div class="list-item-sub mono">网段: ${esc(nic.cidr)} · 广播: ${esc(nic.broadcast)}</div>
          </div>
        </div>
      </div>`).join("");

    box.querySelectorAll(".nic-chk").forEach((chk) => {
      chk.addEventListener("change", async () => {
        const chosen = Array.from(box.querySelectorAll(".nic-chk:checked")).map((c) => c.dataset.name);
        state.config.selectedNICs = chosen;
        await Bridge.saveConfig(state.config);
        toast(chosen.length ? `已限定 ${chosen.length} 块局域网网卡` : "已恢复为全部活动网卡", "info");
      });
    });
  }

  $("btn-refresh-nics").addEventListener("click", async () => {
    state.interfaces = await Bridge.listInterfaces();
    renderNICs();
    toast("已刷新本机网卡列表", "ok");
  });

  // --- Config / Batch Modify Modal ---
  function openConfigModal(devs) {
    state.configTargets = devs;
    const isBatch = devs.length > 1;
    $("config-modal-title").textContent = isBatch ? `批量配置 ${devs.length} 台终端` : `配置终端：${devs[0].name || devs[0].id}`;
    $("config-modal-sub").textContent = isBatch
      ? "留空的字段将保持各终端原值不变；静态 IP 模式支持逐台 +1 连续分配"
      : `MAC/ID: ${devs[0].id} · 当前通信 IP: ${devs[0].sourceIP || devs[0].ip}`;

    $("cfg-seq-wrap").classList.toggle("hidden", !isBatch);
    $("cfg-ip-label").textContent = isBatch ? "起始 IP 地址（静态配网）" : "设备 IP 地址";
    $("cfg-name-label").textContent = isBatch ? "设备编号前缀（留空不改）" : "设备编号 / 名称 (name)";
    $("cfg-results").classList.add("hidden");
    $("cfg-results").innerHTML = "";

    if (!isBatch) {
      const d = devs[0];
      $("cfg-autoip").value = d.autoip || "0";
      $("cfg-ip").value = d.ip || d.sourceIP || "";
      $("cfg-mask").value = d.netMask || "255.255.255.0";
      $("cfg-gw").value = d.gw || "";
      $("cfg-name").value = d.name || "";
      $("cfg-mqtt-addr").value = d.mqtt_server_address || "";
      $("cfg-mqtt-port").value = d.mqtt_server_port || "";
      $("cfg-sip-addr").value = d.sip_server_address || "";
      $("cfg-sip-port").value = d.sip_server_port || "";
      $("cfg-sip-account").value = d.sip_account || "";
      $("cfg-sip-pass").value = d.sip_password || "";
      $("cfg-sip-domain").value = d.sip_domain || "";
      $("cfg-check-host").value = d.check_host || "";
    } else {
      $("cfg-autoip").value = "";
      $("cfg-ip").value = "";
      $("cfg-mask").value = "";
      $("cfg-gw").value = "";
      $("cfg-name").value = "";
      $("cfg-mqtt-addr").value = "";
      $("cfg-mqtt-port").value = "";
      $("cfg-sip-addr").value = "";
      $("cfg-sip-port").value = "";
      $("cfg-sip-account").value = "";
      $("cfg-sip-pass").value = "";
      $("cfg-sip-domain").value = "";
      $("cfg-check-host").value = "";
    }
    updateBatchPreview();
    $("config-modal").classList.remove("hidden");
  }

  function updateBatchPreview() {
    const box = $("cfg-batch-preview");
    const devs = state.configTargets;
    const startIP = $("cfg-ip").value.trim();
    const autoip = $("cfg-autoip").value;
    const seq = $("cfg-seq-ip").checked;
    if (devs.length <= 1 || autoip === "1" || !startIP || !seq) {
      box.classList.add("hidden");
      return;
    }
    const parts = startIP.split(".").map(Number);
    if (parts.length !== 4 || parts.some((x) => isNaN(x) || x < 0 || x > 255)) {
      box.classList.add("hidden");
      return;
    }
    const base = (((parts[0] << 24) >>> 0) + (parts[1] << 16) + (parts[2] << 8) + parts[3]) >>> 0;
    const preview = devs.map((d, i) => {
      const v = (base + i) >>> 0;
      const ip = [(v >>> 24) & 255, (v >>> 16) & 255, (v >>> 8) & 255, v & 255].join(".");
      return `<div class="mono">${esc(d.name || d.id)} (${esc(d.sourceIP || d.ip)}) → <strong>${ip}</strong></div>`;
    }).join("");
    box.innerHTML = `<div style="margin-bottom:4px;font-weight:600">IP 递增分配预览：</div>${preview}`;
    box.classList.remove("hidden");
  }

  ["cfg-ip", "cfg-autoip", "cfg-seq-ip"].forEach((id) => {
    $(id).addEventListener("input", updateBatchPreview);
    $(id).addEventListener("change", updateBatchPreview);
  });

  $("btn-open-config").addEventListener("click", () => openConfigModal(getSelectedDevices()));
  $("btn-close-config").addEventListener("click", () => $("config-modal").classList.add("hidden"));
  $("btn-cancel-config").addEventListener("click", () => $("config-modal").classList.add("hidden"));

  $("btn-submit-config").addEventListener("click", async () => {
    const optStr = (id) => {
      const v = $(id).value.trim();
      return v === "" ? null : v;
    };
    const isBatch = state.configTargets.length > 1;
    const req = {
      devices: toDeviceRefs(state.configTargets),
      autoip: optStr("cfg-autoip"),
      startIP: $("cfg-ip").value.trim(),
      sequentialIP: isBatch && $("cfg-seq-ip").checked,
      netMask: optStr("cfg-mask"),
      gw: optStr("cfg-gw"),
      namePrefix: $("cfg-name").value.trim(),
      sequentialName: isBatch,
      mqtt_server_address: optStr("cfg-mqtt-addr"),
      mqtt_server_port: optStr("cfg-mqtt-port"),
      sip_server_address: optStr("cfg-sip-addr"),
      sip_server_port: optStr("cfg-sip-port"),
      sip_account: optStr("cfg-sip-account"),
      sip_password: optStr("cfg-sip-pass"),
      sip_domain: optStr("cfg-sip-domain"),
      check_host: optStr("cfg-check-host"),
      timeoutSec: 6,
    };

    const btn = $("btn-submit-config");
    btn.disabled = true;
    btn.textContent = "正在下发并等待确认...";
    try {
      const results = await Bridge.batchModify(req);
      const okCnt = results.filter((r) => r.success).length;
      const box = $("cfg-results");
      box.innerHTML = results.map((r) => `
        <div style="margin:4px 0">
          <span class="tag ${r.success ? "tag-ok" : "tag-err"}">${r.success ? "成功" : "失败"}</span>
          <span class="mono">${esc(r.id)}</span>
          ${r.assignedIP ? `→ <span class="mono">${esc(r.assignedIP)}</span>` : ""}
          <span class="muted">${esc(r.message)}</span>
        </div>`).join("");
      box.classList.remove("hidden");
      toast(`配置完成：${okCnt}/${results.length} 台成功`, okCnt === results.length ? "ok" : "err");
    } catch (err) {
      toast("下发配置出错: " + err.message, "err");
    } finally {
      btn.disabled = false;
      btn.textContent = "下发配置";
    }
  });

  // --- Device Detail Modal ---
  function openDetailModal(d) {
    $("detail-title").textContent = `设备详情 — ${d.name || d.id}`;
    const fields = [
      ["MAC / 设备 ID", d.id],
      ["设备编号 (name)", d.name],
      ["设备类型", `${d.typeLabel || ""} (${d.type})`],
      ["固件版本", d.version],
      ["实际通信 IP", d.sourceIP || d.ip],
      ["配置 IP", d.ip],
      ["子网掩码", d.netMask],
      ["默认网关", d.gw],
      ["配网模式", d.autoip === "1" ? "自动 DHCP" : "静态 IP"],
      ["发现来源", `${d.discoveryMode} (${d.subnetTag || ""})`],
      ["剩余存储空间", formatKB(d.size)],
      ["序列号 (SN)", d.sn],
      ["厂商 (vendor)", d.vendor],
      ["MQTT 服务器", `${d.mqtt_server_address || ""}:${d.mqtt_server_port || ""}`],
      ["SIP 服务器", `${d.sip_server_address || ""}:${d.sip_server_port || ""} (账号: ${d.sip_account || "—"}, 域: ${d.sip_domain || "—"})`],
      ["心跳检测主机", d.check_host],
      ["最后响应时间", d.lastSeenText],
    ];
    $("detail-body").innerHTML = `
      <div class="detail-grid">
        ${fields.map(([k, v]) => `<div class="detail-k">${esc(k)}</div><div class="detail-v mono">${esc(v || "—")}</div>`).join("")}
      </div>
      <h4 style="margin:14px 0 6px;font-size:13px">4G 模块诊断信息</h4>
      <pre class="terminal-output" style="min-height:90px;max-height:200px">${esc(d["4g_module_info"] || "无 4G 信息")}</pre>
    `;
    $("detail-modal").classList.remove("hidden");
  }
  $("btn-close-detail").addEventListener("click", () => $("detail-modal").classList.add("hidden"));
  $("btn-detail-ok").addEventListener("click", () => $("detail-modal").classList.add("hidden"));

  // --- Firmware Upgrade ---
  async function refreshFirmware() {
    try {
      const st = await Bridge.getFirmwareStatus();
      state.firmware = st;
      $("fw-dir-label").textContent = `目录: ${st.dir} · HTTP 端口 :${st.port}`;
      $("status-http").textContent = `HTTP :${st.port}`;
      $("dot-http").className = `dot ${st.running ? "dot-ok" : "dot-off"}`;

      const list = $("fw-file-list");
      const files = st.files || [];
      if (!files.length) {
        list.innerHTML = `<div class="empty-state"><small>目录为空，请点击“添加固件文件”导入 comUpgrade 及 *.tar.bz2 固件包</small></div>`;
      } else {
        list.innerHTML = files.map((f) => {
          const kindTag = f.kind === "script"
            ? `<span class="tag tag-ok">升级脚本</span>`
            : f.kind === "package"
              ? `<span class="tag tag-subnet">${esc(f.prefix || "固件包")}</span>`
              : `<span class="tag tag-static">其他</span>`;
          return `<div class="list-item">
            <div>
              <div class="list-item-title mono">${esc(f.name)} ${kindTag}</div>
              <div class="list-item-sub">${formatBytes(f.size)} · ${esc(f.modTime)}</div>
            </div>
            <button class="btn btn-ghost btn-sm btn-del-fw" data-name="${esc(f.name)}">删除</button>
          </div>`;
        }).join("");

        list.querySelectorAll(".btn-del-fw").forEach((btn) => {
          btn.addEventListener("click", async () => {
            await Bridge.deleteFirmwareFile(btn.dataset.name);
            toast("已删除 " + btn.dataset.name, "info");
            refreshFirmware();
          });
        });
      }

      const scripts = files.filter((f) => f.kind === "script");
      const pkgs = files.filter((f) => f.kind === "package");
      $("upgrade-script-select").innerHTML = scripts.length
        ? scripts.map((f) => `<option value="${esc(f.name)}">${esc(f.name)}</option>`).join("")
        : `<option value="comUpgrade">comUpgrade（请先导入）</option>`;
      $("upgrade-pkg-select").innerHTML = pkgs.length
        ? pkgs.map((f) => `<option value="${esc(f.name)}">${esc(f.name)} (${formatBytes(f.size)})</option>`).join("")
        : `<option value="">未找到 *.tar.bz2 固件包</option>`;
    } catch (err) {
      toast("加载固件目录失败: " + err.message, "err");
    }
  }

  $("btn-goto-upgrade").addEventListener("click", async () => {
    switchTab("upgrade");
    const devs = getSelectedDevices();
    if (devs.length && !$("upgrade-server-ip").value.trim()) {
      const ip = await Bridge.detectServerIP(devs[0].sourceIP || devs[0].ip);
      if (ip) $("upgrade-server-ip").value = ip;
    }
  });
  $("btn-goto-ops").addEventListener("click", () => switchTab("ops"));

  $("btn-refresh-fw").addEventListener("click", refreshFirmware);
  $("btn-pick-fw-dir").addEventListener("click", async () => {
    if (!Bridge.isDesktop) {
      return toast("Web 模式下请在配置文件或启动参数中指定目录，可直接使用“添加固件文件”上传", "info");
    }
    try {
      const dir = await Bridge.pickFirmwareDir();
      if (dir) {
        state.config = await Bridge.getConfig();
        toast("已切换固件目录: " + dir, "ok");
        refreshFirmware();
      }
    } catch (err) {
      toast(err.message, "err");
    }
  });

  $("btn-import-fw").addEventListener("click", async () => {
    if (Bridge.isDesktop) {
      try {
        const added = await Bridge.pickAndImportFirmware();
        if (added && added.length) {
          toast(`已导入 ${added.length} 个文件`, "ok");
          refreshFirmware();
        }
      } catch (err) {
        toast("导入失败: " + err.message, "err");
      }
    } else {
      $("web-file-upload").click();
    }
  });

  $("web-file-upload").addEventListener("change", async (e) => {
    if (!e.target.files.length) return;
    try {
      const r = await Bridge.uploadWebFirmware(e.target.files);
      toast(`已上传 ${(r.files || []).length} 个文件`, "ok");
      e.target.value = "";
      refreshFirmware();
    } catch (err) {
      toast("上传失败: " + err.message, "err");
    }
  });

  $("btn-auto-detect-ip").addEventListener("click", async () => {
    const devs = getSelectedDevices();
    const target = devs.length ? (devs[0].sourceIP || devs[0].ip) : "";
    const ip = await Bridge.detectServerIP(target);
    if (ip) {
      $("upgrade-server-ip").value = ip;
      toast("自动探测到本机出口 IP: " + ip, "ok");
    } else {
      toast("无法自动探测本机 IP，请手动填写", "err");
    }
  });

  $("btn-start-upgrade").addEventListener("click", async () => {
    const devs = getSelectedDevices();
    if (!devs.length) return toast("请先在“设备管理”中勾选需要升级的设备", "err");
    const pkg = $("upgrade-pkg-select").value;
    if (!pkg) return toast("请先导入并选择一个固件包 (*.tar.bz2)", "err");
    try {
      const tasks = await Bridge.startUpgrade({
        devices: toDeviceRefs(devs),
        scriptFile: $("upgrade-script-select").value || "comUpgrade",
        masterPackage: pkg,
        serverIP: $("upgrade-server-ip").value.trim(),
        useBroadcastAck: $("chk-upgrade-bcast-ack").checked,
      });
      for (const t of tasks) state.upgradeTasks.set(t.deviceID.toUpperCase(), t);
      renderUpgradeTasks();
      toast(`已向 ${tasks.length} 台设备发送升级指令`, "ok");
    } catch (err) {
      toast("启动升级失败: " + err.message, "err");
    }
  });

  $("btn-clear-upgrades").addEventListener("click", async () => {
    await Bridge.clearUpgradeTasks();
    state.upgradeTasks.clear();
    renderUpgradeTasks();
  });

  function renderUpgradeTasks() {
    const tbody = $("upgrade-tasks-tbody");
    const list = Array.from(state.upgradeTasks.values());
    if (!list.length) {
      tbody.innerHTML = `<tr class="empty-row"><td colspan="7"><div class="empty-state"><small>暂无升级任务</small></div></td></tr>`;
      return;
    }
    tbody.innerHTML = list.map((t) => {
      const tagClass = t.stage === "pkg_ok" ? "tag-ok" : t.stage === "failed" ? "tag-err" : "tag-subnet";
      return `<tr>
        <td class="mono">${esc(t.deviceID)}</td>
        <td class="mono">${esc(t.deviceIP)}</td>
        <td class="mono">${esc(t.serverIP)}</td>
        <td class="mono">${esc(t.masterPackage)}</td>
        <td><span class="mini-progress"><span style="width:${Math.round(t.percent || 0)}%"></span></span>${Math.round(t.percent || 0)}%</td>
        <td><span class="tag ${tagClass}">${esc(t.stage)}</span> ${esc(t.message)}</td>
        <td class="mono">${esc(t.updatedAt)}</td>
      </tr>`;
    }).join("");
  }

  // --- Remote Ops / 4G ---
  document.querySelectorAll("[data-cmd]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const v = btn.dataset.cmd;
      $("ops-cmdline").value = v === "reboot4g" ? (state.appInfo.reboot4g || "") : v;
    });
  });

  $("btn-run-cmd").addEventListener("click", async () => {
    const devs = getSelectedDevices();
    if (!devs.length) return toast("请先在“设备管理”中勾选目标设备", "err");
    const cmdLine = $("ops-cmdline").value.trim();
    if (!cmdLine) return toast("请输入要执行的命令", "err");

    const outEl = $("ops-output");
    outEl.textContent = `>>> 正在向 ${devs.length} 台设备发送命令:\n$ ${cmdLine}\n\n等待终端返回...`;
    $("btn-run-cmd").disabled = true;
    try {
      const results = await Bridge.execCommandBatch(toDeviceRefs(devs), cmdLine, 12);
      outEl.textContent = results.map((r) => {
        const hdr = `=== [${r.id}] (${r.targetIP}) — ${r.success ? "OK" : "FAIL"} ===`;
        const body = r.error ? `错误: ${r.error}` : (r.output || "(无输出)");
        return `${hdr}\n${body}\n`;
      }).join("\n");
    } catch (err) {
      outEl.textContent = "执行异常: " + err.message;
    } finally {
      $("btn-run-cmd").disabled = false;
    }
  });

  // --- Settings & Logs ---
  function renderSettings() {
    const c = state.config;
    if (!c) return;
    $("set-client-port").value = c.clientUDPPort;
    $("set-device-port").value = c.deviceUDPPort;
    $("set-http-port").value = c.httpPort;
    $("set-override-ip").value = c.overrideServerIP || "";
    $("set-concurrency").value = c.scanConcurrency;
    $("set-rate").value = c.scanRatePerSec;
    $("set-timeout").value = c.scanTimeoutMs;
    $("set-multicast").checked = !!c.enableMulticast;
    $("set-directed-bcast").checked = !!c.includeDirectedBroadcast;
    $("set-rewrite-port").checked = !!c.autoRewriteScriptPort;
    $("status-udp").textContent = `UDP :${c.clientUDPPort} → :${c.deviceUDPPort}`;
  }

  $("btn-save-settings").addEventListener("click", async () => {
    const next = {
      ...state.config,
      clientUDPPort: parseInt($("set-client-port").value, 10) || 9527,
      deviceUDPPort: parseInt($("set-device-port").value, 10) || 9528,
      httpPort: parseInt($("set-http-port").value, 10) || 6900,
      overrideServerIP: $("set-override-ip").value.trim(),
      scanConcurrency: parseInt($("set-concurrency").value, 10) || 64,
      scanRatePerSec: parseInt($("set-rate").value, 10) || 500,
      scanTimeoutMs: parseInt($("set-timeout").value, 10) || 2500,
      enableMulticast: $("set-multicast").checked,
      includeDirectedBroadcast: $("set-directed-bcast").checked,
      autoRewriteScriptPort: $("set-rewrite-port").checked,
    };
    try {
      await Bridge.saveConfig(next);
      state.config = await Bridge.getConfig();
      renderSettings();
      refreshFirmware();
      toast("设置已保存并生效", "ok");
    } catch (err) {
      toast("保存设置失败: " + err.message, "err");
    }
  });

  function renderLogs() {
    const box = $("log-box");
    box.innerHTML = state.logs.map((l) =>
      `<div class="log-line log-${esc(l.level)}">[${esc(l.time)}] [${esc(l.level.toUpperCase())}] ${esc(l.message)}</div>`
    ).join("");
    box.scrollTop = box.scrollHeight;
  }

  $("btn-clear-logs").addEventListener("click", async () => {
    await Bridge.clearLogs();
    state.logs = [];
    renderLogs();
  });

  // --- Bootstrap ---
  async function init() {
    try {
      const [info, cfg, nics, devs, tasks, logs] = await Promise.all([
        Bridge.getAppInfo(),
        Bridge.getConfig(),
        Bridge.listInterfaces(),
        Bridge.getDevices(),
        Bridge.getUpgradeTasks(),
        Bridge.getLogs(),
      ]);
      state.appInfo = info || {};
      state.config = cfg;
      state.interfaces = nics || [];
      for (const d of devs || []) state.devices.set(d.id.toUpperCase(), d);
      for (const t of tasks || []) state.upgradeTasks.set(t.deviceID.toUpperCase(), t);
      state.logs = logs || [];

      $("app-version").textContent = `v${info.version || "1.0.0"} · ${info.mode === "desktop" ? "桌面版" : "Web通用版"}`;
      if (!Bridge.isDesktop) {
        $("btn-pick-fw-dir").classList.add("hidden");
      }

      renderSettings();
      renderSubnets();
      renderNICs();
      renderDevices();
      renderUpgradeTasks();
      renderLogs();
      await refreshFirmware();

      Bridge.subscribe({
        device(dev) {
          state.devices.set(dev.id.toUpperCase(), dev);
          renderDevices();
        },
        progress(p) {
          renderProgress(p);
        },
        upgradeStatus(t) {
          state.upgradeTasks.set(t.deviceID.toUpperCase(), t);
          renderUpgradeTasks();
        },
        log(entry) {
          state.logs.push(entry);
          if (state.logs.length > 500) state.logs.shift();
          renderLogs();
        },
      });
    } catch (err) {
      toast("初始化失败: " + err.message, "err");
    }
  }

  init();
})();
