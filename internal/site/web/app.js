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

const SORT_METRICS = {
  expected_points: { label: "Expected points", unit: "pts" },
  component_estimate: { label: "Component estimate", unit: "pts" },
  three_week_predicted: { label: "3-week average", unit: "pts" },
  predicted_points: { label: "Predicted points", unit: "pts" },
  points_per_million: { label: "Points per £m" },
  ownership: { label: "Ownership", unit: "%", maxHighlight: 20 },
  price: { label: "Price", unit: "£m", lowerPercentile: 50 },
};

let DATA = null;
const plotScales = {};
let drawerTrigger;
let state = {
  search: "",
  position: "ALL",
  sort: "expected_points",
  hideUnavailable: true,
  view: "points",
  stage: "scope",
  team: "ALL",
  matchup: null,
  shortlist: [],
};

const SHORTLIST_KEY = "better-fpl-shortlist-v1";
const LEGACY_SHORTLIST_KEY = "better-fpl-basket-v1";

function loadShortlist() {
  try {
    const saved = JSON.parse(localStorage.getItem(SHORTLIST_KEY) || localStorage.getItem(LEGACY_SHORTLIST_KEY) || "{}");
    if (saved.gameweek !== DATA.gameweek.id) return;
    const validIDs = new Set(DATA.players.map((p) => p.id));
    const ids = Array.isArray(saved.players) ? saved.players.filter((id) => validIDs.has(id)) : [];
    state.shortlist = [...new Set(ids)].slice(0, 6);
  } catch { /* A blocked or malformed local store starts an empty shortlist. */ }
}

function saveShortlist() {
  try {
    localStorage.setItem(SHORTLIST_KEY, JSON.stringify({
      gameweek: DATA.gameweek.id,
      players: state.shortlist,
    }));
  } catch { /* The shortlist still works for this session without storage. */ }
}

function shortlistPlayers() {
  return state.shortlist.map((id) => DATA.players.find((p) => p.id === id)).filter(Boolean);
}

function inShortlist(id) {
  return state.shortlist.includes(id);
}

function setStage(stage) {
  state.stage = stage;
  render();
  window.scrollTo({ top: 0, behavior: "smooth" });
}

function toggleShortlist(id) {
  const removing = inShortlist(id);
  if (!removing && state.shortlist.length >= 6) return;
  state.shortlist = removing ? state.shortlist.filter((playerID) => playerID !== id) : [...state.shortlist, id];
  saveShortlist();
  render();
}

function comparisonView() {
  const players = shortlistPlayers();
  if (!players.length) return `<section class="rounded-xl border border-edge bg-panel/60 p-10 text-center"><h2 class="text-xl font-bold text-white">Your shortlist is empty</h2><p class="mt-2 text-sm text-slate-400">Add a few players during Analyse, then return here to compare them.</p><button type="button" data-analyse-stage class="mt-5 rounded-lg bg-teal-400 px-4 py-2 text-sm font-bold text-slate-950">Analyse players →</button></section>`;
  const rows = [
    ["Position", (p) => p.position], ["Club", (p) => p.team], ["Price", (p) => `£${fmt(p.price)}m`],
    ["Availability", (p) => p.chance_of_playing == null ? (availability(p) ? "Available" : "Unavailable") : `${p.chance_of_playing}%`],
    ["Minutes · last 3", (p) => fmt(p.features.minutes_last3_avg, 0)],
    ["Start rate · last 5", (p) => p.features.starts_last5 == null ? "—" : `${Math.round(p.features.starts_last5 * 100)}%`],
    ["xG + xA · last 5", (p) => fmt((p.features.xg_last5 || 0) + (p.features.xa_last5 || 0), 2)],
    ["Expected pts · target GW", (p) => fmt(p.expected_points, 2)],
    ["Predicted avg · 3 GW", (p) => fmt(p.three_week_predicted, 2)],
    ["Next fixture", (p) => p.fixture?.is_blank ? "Blank" : `${p.fixture?.opponent || "—"} (${p.fixture?.is_home ? "H" : "A"})`],
  ];
  return `<section aria-labelledby="compare-heading">
    <div class="flex flex-wrap items-end justify-between gap-3"><div><div class="text-[11px] font-bold uppercase tracking-[0.2em] text-teal-400">Compare</div><h2 id="compare-heading" class="mt-2 text-2xl font-black text-white">Your shortlist, side by side</h2><p class="mt-2 max-w-2xl text-sm text-slate-400">Weigh the trade-offs across the same horizon. The app won’t choose a winner from tiny forecast differences.</p></div><button type="button" data-analyse-stage class="rounded-lg border border-edge px-3 py-2 text-xs font-semibold text-slate-300 hover:border-teal-400">← Analyse</button></div>
    <div class="mt-5 overflow-x-auto rounded-xl border border-edge bg-panel/70">
      <table class="w-full min-w-[46rem] border-collapse text-sm"><caption class="sr-only">Comparison of players in your shortlist</caption>
        <thead><tr class="border-b border-edge bg-teal-500/[0.06]"><th scope="col" class="w-40 p-4 text-left text-xs uppercase tracking-wider text-slate-500">Decision factor</th>${players.map((p) => `<th scope="col" class="min-w-40 p-4 text-left align-top"><div class="flex items-center gap-2">${posBadge(p.position)}<button type="button" data-full-player="${p.id}" class="font-bold text-white hover:text-teal-300">${esc(p.name)}</button></div><div class="mt-1 text-xs font-normal text-slate-500">${esc(p.team)}</div></th>`).join("")}</tr></thead>
        <tbody>${rows.map(([label, value]) => `<tr class="border-b border-edge/60"><th scope="row" class="p-4 text-left text-xs font-medium text-slate-500">${label}</th>${players.map((p) => `<td class="p-4 tabular-nums text-slate-200">${esc(value(p))}</td>`).join("")}</tr>`).join("")}
          <tr><th scope="row" class="p-4 text-left text-xs font-medium text-slate-500">Shortlist</th>${players.map((p) => `<td class="p-3"><button type="button" data-shortlist="${p.id}" class="text-[11px] text-slate-500 underline hover:text-rose-300">Remove ${esc(p.name)}</button></td>`).join("")}</tr>
        </tbody>
      </table>
    </div>
    <p class="mt-3 text-xs leading-relaxed text-slate-500">This is a personal shortlist, not a validated FPL squad. It does not check your budget, formation, club limits or available transfers. The shortlist is stored only in this browser for ${esc(DATA.gameweek.name)}.</p>
  </section>`;
}

function shortlistButton(p, variant = "compact") {
  const added = inShortlist(p.id);
  const full = state.shortlist.length >= 6 && !added;
  const prominent = variant === "table";
  const label = added ? "✓ Added" : full ? "Shortlist full" : prominent ? "+ Add" : "+";
  const classes = full
    ? "cursor-not-allowed border-edge text-slate-600 opacity-50"
    : added
      ? "border-teal-400/60 bg-teal-400/15 text-teal-200"
      : prominent
        ? "border-teal-300 bg-teal-400 text-slate-950 shadow-[0_0_0_3px_rgba(45,212,191,0.10)] hover:bg-teal-300"
        : "border-teal-400/50 bg-teal-400/10 text-teal-300 hover:border-teal-300 hover:bg-teal-400/20";
  return `<button type="button" data-shortlist="${p.id}" aria-pressed="${added}" aria-label="${added ? "Remove" : "Add"} ${esc(p.name)} ${added ? "from" : "to"} shortlist" title="${full ? "Shortlist is full (6 players)" : added ? "Remove from shortlist" : "Add to shortlist"}" ${full ? "disabled" : ""} class="inline-flex min-w-[2.5rem] items-center justify-center whitespace-nowrap rounded-md border px-2.5 py-1.5 text-xs font-extrabold transition-colors ${classes}">${label}${variant === "drawer" ? added ? " · Remove" : " to shortlist" : ""}</button>`;
}

function shortlistBar() {
  const players = shortlistPlayers();
  return `<section class="sticky bottom-3 z-30 mt-6 rounded-xl border border-teal-500/30 bg-[#0d1424]/95 p-3 shadow-2xl backdrop-blur" aria-label="Player shortlist">
    <div class="flex flex-wrap items-center gap-2"><div class="mr-auto px-2"><div class="text-xs font-bold text-white">Your shortlist <span class="ml-1 text-teal-300">${players.length}/6</span></div><div class="mt-0.5 text-[11px] text-slate-500">${players.length ? players.map((p) => esc(p.name)).join(" · ") : "Add players during Analyse to build a shortlist."}</div></div>
      ${state.stage === "analyse" ? `<button type="button" data-compare class="rounded-lg bg-teal-400 px-4 py-2 text-xs font-bold text-slate-950 hover:bg-teal-300" ${players.length < 2 ? "disabled" : ""}>Compare shortlist${players.length ? ` (${players.length})` : ""} →</button>` : `<button type="button" data-analyse-stage class="rounded-lg border border-teal-400/40 px-3 py-2 text-xs font-bold text-teal-300 hover:bg-teal-400/10">← Analyse players</button>`}
    </div>
  </section>`;
}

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
  loadShortlist();
  for (const key of Object.keys(SORT_METRICS)) {
    const values = DATA.players.map((p) => metricValue(p, key));
    const { maxHighlight } = SORT_METRICS[key];
    if (maxHighlight !== undefined) values.push(maxHighlight);
    plotScales[key] = scatterScale(values);
  }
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
  if (state.team !== "ALL") players = players.filter((p) => p.team === state.team);
  const value = (p) => metricValue(p, state.sort);
  players.sort((a, b) => (value(b) ?? -Infinity) - (value(a) ?? -Infinity));
  return players;
}

function metricValue(p, key) {
  return key === "component_estimate" ? p.component_estimate?.total : p[key];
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

function scatterScale(values) {
  // Per-metric domains are computed from the full gameweek, not the filtered set.
  let min = 0, max = 0;
  for (const v of values.filter(Number.isFinite)) {
    min = Math.min(min, v);
    max = Math.max(max, v);
  }
  if (min === max) max = 1;
  const roughStep = (max - min) / 5;
  const magnitude = 10 ** Math.floor(Math.log10(roughStep));
  const step = [1, 2, 5, 10].map((n) => n * magnitude).find((v) => v >= roughStep);
  const first = Math.floor(min / step), last = Math.ceil(max / step);
  const pct = (v) => (v / step - first) / (last - first) * 100;
  const ticks = Array.from({ length: last - first + 1 }, (_, i) => {
    const value = (first + i) * step;
    return { at: pct(value), label: Number(value.toPrecision(6)) };
  });
  return { min: first * step, max: last * step, pct, ticks };
}

function percentile(values, fraction) {
  const sorted = values.sort((a, b) => a - b);
  const rank = (sorted.length - 1) * fraction;
  const lower = Math.floor(rank);
  return sorted[lower] + (sorted[Math.ceil(rank)] - sorted[lower]) * (rank - lower);
}

function forecastScatter(players, gw) {
  // Keep a meaningful comparison instead of plotting expected points against itself.
  const xKey = state.sort === "expected_points" ? "component_estimate" : state.sort;
  const { label, unit, lowerPercentile, maxHighlight } = SORT_METRICS[xKey];
  const lowerIsBetter = lowerPercentile !== undefined || maxHighlight !== undefined;
  const axisLabel = `${label}${unit ? ` (${unit})` : ""}`;
  const value = (p) => metricValue(p, xKey);
  const y = plotScales.expected_points, x = plotScales[xKey];
  const points = players.filter((p) => Number.isFinite(p.expected_points) && Number.isFinite(value(p)))
    .sort((a, b) => value(a) - value(b) || a.expected_points - b.expected_points || a.id - b.id);
  const missing = players.length - points.length;
  const equality = xKey === "component_estimate";
  const lo = Math.max(x.min, y.min), hi = Math.min(x.max, y.max);
  const xCutoff = maxHighlight ?? (points.length ? percentile(points.map(value), (lowerPercentile ?? 95) / 100) : 0);
  const yCutoff = points.length ? percentile(points.map((p) => p.expected_points), 0.95) : 0;
  const xEdge = x.pct(xCutoff), boxHeight = 100 - y.pct(yCutoff);
  const boxLeft = lowerIsBetter ? 0 : xEdge, boxRight = lowerIsBetter ? xEdge : 100;
  const boxWidth = boxRight - boxLeft;
  // A zero cutoff (common for ownership) collapses the box to a boundary line.
  const highlight = boxWidth > 0 && boxHeight > 0
    ? `<rect class="scatter-upper-box" x="${boxLeft}" y="0" width="${boxWidth}" height="${boxHeight}" vector-effect="non-scaling-stroke" />`
    : `<line class="scatter-upper-box" x1="${boxLeft}" y1="0" x2="${boxRight}" y2="${boxHeight}" stroke-width="3" stroke-linecap="round" vector-effect="non-scaling-stroke" />`;
  const inBox = points.filter((p) =>
    (lowerIsBetter ? value(p) <= xCutoff : value(p) >= xCutoff) && p.expected_points >= yCutoff).length;
  const boxLabel = maxHighlight !== undefined
    ? `${label} ≤ ${maxHighlight}${unit} and top 5% expected points`
    : lowerPercentile ? `Bottom ${lowerPercentile}% ${label.toLowerCase()} and top 5% expected points` : "Top 5% on both axes";
  const boxHelp = maxHighlight !== undefined
    ? `The ${label.toLowerCase()} cutoff is fixed at ${maxHighlight}${unit}.`
    : lowerPercentile
      ? `The highlight marks values at or below the ${lowerPercentile}th percentile on X and at or above the 95th percentile on Y.`
      : "The highlight starts at the 95th percentile on each axis.";
  return `<section class="border-b border-edge p-4" aria-labelledby="scatter-heading">
    <h2 id="scatter-heading" class="text-sm font-bold text-white">${esc(gw.name)}: Expected points vs. ${esc(label.toLowerCase())}</h2>
    <p class="mt-1 text-xs text-slate-400">The Sort menu changes the horizontal axis; expected points stay on the vertical axis. ${state.sort === "expected_points" ? "The default compares against the component estimate. " : ""}${equality ? "The dashed line marks equal estimates." : ""}</p>
    ${points.length ? `<div class="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-slate-300">
      ${Object.entries(PLOT_COLORS).map(([pos, color]) => `<span class="inline-flex items-center gap-1.5"><span class="h-2 w-2 rounded-full" style="background:${color}"></span>${pos}</span>`).join("")}
      <span>${points.length} plotted${missing ? ` · ${missing} missing a value` : ""}</span>
      <span class="inline-flex items-center gap-1.5"><span class="h-2.5 w-2.5 rounded-sm border border-emerald-400/60 bg-emerald-400/20"></span>${esc(boxLabel)} (${inBox} of ${points.length})</span>
    </div>
    <div class="scatter-frame bg-pitch/60 border border-edge rounded-lg mt-3">
      <div class="scatter-y-title">Expected points (pts)</div>
      <div id="forecast-scatter" class="scatter-plot" role="group" aria-label="Player forecast scatter plot" aria-describedby="scatter-help">
        <svg class="absolute inset-0 h-full w-full pointer-events-none" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
          <path d="${x.ticks.map(({ at }) => `M${at} 0V100`).join(" ")} ${y.ticks.map(({ at }) => `M0 ${100 - at}H100`).join(" ")}" stroke="#334155" vector-effect="non-scaling-stroke" />
          ${highlight}
          ${equality ? `<line x1="${x.pct(lo)}" y1="${100 - y.pct(lo)}" x2="${x.pct(hi)}" y2="${100 - y.pct(hi)}" stroke="#94a3b8" stroke-dasharray="4 4" vector-effect="non-scaling-stroke" />` : ""}
        </svg>
        ${x.ticks.map(({ at, label }) => `<span aria-hidden="true" class="scatter-x-tick" style="left:${at}%">${label}</span>`).join("")}
        ${y.ticks.map(({ at, label }) => `<span aria-hidden="true" class="scatter-y-tick" style="bottom:${at}%">${label}</span>`).join("")}
        ${points.map((p, i) => `<button type="button" class="scatter-dot" data-plot-player="${p.id}" tabindex="${i === 0 ? 0 : -1}"
          style="left:${x.pct(value(p))}%;bottom:${y.pct(p.expected_points)}%;color:${PLOT_COLORS[p.position] || "#cbd5e1"}"
          data-tooltip="${esc(`${p.name} (${fmt(value(p))}, ${fmt(p.expected_points)})`)}"
          aria-label="${esc(`${p.name} (${p.team}, ${p.position}): ${axisLabel} ${fmt(value(p), 2)}, expected points ${fmt(p.expected_points, 2)}`)}"></button>`).join("")}
        <div class="scatter-tooltip" hidden aria-hidden="true"></div>
      </div>
      <div class="scatter-x-title">${esc(axisLabel)}</div>
    </div>
    <p id="scatter-help" class="mt-2 text-xs text-slate-400">${boxHelp} Percentiles use the players shown. Hover or focus a dot to see (X, Y). Use arrow keys to move between dots, or select one for player details.</p>` : `
    <p class="mt-3 text-sm text-slate-300">${players.length ? "None of the matching players have both values." : "No players match the current filters."}</p>`}
  </section>`;
}

function wireScatter() {
  const plot = document.getElementById("forecast-scatter");
  if (!plot) return;
  const dots = [...plot.querySelectorAll(".scatter-dot")];
  const tooltip = plot.querySelector(".scatter-tooltip");
  let active = 0;
  let hovered = null, focused = null;
  const showTooltip = () => {
    const dot = hovered || focused;
    tooltip.hidden = !dot;
    if (!dot) return;
    tooltip.textContent = dot.dataset.tooltip;
    const left = Math.max(0, Math.min(dot.offsetLeft - tooltip.offsetWidth / 2, plot.clientWidth - tooltip.offsetWidth));
    const top = dot.offsetTop - tooltip.offsetHeight - 12;
    tooltip.style.left = `${left}px`;
    tooltip.style.top = `${top < 0 ? dot.offsetTop + 12 : top}px`;
  };
  plot.addEventListener("pointerover", (e) => {
    if (!e.target.matches(".scatter-dot")) return;
    hovered = e.target;
    showTooltip();
  });
  plot.addEventListener("pointerout", (e) => {
    if (e.target !== hovered) return;
    hovered = null;
    showTooltip();
  });
  plot.addEventListener("focusin", (e) => {
    if (!e.target.matches(".scatter-dot")) return;
    dots[active].tabIndex = -1;
    active = dots.indexOf(e.target);
    dots[active].tabIndex = 0;
    focused = e.target;
    hovered = null;
    showTooltip();
  });
  plot.addEventListener("focusout", () => {
    focused = null;
    showTooltip();
  });
  plot.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      hovered = focused = null;
      showTooltip();
      return;
    }
    if (!["ArrowLeft", "ArrowUp", "ArrowRight", "ArrowDown"].includes(e.key)) return;
    const offset = e.key === "ArrowLeft" || e.key === "ArrowUp" ? -1 : 1;
    e.preventDefault();
    dots[(active + offset + dots.length) % dots.length].focus();
  });
  plot.addEventListener("click", (e) => {
    if (e.target.matches(".scatter-dot")) openDrawer(Number(e.target.dataset.plotPlayer), e.target);
  });
}

function fixtureKey(f) {
  return `${f.team_id}-${f.opponent_id}-${f.kickoff}`;
}

function fixtureWorkspace() {
  const fixtures = (DATA.fixtures || []).filter((f) => Number.isFinite(f.attack_xg_xa_per_match) && Number.isFinite(f.defence_xg_against_per_match));
  if (!fixtures.length) {
    return `<section class="p-8 text-center text-sm text-slate-400">Fixture indicators aren’t available for this gameweek. Run the dataset and predict steps to generate them.</section>`;
  }
  const scale = (key) => {
    const values = fixtures.map((f) => f[key]);
    const min = Math.min(...values), max = Math.max(...values);
    const padding = Math.max((max - min) * 0.16, 0.15);
    const low = Math.max(0, min - padding);
    let high = max + padding;
    if (high === low) high = low + 1;
    return { low, high, mean: values.reduce((a, b) => a + b, 0) / values.length, pct: (v) => (v - low) / (high - low) * 100 };
  };
  const x = scale("attack_xg_xa_per_match"), y = scale("defence_xg_against_per_match");
  // Reserve room for labels at the plot edges instead of clipping them.
  const position = (f) => `left:${12 + x.pct(f.attack_xg_xa_per_match) * 0.76}%;bottom:${10 + y.pct(f.defence_xg_against_per_match) * 0.78}%`;
  const guide = (axis, value) => axis === x ? 12 + axis.pct(value) * 0.76 : 10 + axis.pct(value) * 0.78;
  return `<section id="fixture-workspace" aria-labelledby="fixture-heading">
    <div class="p-5 sm:p-7 border-b border-edge bg-gradient-to-br from-teal-500/[0.06] to-transparent">
      <div class="text-[11px] font-bold uppercase tracking-[0.2em] text-teal-400">Explore fixtures</div>
      <h2 id="fixture-heading" class="mt-2 text-2xl font-black tracking-tight text-white">Where could an opportunity open up?</h2>
      <p class="mt-2 max-w-3xl text-sm leading-relaxed text-slate-400">Start with the match, not the leaderboard. Each label is one team’s attack against its opponent’s defence. <strong class="text-slate-200">Select a matchup to analyse that team’s players.</strong></p>
    </div>
    <div class="p-4 sm:p-6">
      <div class="flex flex-wrap gap-x-5 gap-y-2 text-xs text-slate-400">
        <span><strong class="text-slate-200">Horizontal:</strong> team xG + xA per match, last 5</span>
        <span><strong class="text-slate-200">Vertical:</strong> opponent xG conceded per match, last 5</span>
      </div>
      <div class="mt-3 flex flex-wrap gap-3 text-[11px]" role="group" aria-label="Matchup colour legend">
        ${[["promising", "More promising", "border-teal-400/60 bg-teal-400/15 text-teal-200"], ["mixed", "Mixed", "border-amber-400/50 bg-amber-400/10 text-amber-200"], ["tough", "Tougher", "border-slate-600 bg-slate-500/10 text-slate-300"]].map(([key, label, classes]) => `<span class="rounded-md border px-2 py-1 ${classes}">${label}</span>`).join("")}
        <span class="self-center text-slate-500">Colour combines both axes relative to this gameweek’s means; it is a browsing aid, not a points forecast.</span>
      </div>
      <div class="relative">
        <div class="fixture-map" role="group" aria-label="Team attacking creation versus opponent defensive weakness">
          <svg class="absolute inset-0 h-full w-full pointer-events-none" aria-hidden="true">
            <line x1="${guide(x, x.mean)}%" y1="0" x2="${guide(x, x.mean)}%" y2="100%" stroke="#475569" stroke-dasharray="5 5" vector-effect="non-scaling-stroke" />
            <line x1="0" y1="${100 - guide(y, y.mean)}%" x2="100%" y2="${100 - guide(y, y.mean)}%" stroke="#475569" stroke-dasharray="5 5" vector-effect="non-scaling-stroke" />
          </svg>
          <span class="fixture-quadrant right-3 top-3">More open matchup</span>
          ${fixtures.map((f) => `<button type="button" class="fixture-point ${matchupClass(f, x.mean, y.mean)}" data-team="${esc(f.team)}" data-matchup="${esc(fixtureKey(f))}" style="${position(f)}" aria-label="Analyse ${esc(f.team)}: ${esc(`${f.is_home ? "home to" : "away to"} ${f.opponent}`)}, attack ${fmt(f.attack_xg_xa_per_match, 2)}, opponent concedes ${fmt(f.defence_xg_against_per_match, 2)}">
            ${esc(f.team)} <span class="font-normal text-slate-600">→</span> ${esc(f.opponent)}
            <span class="fixture-point-detail">${f.is_home ? "H" : "A"} · ${fmt(f.attack_xg_xa_per_match, 1)} / ${fmt(f.defence_xg_against_per_match, 1)}</span>
          </button>`).join("")}
        </div>
        <div class="fixture-axis fixture-axis-x">Attack creates more chances → &nbsp; (league mean ${fmt(x.mean, 2)})</div>
        <div class="fixture-axis fixture-axis-y">Opponent gives up more chances → &nbsp; (league mean ${fmt(y.mean, 2)})</div>
      </div>
      <p class="text-xs leading-relaxed text-slate-500">Both axes are per-match means over up to five completed team matches before kickoff. Dashed guides mark the plotted league means, not hard cutoffs. These descriptive indicators do not change predicted points or rankings.</p>
    </div>
    <p class="border-t border-edge px-4 py-3 text-center text-xs text-teal-300 sm:px-6">Choose a coloured matchup → Analyse opens scoped to the attacking team.</p>
  </section>`;
}

function matchupClass(f, attackMean, defenceMean) {
  const attack = f.attack_xg_xa_per_match >= attackMean;
  const defence = f.defence_xg_against_per_match >= defenceMean;
  return attack && defence ? "matchup-promising" : attack !== defence ? "matchup-mixed" : "matchup-tough";
}

function wireFixtures() {
  document.querySelectorAll("[data-team][data-matchup]").forEach((button) => button.addEventListener("click", () => {
    state.team = button.dataset.team;
    state.matchup = button.dataset.matchup;
    setStage("analyse");
  }));
}

function teamFixtures(team) {
  const player = DATA.players.find((p) => p.team === team);
  if (!player) return [];
  return [
    { name: DATA.gameweek.name, fixture: player.fixture, fixtures: player.fixtures },
    ...(player.additional_weeks || []),
  ];
}

function teamFixtureDetails(week) {
  const fixtures = week.fixtures || [{ fixture: week.fixture }];
  return fixtures.map((row) => {
    const fixture = row.fixture;
    if (!fixture || fixture.is_blank) return `<span class="block py-1 text-[11px] text-slate-500">no fixture</span>`;
    return `<span class="flex items-start justify-between gap-3 py-1 text-[11px]"><span><span class="text-slate-300">${esc(fixture.opponent)}</span> <span class="text-slate-500">(${fixture.is_home ? "H" : "A"})</span></span>${fdrBadge(fixture.fdr, false)}</span>`;
  }).join("");
}

function teamScopeBanner() {
  if (state.team === "ALL") return "";
  const matchup = (DATA.fixtures || []).find((f) => fixtureKey(f) === state.matchup && f.team === state.team);
  const fixtures = teamFixtures(state.team);
  return `<section class="mb-4 rounded-xl border border-teal-400/40 bg-teal-400/[0.08] p-4" aria-label="Current team scope">
    <div class="flex flex-wrap items-center justify-between gap-3"><div><div class="text-[11px] font-bold uppercase tracking-widest text-teal-300">Team scope</div><div class="mt-1 text-lg font-black text-white">Showing ${esc(state.team)} players only</div>
      <p class="mt-1 text-xs text-teal-100">${matchup ? `From Scope: ${esc(state.team)} ${matchup.is_home ? "vs" : "at"} ${esc(matchup.opponent)} · ` : ""}Change or clear the team using the filter below.</p></div>
      <button id="clear-scope" type="button" class="rounded-lg border border-teal-300/40 px-3 py-2 text-xs font-bold text-teal-200 hover:bg-teal-300/10">Show all teams</button></div>
    <div class="mt-4"><div class="text-[11px] font-bold uppercase tracking-wider text-teal-300">Upcoming fixtures & FDR</div>
      <div class="mt-2 grid gap-2 sm:grid-cols-3">${fixtures.map((week) => `<div class="rounded-lg border border-teal-300/20 bg-pitch/50 p-3"><div class="text-xs font-semibold text-slate-300">${esc(week.name)}</div><div class="mt-1">${teamFixtureDetails(week)}</div></div>`).join("")}</div>
      <p class="mt-2 text-[11px] text-slate-400">FDR: 1 is easiest, 5 hardest. Official fixture context, not a matchup-model input.</p></div>
  </section>`;
}

function bonusView(players, gw) {
  const forecasts = DATA.bonus_forecasts;
  const shown = players.slice(0, 100);
  const percent = (p) => p > 0 && p < 0.001 ? "<0.1%" : `${fmt(p * 100, 1)}%`;
  return `<section aria-labelledby="bonus-heading">
    <div class="p-4">
      <h2 id="bonus-heading" class="text-sm font-bold text-white">${esc(gw.name)}: Bonus probabilities</h2>
      <p class="mt-1 text-xs leading-relaxed text-slate-400">Experimental simulation: players from both teams compete for 1–3 FPL bonus points based on simulated BPS. 0 includes not playing. The model uses recent playing time, not the latest injury news. Double gameweeks are shown one fixture at a time. These estimates do not affect rankings.</p>
    </div>
    ${!forecasts ? `<p class="px-4 pb-4 text-sm text-slate-300">Bonus forecasts aren’t available for this gameweek.</p>` :
      !players.length ? `<p class="px-4 pb-4 text-sm text-slate-300">No players match the current filters.</p>` : `
    <table class="w-full text-xs">
      <caption class="sr-only">Probability of each bonus points outcome per player and fixture</caption>
      <thead class="border-y border-edge text-slate-400">
        <tr>
          <th scope="col" class="px-2 py-2 text-left sm:px-4">Player / fixture</th>
          ${[0, 1, 2, 3].map((n) => `<th scope="col" class="px-1 py-2 text-right whitespace-nowrap sm:px-4">${n} pts</th>`).join("")}
          <th scope="col" class="hidden px-4 py-2 text-right sm:table-cell">Mean bonus</th>
        </tr>
      </thead>
      <tbody>
        ${shown.map((p) => {
          const rows = forecasts[p.id] || [null];
          return rows.map((row) => `<tr class="border-b border-edge/60 hover:bg-white/[0.03]">
            <th scope="row" class="px-2 py-2 text-left font-normal sm:px-4">
              <button type="button" data-player="${p.id}" class="text-left font-semibold text-white hover:text-emerald-300">${esc(p.name)}</button>
              <div class="mt-0.5 text-slate-400">${esc(p.team)} · ${row ? fixtureCell(row) : (p.fixture?.is_blank ? "No fixture" : "Forecast unavailable")}</div>
            </th>
            ${row ? row.probability.map((p, n) => `<td class="px-1 py-2 text-right tabular-nums whitespace-nowrap sm:px-4 ${n === 0 ? "text-slate-400" : "text-slate-200"}">${esc(percent(p))}</td>`).join("") : `<td colspan="4" class="px-1 py-2 text-right text-slate-500 sm:px-4">—</td>`}
            <td class="hidden px-4 py-2 text-right tabular-nums font-semibold text-emerald-300 sm:table-cell">${fmt(row?.expected_bonus, 2)}</td>
          </tr>`).join("");
        }).join("")}
      </tbody>
    </table>
    ${players.length > shown.length ? `<p class="p-3 text-center text-xs text-slate-500">Showing ${shown.length} of ${players.length} players — narrow with search or filters.</p>` : ""}`}
  </section>`;
}

function analysisView(players, gw, picks) {
  const cards = state.team === "ALL" ? `<section class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3 mb-6">
      ${picks.map((p) => `<div class="relative"><button type="button" data-player="${p.id}" class="player-card w-full rounded-xl border border-edge bg-panel/40 p-4 text-left hover:border-emerald-500/50">
        <span class="mb-2 flex items-center justify-between">${posBadge(p.position)}<span class="text-lg font-black text-emerald-400">${fmt(p.expected_points)}</span></span>
        <span class="block text-sm font-bold text-white">${esc(p.name)}</span><span class="mt-0.5 block text-xs text-slate-500">${esc(p.team)} · ${fixtureCell(p)}</span>
        <span class="mt-2 block text-[11px] text-slate-400">xG(5) ${fmt(p.form.xg_last5)} · xA(5) ${fmt(p.form.xa_last5)}</span>
      </button><div class="absolute right-3 top-12">${shortlistButton(p)}</div></div>`).join("")}
    </section>` : "";
  return `<div class="mb-4"><div class="text-[11px] font-bold uppercase tracking-[0.2em] text-teal-400">Analyse</div><h2 class="mt-1 text-2xl font-black text-white">Inspect the evidence</h2><p class="mt-1 text-sm text-slate-400">Use the scatter and table to find players, then add a handful to your shortlist.</p></div>
    ${teamScopeBanner()}${cards}
    <section class="bg-panel/50 border border-edge rounded-xl overflow-hidden">
      <div class="flex flex-col sm:flex-row sm:flex-wrap gap-3 p-4 border-b border-edge items-center">
        <input id="search" type="search" placeholder="Search player…" value="${esc(state.search)}"
          class="bg-pitch border border-edge rounded-lg px-3 py-2 text-sm w-full sm:w-48 focus:outline-none focus:border-emerald-500/60" />
        <select id="team" aria-label="Filter by team" class="bg-pitch border rounded-lg px-3 py-2 text-sm w-full sm:w-auto focus:outline-none focus:border-teal-400 ${state.team === "ALL" ? "border-edge" : "border-teal-400 text-teal-200"}">
          <option value="ALL">All teams</option>
          ${[...new Set(DATA.players.map((p) => p.team))].sort().map((team) => `<option value="${esc(team)}" ${state.team === team ? "selected" : ""}>${esc(team)}</option>`).join("")}
        </select>
        <select id="position" class="bg-pitch border border-edge rounded-lg px-3 py-2 text-sm w-full sm:w-auto focus:outline-none focus:border-emerald-500/60">
          ${["ALL", "GKP", "DEF", "MID", "FWD"].map((p) => `<option value="${p}" ${state.position === p ? "selected" : ""}>${p === "ALL" ? "All positions" : p}</option>`).join("")}
        </select>
        <select id="sort" class="bg-pitch border border-edge rounded-lg px-3 py-2 text-sm w-full sm:w-auto focus:outline-none focus:border-emerald-500/60">
          ${Object.entries(SORT_METRICS).map(([key, metric]) => `<option value="${key}" ${state.sort === key ? "selected" : ""}>Sort: ${esc(metric.label.toLowerCase())}</option>`).join("")}
        </select>
        <label class="flex w-full sm:w-auto items-center gap-2 text-sm text-slate-400 cursor-pointer select-none">
          <input id="hide-unavailable" type="checkbox" ${state.hideUnavailable ? "checked" : ""} class="accent-emerald-500" />
          Hide &lt;50% availability
        </label>
        <span class="w-full text-right sm:w-auto sm:ml-auto text-xs text-slate-500">${players.length} players</span>
      </div>

      <div class="flex flex-wrap gap-2 border-b border-edge px-4 py-2" role="group" aria-label="Forecast view">
        ${[["points", "Points"], ["bonus", "Bonus probabilities · Experimental"]].map(([view, label]) => `
          <button id="view-${view}" type="button" aria-pressed="${state.view === view}" class="rounded-md border px-3 py-1.5 text-xs font-semibold ${state.view === view ? "border-emerald-500/50 bg-emerald-500/10 text-emerald-300" : "border-edge text-slate-400 hover:text-white"}">${label}</button>`).join("")}
      </div>

      ${state.view === "bonus" ? bonusView(players, gw) : `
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
              ${helpHeader("xGB", "xgb", true)}
              ${helpHeader("LGB", "lgb", true)}
              ${helpHeader("Pred", "predicted", true)}
              ${helpHeader("Component", "component", true)}
              ${helpHeader("3W Avg", "threeWeek", true)}
              ${helpHeader("Expected", "expected", true, true)}
              <th scope="col" class="px-3 py-3 text-right text-[11px] uppercase tracking-wider text-slate-400">Shortlist</th>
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
                      <div class="md:hidden mt-2">${shortlistButton(p, "table")}</div>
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
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-500">${fmt(p.xgb_points)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-500">${fmt(p.lgb_points)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right font-semibold text-slate-200">${fmt(p.predicted_points)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right text-slate-200">${fmt(p.component_estimate?.total, 2)}</td>
                <td class="hidden md:table-cell px-4 py-2.5 text-right font-semibold text-emerald-300">${fmt(p.three_week_predicted)}</td>
                <td class="align-top md:align-middle px-2 py-3 sm:px-4 sm:py-2.5 text-right font-black text-emerald-400">${fmt(p.expected_points)}</td>
                <td class="hidden px-3 py-3 text-right md:table-cell">${shortlistButton(p, "table")}</td>
              </tr>`).join("")}
          </tbody>
        </table>
        ${players.length > 100 ? `<div class="p-3 text-center text-xs text-slate-500">showing top 100 of ${players.length} — narrow with search/filters</div>` : ""}
      </div>`}
    </section>`;
}

function render() {
  const gw = DATA.gameweek;
  const model = DATA.model || {};
  const players = visiblePlayers();
  const picks = topPicks();
  const metricBadge = (label, m, key) => m && m[key] !== undefined
    ? `<span class="rounded-md border border-edge bg-panel px-2.5 py-1 text-xs text-slate-400">${label} <span class="font-semibold text-emerald-400">${fmt(m[key], 2)}</span></span>` : "";
  const content = state.stage === "compare" ? comparisonView() : state.stage === "scope"
    ? `<div class="mb-4"><div class="text-[11px] font-bold uppercase tracking-[0.2em] text-teal-400">Scope</div><h2 class="mt-1 text-2xl font-black text-white">Start with the fixture</h2><p class="mt-1 text-sm text-slate-400">Find a promising matchup before committing to a player.</p></div>${fixtureWorkspace()}`
    : analysisView(players, gw, picks);
  document.getElementById("app").innerHTML = `
    <header class="pb-6 pt-6 sm:pt-8"><div class="flex flex-wrap items-end justify-between gap-4"><div><h1 class="text-3xl font-black tracking-tight text-white">Better <span class="text-emerald-400">FPL</span></h1><p class="mt-1 text-sm text-slate-200">${esc(gw.name)} predictions from raw player data — XGBoost + LightGBM ensemble</p></div><div class="text-left sm:text-right"><div class="text-sm font-semibold text-emerald-400">${esc(deadlineCountdown(gw.deadline))}</div><div class="mt-1 text-xs text-slate-300">generated ${esc(new Date(DATA.generated_at).toUTCString())}</div></div></div>
      <div class="mt-4 flex flex-wrap gap-2">${metricBadge("ensemble MAE", model.blend, "mae")}${metricBadge("xgboost MAE", model.xgb, "mae")}${metricBadge("lightgbm MAE", model.lgb, "mae")}${model.n_rows ? `<span class="rounded-md border border-edge bg-panel px-2.5 py-1 text-xs text-slate-400">trained on <span class="font-semibold text-slate-200">${model.n_rows.toLocaleString()}</span> player-matches</span>` : ""}</div>${dataWarnings(gw)}</header>
    <nav class="mb-6 grid grid-cols-3 gap-1 rounded-xl border border-edge bg-panel/70 p-1" aria-label="Team selection workflow">${[["scope", "1 · Scope", "Find promising fixtures"], ["analyse", "2 · Analyse", "Inspect the scatter and player table"], ["compare", "3 · Compare", "Compare shortlist players"]].map(([stage, label, description], index) => `<button id="stage-${stage}" type="button" aria-current="${state.stage === stage ? "step" : "false"}" title="${description}" class="rounded-lg px-2 py-3 text-xs font-bold sm:text-sm ${state.stage === stage ? "bg-teal-400 text-slate-950" : index < ["scope", "analyse", "compare"].indexOf(state.stage) ? "text-teal-300 hover:bg-teal-400/10" : "text-slate-400 hover:text-white"}">${label}</button>`).join("")}</nav>
    ${content}${shortlistBar()}
    <footer class="mt-8 text-xs leading-relaxed text-slate-600">
      <p>Predicted points = average of XGBoost and LightGBM models trained on raw per-match player data
      (minutes, xG, xA, BPS, creativity, influence, threat) from the ${model.seasons ? esc(model.seasons.join(", ")) : "recent"} season(s).
      Expected points = predicted × chance of playing. 3W Avg is the mean weekly ensemble prediction over the target and next two gameweeks
      (each week sums all fixtures; blank weeks count as zero). Fixture difficulty ratings (FDR) from the official FPL API.</p>
      <p class="mt-1">Holdout MAE ≈ ${fmt(model.blend?.mae, 2)} pts/player-match. Models are probabilistic — not fantasy advice guarantees. Data: fantasy.premierleague.com.</p>
    </footer>`;

  for (const stage of ["scope", "analyse", "compare"]) {
    document.getElementById(`stage-${stage}`).addEventListener("click", () => setStage(stage));
  }
  document.querySelectorAll("[data-analyse-stage]").forEach((el) => el.addEventListener("click", () => setStage("analyse")));
  document.querySelectorAll("[data-compare]").forEach((el) => el.addEventListener("click", () => setStage("compare")));
  document.getElementById("clear-scope")?.addEventListener("click", () => { state.team = "ALL"; state.matchup = null; render(); });
  document.querySelectorAll("[data-full-player]").forEach((el) => el.addEventListener("click", () => openDrawer(Number(el.dataset.fullPlayer), el)));
  document.querySelectorAll("[data-shortlist]").forEach((el) => el.addEventListener("click", () => toggleShortlist(Number(el.dataset.shortlist))));
  if (state.stage === "scope") wireFixtures();
  if (state.stage === "analyse") {
    document.getElementById("search").addEventListener("input", (e) => { state.search = e.target.value; rerender(); });
    document.getElementById("team").addEventListener("change", (e) => { state.team = e.target.value; state.matchup = null; rerender(); });
    document.getElementById("position").addEventListener("change", (e) => { state.position = e.target.value; rerender(); });
    document.getElementById("sort").addEventListener("change", (e) => { state.sort = e.target.value; rerender(); });
    document.getElementById("hide-unavailable").addEventListener("change", (e) => { state.hideUnavailable = e.target.checked; rerender(); });
    for (const view of ["points", "bonus"]) {
      document.getElementById(`view-${view}`).addEventListener("click", () => {
        if (state.view !== view) {
          state.view = view;
          rerender();
        }
      });
    }
    wireScatter();
  }
  document.querySelectorAll("[data-player]").forEach((el) =>
    el.addEventListener("click", (event) => {
      if (event.target.closest("[data-shortlist]")) return;
      openDrawer(Number(el.dataset.player), el);
    }));
}

function rerender() {
  const focus = document.activeElement?.id;
  const caret = document.activeElement?.selectionStart;
  render();
  if (["search", "team", "position", "sort", "hide-unavailable", "view-points", "view-bonus"].includes(focus)) {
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
    <div class="mt-3 flex flex-wrap items-center gap-2">${shortlistButton(p, "drawer")}<button type="button" data-compare class="rounded-md border border-edge px-3 py-1.5 text-xs font-semibold text-slate-300 hover:border-teal-400">Compare shortlist (${state.shortlist.length})</button></div>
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
  panel.querySelectorAll("[data-shortlist]").forEach((el) => el.addEventListener("click", () => {
    toggleShortlist(Number(el.dataset.shortlist));
    openDrawer(id, drawerTrigger);
  }));
  panel.querySelectorAll("[data-compare]").forEach((el) => el.addEventListener("click", () => { closeDrawer(); setStage("compare"); }));
  drawerTrigger = trigger;
  if (trigger) close.focus();
  document.getElementById("drawer-backdrop").onclick = closeDrawer;
}

function closeDrawer() {
  document.getElementById("drawer").classList.add("hidden");
  drawerTrigger?.focus();
  drawerTrigger = null;
}

document.addEventListener("keydown", (e) => { if (e.key === "Escape") closeDrawer(); });

init();
