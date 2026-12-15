(function () {
  const consoleEl = document.getElementById("live-console");
  const monitorsContainer = document.getElementById("pulse-monitors");
  const wavePath = document.getElementById("pulse-waveform-path");
  const probeBtn = document.getElementById("run-probe-btn");
  const filterButtons = document.querySelectorAll("[data-filter]");

  const lang = document.documentElement.lang === "en" ? "en" : "tr";
  let currentFilter = "all";
  let tickCount = 0;

  function nowStamp() {
    const d = new Date();
    return d.toTimeString().split(" ")[0];
  }

  function appendLog(tag, message) {
    if (!consoleEl) return;
    const row = document.createElement("div");
    row.className = "console-line";

    const ts = document.createElement("span");
    ts.className = "console-ts";
    ts.textContent = "[" + nowStamp() + "]";

    const badge = document.createElement("span");
    badge.className = "console-tag-pulse";
    badge.textContent = tag;

    const msg = document.createElement("span");
    msg.textContent = message;

    row.appendChild(ts);
    row.appendChild(badge);
    row.appendChild(msg);
    consoleEl.appendChild(row);

    while (consoleEl.children.length > 30) {
      consoleEl.removeChild(consoleEl.firstChild);
    }
    consoleEl.scrollTop = consoleEl.scrollHeight;
  }

  function updateWaveform(phase) {
    if (!wavePath) return;
    const points = [];
    for (let x = 0; x <= 600; x += 20) {
      const norm = (x / 60) + phase;
      const spike = (x % 120 === 60) ? -28 : ((x % 120 === 80) ? 22 : 0);
      const y = 70 + Math.sin(norm) * 14 + spike;
      points.push((x === 0 ? "M " : "L ") + x + " " + y.toFixed(1));
    }
    wavePath.setAttribute("d", points.join(" "));
  }

  function applyMonitorFilter() {
    if (!monitorsContainer) return;
    const cards = monitorsContainer.querySelectorAll(".monitor-card");
    cards.forEach((card) => {
      const health = card.getAttribute("data-health") || "";
      const load = parseInt(card.getAttribute("data-load") || "0", 10);
      let show = true;
      if (currentFilter === "optimal") {
        show = health === "OPTIMAL";
      } else if (currentFilter === "elevated") {
        show = load >= 45;
      }
      card.style.display = show ? "" : "none";
    });
  }

  function renderMonitors(monitors) {
    if (!monitorsContainer || !Array.isArray(monitors)) return;
    monitorsContainer.innerHTML = "";
    monitors.forEach((m) => {
      const card = document.createElement("article");
      card.className = "monitor-card" + (m.load_pct >= 45 ? " high-load" : "");
      card.setAttribute("data-health", m.health);
      card.setAttribute("data-load", String(m.load_pct));

      const top = document.createElement("div");
      top.className = "monitor-top";

      const name = document.createElement("span");
      name.className = "monitor-name";
      name.textContent = lang === "en" ? m.name_en : m.name_tr;

      const health = document.createElement("span");
      health.className = "monitor-health";
      health.textContent = m.health;

      top.appendChild(name);
      top.appendChild(health);

      const meta = document.createElement("div");
      meta.className = "monitor-meta";
      meta.textContent = m.id + " · " + m.latency + " · " + m.load_pct + "%";

      const track = document.createElement("div");
      track.className = "meter-track";

      const fill = document.createElement("div");
      fill.className = "meter-fill";
      fill.style.width = Math.min(100, Math.max(4, m.load_pct)) + "%";

      track.appendChild(fill);
      card.appendChild(top);
      card.appendChild(meta);
      card.appendChild(track);
      monitorsContainer.appendChild(card);
    });
    applyMonitorFilter();
  }

  async function pollPulse(manual) {
    tickCount += 1;
    updateWaveform(tickCount * 0.45);
    try {
      const resp = await fetch("/api/pulse", { cache: "no-store" });
      if (!resp.ok) return;
      const data = await resp.json();
      renderMonitors(data.monitors);
      const prefix = manual
        ? (lang === "en" ? "[PROBE]" : "[TEST]")
        : (lang === "en" ? "[PULSE]" : "[NABIZ]");
      const summary = lang === "en"
        ? "Edge snapshot ok (" + (data.monitors ? data.monitors.length : 0) + " monitors)"
        : "Uç anlık görüntü tamam (" + (data.monitors ? data.monitors.length : 0) + " monitör)";
      appendLog(prefix, summary);
    } catch (_err) {
      // Keep UI resilient during transient interruptions
    }
  }

  filterButtons.forEach((btn) => {
    btn.addEventListener("click", () => {
      currentFilter = btn.getAttribute("data-filter") || "all";
      filterButtons.forEach((b) => b.classList.remove("active"));
      btn.classList.add("active");
      applyMonitorFilter();
    });
  });

  if (probeBtn) {
    probeBtn.addEventListener("click", () => {
      pollPulse(true);
    });
  }

  updateWaveform(0);
  applyMonitorFilter();
  appendLog(
    lang === "en" ? "[BOOT]" : "[BAŞLAT]",
    lang === "en" ? "Vault Pulse live console initialized." : "Vault Pulse canlı konsolu başlatıldı."
  );
  setInterval(() => pollPulse(false), 4000);
})();
