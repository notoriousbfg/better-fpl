/* Better FPL — next gameweek predictions (vanilla JS, no build step). */

const POS_COLORS = {
  GKP: "bg-amber-500/15 text-amber-400 border-amber-500/30",
  DEF: "bg-sky-500/15 text-sky-400 border-sky-500/30",
  MID: "bg-emerald-500/15 text-emerald-400 border-emerald-500/30",
  FWD: "bg-rose-500/15 text-rose-400 border-rose-500/30",
};
const PLOT_COLORS = { GKP: "#fbbf24", DEF: "#38bdf8", MID: "#34d399", FWD: "#fb7185" };
const FDR_COLORS = {
  1: "bg-emerald-500/20 text-emerald-300",
  2: "bg-lime-500/20 text-lime-300",
  3: "bg-yellow-500/20 text-yellow-300",
  4: "bg-orange-500/20 text-orange-300",
  5: "bg-red-500/20 text-red-300",
};

const COLUMN_HELP = {
  rank: "Rank in the currently selected sort order, starting at 1. Use the Sort menu to change the ordering.",
  player: "Position (GKP/DEF/MID/FWD), player name and club. A warning symbol indicates an injury or availability note from the FPL API.",
  fixture: "First opponent with (H)ome or (A)way and official FDR from 1 (easiest) to 5 (hardest). 2x marks a double gameweek; the drawer lists every fixture. BLANK means no fixture. FDR is display context, not a model input.",
  price: "Current FPL price in millions of pounds.",
  ownership: "Percentage of all FPL managers who currently own the player.",
  minutes: "Average minutes across the last three recorded matches. Values near 90 suggest secure starts; low values can indicate rotation or limited appearances.",
  points: "Average actual FPL points across the last three recorded matches. This is observed recent form, not a model prediction.",
  xg: "Total expected goals (xG) across the last five matches. It estimates chance quality and shooting volume, independent of finishing luck.",
  xgb: "XGBoost points for the target gameweek, summed across every fixture in a double gameweek.",
  lgb: "LightGBM points for the target gameweek, summed across every fixture in a double gameweek.",
  component: "Standalone points forecast for the target gameweek. Open the player to see the scoring breakdown. Separate from the ensemble and its availability adjustment.",
  predicted: "The ensemble prediction for the target gameweek: the XGBoost/LightGBM average for each fixture, summed across all fixtures that week.",
  threeWeek: "Average ensemble predicted points per gameweek across the target and following two. Each week sums all its fixtures and reuses current completed form; blank weeks count as zero in the average.",
  expected: "Predicted points multiplied by the player's chance of playing per fixture, floored at zero and summed for the target gameweek. This drives the default ranking; players below 100% availability are faded. If no probability is published for the target round, availability falls back to FPL player status.",
};

let DATA = null;
let forecastScale;
let drawerTrigger;
let state = {
  search: "",
  position: "ALL",
  sort: "expected_points",
  hideUnavailable: true,
};

const fmt = (v, digits = 1) =>
  v === null || v === undefined || Number.isNaN(v) ? "—" : Number(v).toFixed(digits);

const esc = (s) =>
  String(s ?? "").replace(/[&<>"']/g, (c) =>
    ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

async function init() {
  try {
    const res = await fetch("data.json", { cache: "no-store" });
    DATA = await res.json();
  } catch (e) {
    document.getElementById("app").innerHTML =
      '<div class="py-32 text-center text-red-400">Failed to load data.json — regenerate the site first.</div>';
    return;
  }
  forecastScale = scatterScale(DATA.players);
  render();
}

function visiblePlayers() {
  let players = DATA.players.slice();
  if (state.hideUnavailable) {
    players = players.filter((p) => availability(p) >= 0.5);
  }
  if (state.position !== "ALL") {
    players = players.filter((p) => p.position === state.position);
  }
  const q = state.search.trim().toLowerCase();
  if (q) {
    players = players.filter(
      (p) =>
        p.name.toLowerCase().includes(q) ||
        p.team.toLowerCase().includes(q));
  }
  const key = state.sort;
  const value = (p) => key === "component_estimate" ? p.component_estimate?.total : p[key];
  players.sort((a, b) => (value(b) ?? -Infinity) - (value(a) ?? -Infinity));
  return players;
}

function availability(p) {
  return p.chance_of_playing === null || p.chance_of_playing === undefined
    ? (p.status === "a" || p.status === "" ? 1 : 0)
    : p.chance_of_playing / 100;
}

function deadlineCountdown(deadline) {
  const diff = new Date(deadline) - new Date();
  if (Number.isNaN(diff)) return "";
  if (diff <= 0) return "deadline passed";
  const d = Math.floor(diff / 86400000);
  const h = Math.floor((diff % 86400000) / 3600000);
  const m = Math.floor((diff % 3600000) / 60000);
  return d > 0 ? `${d}d ${h}h to deadline` : `${h}h ${m}m to deadline`;
}

function dataWarnings(gw) {
  const excluded = gw.excluded_gameweeks || [];
  const warnings = [];
  if (excluded.length > 0) {
    const label = excluded.map((id) => `GW${id}`).join(", ");
    warnings.push(`Form data is complete through ${gw.data_through_name || "the last completed gameweek"}. ${label} ${excluded.length === 1 ? "is" : "are"} unfinished and excluded from training and rolling features.`);
  }
  const horizonEnd = gw.horizon_end_id || gw.id;
  if (gw.availability_through_id > 0 && horizonEnd > gw.availability_through_id) {
    const rounds = horizonEnd === gw.id ? `GW${gw.id}` : `GW${gw.id}–GW${horizonEnd}`;
    warnings.push(`Availability probabilities are published only through GW${gw.availability_through_id}; expected points for ${rounds} use FPL player status when no round-specific probability is available.`);
  }
  if (warnings.length === 0) return "";
  return `<div class="mt-3 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs leading-relaxed text-amber-300">${warnings.map((warning) => `<p>${esc(warning)}</p>`).join("")}</div>`;
}

function posBadge(pos) {
  return `<span class="inline-block w-9 shrink-0 text-center text-[10px] font-bold px-1.5 py-0.5 rounded border ${POS_COLORS[pos] || ""}">${esc(pos)}</span>`;
}

function fdrBadge(fdr, isBlank) {
  if (isBlank) return `<span class="text-[10px] px-1.5 py-0.5 rounded bg-slate-700/40 text-slate-400">BLANK</span>`;
  return `<span class="text-[10px] font-semibold px-1.5 py-0.5 rounded ${FDR_COLORS[fdr] || "bg-slate-700/40 text-slate-400"}">FDR ${fdr}</span>`;
}

function fixtureCell(p) {
  if (!p.fixture || p.fixture.is_blank) return `<span class="text-slate-500">no fixture</span>`;
  const ha = p.fixture.is_home ? "H" : "A";
  const dgw = p.fixture.is_doubled ? ` <span class="text-[10px] px-1 py-0.5 rounded bg-purple-500/20 text-purple-300 font-semibold">2x</span>` : "";
  return `<span class="text-slate-300">${esc(p.fixture.opponent)}</span> <span class="text-slate-500">(${ha})</span> ${fdrBadge(p.fixture.fdr, false)}${dgw}`;
}

function fixtureDetails(week) {
  const fixtures = week.fixtures || [{
    fixture: week.fixture,
    predicted_points: week.predicted_points,
    expected_points: week.expected_points,
  }];
  const showPredictions = fixtures.length > 1;
  return fixtures.map((f) => `<div class="flex items-start justify-between gap-3 py-1">
    <div>
      <div class="text-[11px] text-slate-500">${fixtureCell(f)}</div>
      ${f.fixture && f.fixture.kickoff ? `<div class="text-[10px] text-slate-600 mt-0.5">${esc(new Date(f.fixture.kickoff).toUTCString())}</div>` : ""}
    </div>
    ${showPredictions ? `<span class="text-[11px] text-slate-400 tabular-nums whitespace-nowrap">${fmt(f.predicted_points)} pred · ${fmt(f.expected_points)} exp</span>` : ""}
  </div>`).join("");
}

function helpHeader(label, key, right = false, mobile = false) {
  const help = COLUMN_HELP[key];
  const tooltipAlign = right ? "md:left-auto md:right-0" : "md:left-0 md:right-auto";
  const visibility = mobile ? "" : "hidden md:table-cell";
  return `<th class="px-2 py-3 sm:px-4 ${right ? "text-right" : "text-left"} ${visibility}">
    <span class="inline-flex items-center gap-1">
      <span>${esc(label)}</span>
      <span class="group relative inline-flex">
        <button type="button" aria-label="Explain ${esc(label)}" aria-describedby="column-help-${key}"
          class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full border border-slate-600 text-[9px] font-bold text-slate-500 transition-colors hover:border-emerald-400 hover:text-emerald-300 focus:border-emerald-400 focus:text-emerald-300 focus:outline-none focus:ring-2 focus:ring-emerald-400/50">?</button>
        <span id="column-help-${key}" role="tooltip"
          class="pointer-events-none fixed inset-x-4 bottom-4 z-40 w-auto rounded-lg border border-edge bg-pitch p-3 text-left text-[11px] font-normal normal-case leading-relaxed tracking-normal text-slate-300 opacity-0 shadow-xl transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 md:absolute md:bottom-auto md:top-full md:z-30 md:mt-2 md:w-64 ${tooltipAlign}">${esc(help)}</span>
      </span>
    </span>
  </th>`;
}

function topPicks() {
  const byPos = {};
  for (const p of DATA.players) {
    if (availability(p) < 0.5) continue;
    if (!byPos[p.position] || p.expected_points > byPos[p.position].expected_points) {
      byPos[p.position] = p;
    }
  }
  return ["GKP", "DEF", "MID", "FWD"].filter((pos) => byPos[pos]).map((pos) => byPos[pos]);
}

function hasForecastPair(p) {
  return Number.isFinite(p.expected_points) && Number.isFinite(p.component_estimate?.total);
}

function scatterScale(players) {
  // Use the same scale on both axes and keep it fixed when filters change.
  let min = 0, max = 0;
  for (const p of players.filter(hasForecastPair)) {
    min = Math.min(min, p.expected_points, p.component_estimate.total);
    max = Math.max(max, p.expected_points, p.component_estimate.total);
  }
  if (min === max) max = 1;
  const roughStep = (max - min) / 5;
  const magnitude = 10 ** Math.floor(Math.log10(roughStep));
  const step = [1, 2, 5, 10].map((n) => n * magnitude).find((v) => v >= roughStep);
  return { first: Math.floor(min / step), last: Math.ceil(max / step), step };
}

function forecastScatter(players, gw) {
  const points = players.filter(hasForecastPair).sort((a, b) =>
    a.expected_points - b.expected_points || a.component_estimate.total - b.component_estimate.total || a.id - b.id);
  const missing = players.length - points.length;
  const { first, last, step } = forecastScale;
  const pct = (v) => (v / step - first) / (last - first) * 100;
  const ticks = Array.from({ length: last - first + 1 }, (_, i) => {
    const value = (first + i) * step;
    return { at: pct(value), label: Number(value.toPrecision(6)) };
  });
  return `<section class="border-b border-edge p-4" aria-labelledby="scatter-heading">
    <h2 id="scatter-heading" class="text-sm font-bold text-white">${esc(gw.name)}: Expected points vs. component estimate</h2>
    <p class="mt-1 text-xs text-slate-400">Compare the availability-adjusted ensemble with the standalone component forecast. The dashed line marks equal estimates.</p>
    ${points.length ? `<div class="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-slate-300">
      ${Object.entries(PLOT_COLORS).map(([pos, color]) => `<span class="inline-flex items-center gap-1.5"><span class="h-2 w-2 rounded-full" style="background:${color}"></span>${pos}</span>`).join("")}
      <span>${points.length} plotted${missing ? ` · ${missing} missing a forecast` : ""}</span>
    </div>
    <div class="scatter-frame bg-pitch/60 border border-edge rounded-lg mt-3">
      <div class="scatter-y-title">Component estimate (pts)</div>
      <div id="forecast-scatter" class="scatter-plot" role="group" aria-label="Player forecast scatter plot" aria-describedby="scatter-help">
        <svg class="absolute inset-0 h-full w-full pointer-events-none" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
          ${ticks.map(({ at }) => `<path d="M${at} 0V100 M0 ${100 - at}H100" stroke="#334155" vector-effect="non-scaling-stroke" />`).join("")}
          <line x1="0" y1="100" x2="100" y2="0" stroke="#94a3b8" stroke-dasharray="4 4" vector-effect="non-scaling-stroke" />
        </svg>
        ${ticks.map(({ at, label }) => `<span aria-hidden="true" class="scatter-x-tick" style="left:${at}%">${label}</span>
          <span aria-hidden="true" class="scatter-y-tick" style="bottom:${at}%">${label}</span>`).join("")}
        ${points.map((p, i) => `<button type="button" class="scatter-dot" data-plot-player="${p.id}" tabindex="${i === 0 ? 0 : -1}"
          style="left:${pct(p.expected_points)}%;bottom:${pct(p.component_estimate.total)}%;color:${PLOT_COLORS[p.position] || "#cbd5e1"}"
          aria-label="${esc(`${p.name} (${p.team}, ${p.position}): ${fmt(p.expected_points, 2)} expected, ${fmt(p.component_estimate.total, 2)} component points`)}"></button>`).join("")}
      </div>
      <div class="scatter-x-title">Expected points (pts)</div>
    </div>
    <p id="scatter-help" class="mt-2 text-xs text-slate-400">Hover or focus a dot to see its values. Use arrow keys to move between dots, or select one for player details.</p>
    <p id="scatter-detail" class="mt-1 min-h-8 text-xs font-semibold text-slate-200"></p>` : `
    <p class="mt-3 text-sm text-slate-300">${players.length ? "None of the matching players have both forecasts." : "No players match the current filters."}</p>`}
  </section>`;
}

function wireScatter() {
  const plot = document.getElementById("forecast-scatter");
  if (!plot) return;
  const dots = [...plot.querySelectorAll(".scatter-dot")];
  const detail = document.getElementById("scatter-detail");
  const show = (dot) => { detail.textContent = dot.getAttribute("aria-label"); };
  let active = 0;
  plot.addEventListener("pointerover", (e) => {
    if (e.target.matches(".scatter-dot")) show(e.target);
  });
  plot.addEventListener("focusin", (e) => {
    if (!e.target.matches(".scatter-dot")) return;
    dots[active].tabIndex = -1;
    active = dots.indexOf(e.target);
    dots[active].tabIndex = 0;
    show(e.target);
  });
  plot.addEventListener("keydown", (e) => {
    if (!["ArrowLeft", "ArrowUp", "ArrowRight", "ArrowDown"].includes(e.key)) return;
    const offset = e.key === "ArrowLeft" || e.key === "ArrowUp" ? -1 : 1;
    e.preventDefault();
    dots[(active + offset + dots.length) % dots.length].focus();
  });
  plot.addEventListener("click", (e) => {
    if (e.target.matches(".scatter-dot")) openDrawer(Number(e.target.dataset.plotPlayer), e.target);
  });
}

function render() {
  const gw = DATA.gameweek;
  const model = DATA.model || {};
  const players = visiblePlayers();
  const picks = topPicks();

  const metricBadge = (label, m, key) =>
    m && m[key] !== undefined
      ? `<span class="px-2.5 py-1 rounded-md bg-panel border border-edge text-xs text-slate-400">${label} <span class="text-emerald-400 font-semibold">${fmt(m[key], 2)}</span></span>`
      : "";

  document.getElementById("app").innerHTML = `
    <header class="pt-6 sm:pt-8 pb-6">
      <div class="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 class="text-3xl font-black tracking-tight text-white">
            Better <span class="text-emerald-400">FPL</span>
          </h1>
          <p class="text-slate-200 mt-1 text-sm">
            ${esc(gw.name)} predictions from raw player data — XGBoost + LightGBM ensemble
          </p>
        </div>
        <div class="text-left sm:text-right">
          <div class="text-sm font-semibold text-emerald-400">${esc(deadlineCountdown(gw.deadline))}</div>
          <div class="text-xs text-slate-300 mt-1">generated ${esc(new Date(DATA.generated_at).toUTCString())}</div>
        </div>
      </div>
      <div class="flex flex-wrap gap-2 mt-4">
        ${metricBadge("ensemble MAE", model.blend, "mae")}
        ${metricBadge("xgboost MAE", model.xgb, "mae")}
        ${metricBadge("lightgbm MAE", model.lgb, "mae")}
        ${model.n_rows ? `<span class="px-2.5 py-1 rounded-md bg-panel border border-edge text-xs text-slate-400">trained on <span class="text-slate-200 font-semibold">${model.n_rows.toLocaleString()}</span> player-matches</span>` : ""}
      </div>
      ${dataWarnings(gw)}
    </header>

    <section class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3 mb-6">
      ${picks.map((p) => `
        <button data-player="${p.id}" class="player-card text-left bg-panel/40 border border-edge rounded-xl p-4 hover:border-emerald-500/50 transition-colors">
          <div class="flex items-center justify-between mb-2">${posBadge(p.position)}
            <span class="text-lg font-black text-emerald-400">${fmt(p.expected_points)}</span></div>
          <div class="font-bold text-white text-sm">${esc(p.name)}</div>
          <div class="text-xs text-slate-500 mt-0.5">${esc(p.team)} · ${fixtureCell(p)}</div>
          <div class="text-[11px] text-slate-400 mt-2">xG(5) ${fmt(p.form.xg_last5)} · xA(5) ${fmt(p.form.xa_last5)}</div>
        </button>`).join("")}
    </section>

    <section class="bg-panel/50 border border-edge rounded-xl overflow-hidden">
      <div class="flex flex-col sm:flex-row sm:flex-wrap gap-3 p-4 border-b border-edge items-center">
        <input id="search" type="search" placeholder="Search player or team…" value="${esc(state.search)}"
          class="bg-pitch border border-edge rounded-lg px-3 py-2 text-sm w-full sm:w-56 focus:outline-none focus:border-emerald-500/60" />
        <select id="position" class="bg-pitch border border-edge rounded-lg px-3 py-2 text-sm w-full sm:w-auto focus:outline-none focus:border-emerald-500/60">
          ${["ALL", "GKP", "DEF", "MID", "FWD"].map((p) => `<option value="${p}" ${state.position === p ? "selected" : ""}>${p === "ALL" ? "All positions" : p}</option>`).join("")}
        </select>
        <select id="sort" class="bg-pitch border border-edge rounded-lg px-3 py-2 text-sm w-full sm:w-auto focus:outline-none focus:border-emerald-500/60">
          <option value="expected_points" ${state.sort === "expected_points" ? "selected" : ""}>Sort: expected points</option>
          <option value="component_estimate" ${state.sort === "component_estimate" ? "selected" : ""}>Sort: component estimate</option>
          <option value="three_week_predicted" ${state.sort === "three_week_predicted" ? "selected" : ""}>Sort: 3-week average</option>
          <option value="predicted_points" ${state.sort === "predicted_points" ? "selected" : ""}>Sort: predicted points</option>
          <option value="points_per_million" ${state.sort === "points_per_million" ? "selected" : ""}>Sort: points per £m</option>
          <option value="ownership" ${state.sort === "ownership" ? "selected" : ""}>Sort: ownership</option>
          <option value="price" ${state.sort === "price" ? "selected" : ""}>Sort: price</option>
        </select>
        <label class="flex w-full sm:w-auto items-center gap-2 text-sm text-slate-400 cursor-pointer select-none">
          <input id="hide-unavailable" type="checkbox" ${state.hideUnavailable ? "checked" : ""} class="accent-emerald-500" />
          Hide &lt;50% availability
        </label>
        <span class="w-full text-right sm:w-auto sm:ml-auto text-xs text-slate-500">${players.length} players</span>
      </div>

      ${forecastScatter(players, gw)}

      <div class="md:hidden px-4 py-2 text-[11px] text-slate-400">Tap a player for full raw stats and model inputs.</div>

      <div class="overflow-x-visible md:overflow-x-auto">
        <table class="w-full text-sm">
          <thead>
            <tr class="text-left text-[11px] uppercase tracking-wider text-slate-500 border-b border-edge">
              ${helpHeader("#", "rank")}
              ${helpHeader("Player", "player", false, true)}
              ${helpHeader("Fixture", "fixture")}
              ${helpHeader("£m", "price", true)}
              ${helpHeader("Own%", "ownership", true)}
              ${helpHeader("Min(3)", "minutes", true)}
              ${helpHeader("Pts(3)", "points", true)}
              ${helpHeader("xG(5)", "xg", true)}
              ${helpHeader("xGB", "xgb", true)}
              ${helpHeader("LGB", "lgb", true)}
              ${helpHeader("Pred", "predicted", true)}
              ${helpHeader("Component", "component", true)}
              ${helpHeader("3W Avg", "threeWeek", true)}
              ${helpHeader("Expected", "expected", true, true)}
            </tr>
          </thead>
          <tbody>
            ${players.slice(0, 100).map((p, i) => `
              <tr data-player="${p.id}" class="player-row border-b border-edge/60 hover:bg-white/[0.03] cursor-pointer ${availability(p) < 1 ? "opacity-60" : ""}">
                <td class="hidden md:table-cell px-4 py-2.5 text-slate-500 text-xs">${i + 1}</td>
                <td class="align-top md:align-middle px-2 py-3 sm:px-4 sm:py-2.5">
                  <div class="flex items-start md:items-center gap-2">
                    <div class="pt-0.5 md:pt-0">${posBadge(p.position)}</div>
                    <div class="min-w-0">
                      <div class="font-semibold text-white break-words">${esc(p.name)}${p.news ? ` <span class="text-amber-400" title="${esc(p.news)}">⚠</span>` : ""}</div>
                      <div class="text-[11px] text-slate-500">${esc(p.team)}</div>
                      <div class="md:hidden mt-1 text-[11px] text-slate-400">${fixtureCell(p)}</div>
                      <div class="md:hidden mt-1 text-[11px] text-slate-400">£${fmt(p.price)}m · ${fmt(p.ownership)}% owned</div>
                      <div class="md:hidden mt-1 text-[11px] text-slate-400">Min(3) ${fmt(p.form.minutes_last3_avg, 0)} · Pts(3) ${fmt(p.form.points_last3_avg)} · xG(5) ${fmt(p.form.xg_last5)}</div>
                      <div class="md:hidden mt-1 text-[11px] text-slate-400">XGB ${fmt(p.xgb_points)} · LGB ${fmt(p.lgb_points)} · Pred <span class="text-slate-300">${fmt(p.predicted_points)}</span></div>
                      <div class="md:hidden mt-1 text-[11px] text-slate-400">Component ${fmt(p.component_estimate?.total, 2)}</div>
                      <div class="md:hidden mt-1 text-[11px] text-slate-400">3W Avg <span class="text-emerald-300 font-semibold">${fmt(p.three_week_predicted)}</span></div>
                    </div>
                  </div>
                </td>
                <td class="hidden md:table-cell px-4 py-2.5 text-xs whitespace-nowrap">${fixtureCell(p)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-300">${fmt(p.price)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-400">${fmt(p.ownership)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-400">${fmt(p.form.minutes_last3_avg, 0)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-400">${fmt(p.form.points_last3_avg)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-400">${fmt(p.form.xg_last5)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-500">${fmt(p.xgb_points)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-500">${fmt(p.lgb_points)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right font-semibold text-slate-200">${fmt(p.predicted_points)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-200">${fmt(p.component_estimate?.total, 2)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right font-semibold text-emerald-300">${fmt(p.three_week_predicted)}</td>
                <td class="align-top md:align-middle px-2 py-3 sm:px-4 sm:py-2.5 text-right font-black text-emerald-400">${fmt(p.expected_points)}</td>
              </tr>`).join("")}
          </tbody>
        </table>
        ${players.length > 100 ? `<div class="p-3 text-center text-xs text-slate-500">showing top 100 of ${players.length} — narrow with search/filters</div>` : ""}
      </div>
    </section>

    <footer class="mt-8 text-xs text-slate-600 leading-relaxed">
      <p>Predicted points = average of XGBoost and LightGBM models trained on raw per-match player data
      (minutes, xG, xA, BPS, creativity, influence, threat) from the ${model.seasons ? esc(model.seasons.join(", ")) : "recent"} season(s).
      Expected points = predicted × chance of playing. 3W Avg is the mean weekly ensemble prediction over the target and next two gameweeks
      (each week sums all fixtures; blank weeks count as zero). Fixture difficulty ratings (FDR) from the official FPL API.</p>
      <p class="mt-1">Holdout MAE ≈ ${fmt(model.blend?.mae, 2)} pts/player-match. Models are probabilistic — not fantasy advice guarantees. Data: fantasy.premierleague.com.</p>
    </footer>
  `;

  document.getElementById("search").addEventListener("input", (e) => { state.search = e.target.value; rerender(); });
  document.getElementById("position").addEventListener("change", (e) => { state.position = e.target.value; rerender(); });
  document.getElementById("sort").addEventListener("change", (e) => { state.sort = e.target.value; rerender(); });
  document.getElementById("hide-unavailable").addEventListener("change", (e) => { state.hideUnavailable = e.target.checked; rerender(); });

  wireScatter();
  document.querySelectorAll("[data-player]").forEach((el) =>
    el.addEventListener("click", () => openDrawer(Number(el.dataset.player))));
}

function rerender() {
  const focus = document.activeElement?.id;
  const caret = document.activeElement?.selectionStart;
  render();
  if (["search", "position", "sort", "hide-unavailable"].includes(focus)) {
    const el = document.getElementById(focus);
    el.focus();
    if (focus === "search" && caret != null) el.setSelectionRange(caret, caret);
  }
}

function fplReports(p, gw, reports) {
  const latest = reports?.latest, before = reports?.before;
  const stamp = (s) => esc(String(s).replace('T', ' ').replace(/\.\d+Z$/, 'Z').replace(/Z$/, ' UTC'));
  const block = (s) => {
    const item = s.players?.[p.id];
    if (!item) return 'Player not listed in this capture.';
    const chance = gw.id === s.current_round ? item.chance_of_playing_this_round : gw.id === s.next_round ? item.chance_of_playing_next_round : null;
    const rank = (v) => Number.isInteger(v) && v > 0 ? `#${v}` : 'Not listed';
    let link = '';
    try {
      const u = new URL(item.scout_news_link);
      if (u.protocol === 'https:') link = ` · <a class="underline" href="${esc(u.href)}" target="_blank" rel="noopener noreferrer">News source</a>`;
    } catch { /* FPL does not always publish a link. */ }
    const status = {a:'Available', d:'Doubtful', i:'Injured', s:'Suspended', u:'Unavailable', n:'Not available'}[item.status] || item.status || 'Not listed';
    return `<div class="mt-1">${esc(status)} · GW${esc(gw.id)} chance of playing: ${chance == null ? 'Not published' : `${esc(chance)}%`}</div>
      <div>${esc(item.news || 'No FPL news note.')}${item.news_added && item.news ? ` · Note dated ${stamp(item.news_added)}` : ''}${link}</div>
      <div class="mt-1">Penalties: ${rank(item.penalties_order)} · Direct free kicks: ${rank(item.direct_freekicks_order)} · Corners / indirect free kicks: ${rank(item.corners_and_indirect_freekicks_order)}</div>`;
  };
  const same = latest && before && latest.captured_at === before.captured_at;
  return `<section class="mt-4 rounded-lg border border-edge p-3 text-xs text-slate-300"><h3 class="font-bold text-white">FPL reports</h3>
    <div class="mt-2 font-semibold">Latest capture${latest ? ` · ${stamp(latest.captured_at)}` : ''}</div>${latest ? block(latest) : 'No archived capture available.'}
    <div class="mt-2 font-semibold">Last capture before the GW${esc(gw.id)} deadline</div>
    ${same ? 'Same as latest capture.' : before ? `${stamp(before.captured_at)}${block(before)}` : 'No pre-deadline capture available.'}
    <p class="mt-2 text-slate-400">Orders are listed roles, not guarantees. The rankings use availability at prediction time; these news notes and set-piece ranks are context, not model inputs.</p></section>`;
}

function componentPanel(c, gw) {
  if (!c) return '<p class="mt-3 text-xs text-slate-400">Component estimate unavailable for this forecast.</p>';
  const groups = [['Appearance', c.appearance], ['Attack (goals + assists)', c.attack], ['Defence (clean sheets, concessions + contributions)', c.defence], ['Saves (including penalties)', c.saves], ['Bonus', c.bonus], ['Deductions (cards, own goals + missed penalties)', c.deductions]];
  return `<section class="mt-3 rounded-lg border border-edge p-3 text-sm"><div class="flex justify-between gap-2"><h3 class="font-semibold text-white">GW${esc(gw)} component estimate</h3><strong class="text-white">${fmt(c.total, 2)} pts</strong></div>
    <dl class="mt-2 space-y-1">${groups.map(([label, v]) => `<div class="flex justify-between gap-3 text-xs text-slate-300"><dt>${label}</dt><dd class="tabular-nums">${fmt(v, 2)}</dd></div>`).join('')}</dl>
    <p class="mt-2 text-xs text-slate-400">Separate forecast, not used for ranking. Uses recent playing time and fixture context, not the latest injury news or set-piece order. Figures are rounded.</p></section>`;
}

function openDrawer(id, trigger = null) {
  const p = DATA.players.find((x) => x.id === id);
  if (!p) return;
  const f = p.features || {};
  const rows = [
    ["Minutes (last 3 avg)", fmt(f.minutes_last3_avg)],
    ["Start rate (last 5)", f.starts_last5 != null ? `${Math.round(f.starts_last5 * 100)}%` : "—"],
    ["Points (last 3 avg)", fmt(f.points_last3_avg)],
    ["Points (last 5 avg)", fmt(f.points_last5_avg)],
    ["Goals (last 5)", fmt(f.goals_last5, 0)],
    ["Assists (last 5)", fmt(f.assists_last5, 0)],
    ["xG (last 5)", fmt(f.xg_last5, 2)],
    ["xA (last 5)", fmt(f.xa_last5, 2)],
    ["BPS (last 3 avg)", fmt(f.bps_last3_avg)],
    ["Creativity (last 3)", fmt(f.creativity_last3_avg)],
    ["Influence (last 3)", fmt(f.influence_last3_avg)],
    ["Threat (last 3)", fmt(f.threat_last3_avg)],
    ["Goals p90 (season)", fmt(f.goals_p90, 2)],
    ["Assists p90 (season)", fmt(f.assists_p90, 2)],
    ["xG p90 (season)", fmt(f.xg_p90, 2)],
    ["xA p90 (season)", fmt(f.xa_p90, 2)],
    ["Points p90 (season)", fmt(f.points_p90, 2)],
    ["BPS p90 (season)", fmt(f.bps_p90)],
    ["Season apps", fmt(f.season_apps, 0)],
    ["Season minutes", fmt(f.season_minutes, 0)],
  ];

  const horizonWeeks = [
    {
      name: DATA.gameweek.name,
      fixture: p.fixture,
      fixtures: p.fixtures,
      predicted_points: p.predicted_points,
      expected_points: p.expected_points,
    },
    ...(p.additional_weeks || []),
  ];

  const panel = document.getElementById("drawer-panel");
  panel.innerHTML = `
    <div class="flex items-start justify-between mb-1">
      <div>
        <div class="flex items-center gap-2 mb-1">${posBadge(p.position)} <span class="text-xs text-slate-500">${esc(p.team)}</span></div>
        <h2 class="text-2xl font-black text-white">${esc(p.name)}</h2>
      </div>
      <button id="drawer-close" aria-label="Close player details" class="text-slate-500 hover:text-white text-2xl leading-none">&times;</button>
    </div>
    ${p.news ? `<div class="mt-3 text-xs bg-amber-500/10 border border-amber-500/30 text-amber-300 rounded-lg p-3">At prediction time: ${esc(p.news)}${p.chance_of_playing != null ? ` — ${p.chance_of_playing}% chance of playing` : ""}</div>` : ""}

    ${fplReports(p, DATA.gameweek, DATA.fpl_reports)}
    <div class="grid grid-cols-3 gap-2 mt-5">
      <div class="bg-pitch rounded-lg p-3 text-center border border-edge">
        <div class="text-lg font-black text-emerald-400">${fmt(p.expected_points)}</div>
        <div class="text-[10px] uppercase tracking-wide text-slate-500 mt-1">Expected pts</div>
      </div>
      <div class="bg-pitch rounded-lg p-3 text-center border border-edge">
        <div class="text-lg font-black text-white">${fmt(p.predicted_points)}</div>
        <div class="text-[10px] uppercase tracking-wide text-slate-500 mt-1">Predicted pts</div>
      </div>
      <div class="bg-pitch rounded-lg p-3 text-center border border-edge">
        <div class="text-lg font-black text-white">${fmt(p.points_per_million)}</div>
        <div class="text-[10px] uppercase tracking-wide text-slate-500 mt-1">Pts / £m</div>
      </div>
    </div>

    ${componentPanel(p.component_estimate, DATA.gameweek.id)}
    <div class="mt-5 text-sm">
      <div class="text-xs uppercase tracking-wider text-slate-500 mb-2">Target gameweek fixtures</div>
      <div class="bg-pitch rounded-lg p-3 border border-edge">${fixtureDetails(p)}</div>
    </div>

    <div class="mt-5 text-sm">
      <div class="text-xs uppercase tracking-wider text-slate-500 mb-2">3-week prediction horizon</div>
      <div class="grid grid-cols-2 gap-2">
        <div class="bg-pitch rounded-lg p-3 text-center border border-edge">
          <div class="text-lg font-black text-emerald-400">${fmt(p.three_week_predicted)}</div>
          <div class="text-[10px] uppercase tracking-wide text-slate-500 mt-1">3W avg predicted</div>
        </div>
        <div class="bg-pitch rounded-lg p-3 text-center border border-edge">
          <div class="text-lg font-black text-white">${fmt(p.three_week_expected)}</div>
          <div class="text-[10px] uppercase tracking-wide text-slate-500 mt-1">3W avg expected</div>
        </div>
      </div>
      <div class="mt-2 bg-pitch rounded-lg border border-edge divide-y divide-edge/60">
        ${horizonWeeks.map((w) => `<div class="px-3 py-2">
          <div class="flex items-center justify-between gap-3 text-xs">
            <span class="text-slate-300 font-medium">${esc(w.name)}</span>
            <span class="text-slate-200 tabular-nums">${fmt(w.predicted_points)} pred · ${fmt(w.expected_points)} exp</span>
          </div>
          <div class="mt-1">${fixtureDetails(w)}</div>
        </div>`).join("")}
      </div>
      <p class="mt-2 text-[11px] leading-relaxed text-slate-500">Up to three gameweeks; current completed form is reused with each fixture. Double gameweeks sum all fixture predictions within the week; blank weeks count as zero in the average.</p>
    </div>

    <div class="mt-5 text-sm">
      <div class="text-xs uppercase tracking-wider text-slate-500 mb-2">Model inputs (first target fixture)</div>
      <div class="bg-pitch rounded-lg border border-edge divide-y divide-edge/60">
        ${rows.map(([k, v]) => `<div class="flex justify-between px-3 py-1.5"><span class="text-slate-400">${k}</span><span class="text-slate-200 font-medium tabular-nums">${v}</span></div>`).join("")}
      </div>
    </div>

    <div class="mt-5 text-sm">
      <div class="text-xs uppercase tracking-wider text-slate-500 mb-2">Target GW per-model totals</div>
      <div class="grid grid-cols-2 gap-2">
        <div class="bg-pitch rounded-lg p-3 text-center border border-edge">
          <div class="font-bold text-white">${fmt(p.xgb_points, 2)}</div>
          <div class="text-[10px] text-slate-500 mt-0.5">XGBoost</div>
        </div>
        <div class="bg-pitch rounded-lg p-3 text-center border border-edge">
          <div class="font-bold text-white">${fmt(p.lgb_points, 2)}</div>
          <div class="text-[10px] text-slate-500 mt-0.5">LightGBM</div>
        </div>
      </div>
    </div>

    <div class="mt-6 text-[11px] text-slate-600">
      £${fmt(p.price)}m · ${fmt(p.ownership)}% ownership · ${p.total_points_season} season points
    </div>
  `;
  document.getElementById("drawer").classList.remove("hidden");
  const close = document.getElementById("drawer-close");
  close.addEventListener("click", closeDrawer);
  drawerTrigger = trigger;
  if (trigger) close.focus();
  document.getElementById("drawer-backdrop").addEventListener("click", closeDrawer);
}

function closeDrawer() {
  document.getElementById("drawer").classList.add("hidden");
  drawerTrigger?.focus();
  drawerTrigger = null;
}

document.addEventListener("keydown", (e) => { if (e.key === "Escape") closeDrawer(); });

init();
