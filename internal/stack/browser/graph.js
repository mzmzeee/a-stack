// The Graph tab: cards, dependency lines, layout, zoom, the minimap and panning.
import {
  $,
  el,
  graph,
  iconNode,
  labels,
  load,
  panel,
  place,
  save,
  setText,
  state,
  svgNS
} from './base.js';
import { model } from './api.js';
import {
  chip,
  compactTask,
  done,
  index,
  isNew,
  listing,
  mailCount,
  mailText,
  matches,
  newText,
  owners,
  quietChip,
  quietText,
  sentence,
  status,
  statusMark,
  taskByID
} from './tasks.js';
import { openTask } from './detail.js';
import { peek, setFocus } from './navigate.js';
import { updateHint } from './app.js';

let graphTasks = [],
  graphEdges = [],
  hiddenEdges = [],
  focusIds = null;
let geometryKey = '',
  width = 1400,
  height = 670;
const cards = new Map(),
  positions = new Map();
function makeCard(t) {
  const article = el('article', 'task-unit');
  article.dataset.task = t.id;
  const own = el('div', 'owners'),
    button = el('button', 'task-card');
  button.dataset.openTask = t.id;
  const top = el('span', 'card-top'),
    st = el('span', 'status'),
    quiet = chip(),
    mail = el('span', 'mail-count'),
    title = el('span', 'task-title'),
    note = el('span', 'task-note'),
    foot = el('span', 'task-caption');
  top.append(st, quiet, mail);
  button.append(top, title, note, foot);
  article.append(own, button);
  button.addEventListener('click', (e) => (e.detail ? peek(t.id) : openTask(t.id, button))); // a pointer click peeks; Enter opens the details
  return { article, own, button, st, quiet, mail, title, note, foot };
}
// A card in the graph. Only the graph uses these cards; Now and Agents have their own.
function patchCard(c, t) {
  const names = owners(t),
    ownKey = names.join('\n');
  if (c.own.dataset.key !== ownKey) {
    c.own.dataset.key = ownKey;
    c.own.replaceChildren(
      ...(names.length ? names : ['Unassigned']).map((name) => {
        const n = el('span', 'owner');
        n.append(iconNode('agent'), el('span', 'owner-name', name));
        return n;
      })
    );
  }
  status(c.st, t);
  statusMark(c.button, t);
  setText(c.title, t.title);
  setText(c.note, t.report_preview || 'No report yet.');
  mailCount(c.mail, t.mail_count);
  quietChip(c.quiet, t);
  const hidden = hiddenPrerequisites.get(t.id) || 0;
  const caption = [
    t.reference_count
      ? `${t.reference_count} file reference${t.reference_count === 1 ? '' : 's'}`
      : '',
    t.cancelled_prerequisite_count
      ? `${t.cancelled_prerequisite_count} cancelled prerequisite${t.cancelled_prerequisite_count === 1 ? '' : 's'}`
      : '',
    hidden ? `${hidden} archived prerequisite${hidden === 1 ? '' : 's'} hidden` : ''
  ]
    .filter(Boolean)
    .join(' · ');
  // In the graph, done Tasks without an open question are one-line blocks; the details still show everything.
  const compact = compactTask(t),
    tip = compact ? t.title : '';
  c.article.classList.toggle('compact', compact);
  if (c.button.title !== tip) c.button.title = tip; // a compact block may cut its title
  setText(c.foot, caption);
  c.button.classList.toggle('selected', state.selected === t.id || state.focus === t.id); // the focused Task keeps its outline
  c.button.setAttribute(
    'aria-label',
    `${sentence(t.title)} ${labels[t.progress]}.${t.needs_you ? ' Needs you.' : ''}${quietText(t)} Assigned to ${listing(names) || 'Unassigned'}.${mailText(t)}${caption ? ' ' + sentence(caption) : ''}${newText(t)}`
  );
  c.button.classList.toggle('is-new', isNew(t));
  const visible = matches(t);
  c.article.classList.toggle('archived', !!t.archived);
  c.article.classList.toggle('unfocused', !!focusIds && !focusIds.has(t.id) && !t.needs_you); // Needs you never fades
  c.article.classList.toggle('dimmed', !visible);
  c.article.inert = !visible;
  c.article.setAttribute('aria-hidden', String(!visible));
}
const edgesSVG = document.createElementNS(svgNS, 'svg');
edgesSVG.classList.add('connections');
edgesSVG.setAttribute('aria-hidden', 'true');
edgesSVG.innerHTML =
  '<defs><marker id="arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="5" markerHeight="5" orient="auto"><path d="M1 1l5 3-5 3" fill="none" stroke="var(--edge)" stroke-width="1.5"/></marker><marker id="arrow-active" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="4.5" markerHeight="4.5" orient="auto"><path d="M1 1l5 3-5 3" fill="none" stroke="var(--accent)" stroke-width="1.6"/></marker></defs><g></g>';
graph.append(edgesSVG);
let hiddenPrerequisites = new Map();
// The focused Task and its direct prerequisites and dependents, from every dependency, also the lines the graph hides.
function focusSet() {
  const s = new Set([state.focus]);
  for (const e of model.dependencies) {
    if (e.prerequisite_id === state.focus) s.add(e.dependent_id);
    if (e.dependent_id === state.focus) s.add(e.prerequisite_id);
  }
  return s;
}
// Transitive reduction: a line u -> v is hidden when v is reachable from u through another path. Reachability bitsets in
// reverse topological order cost about O(V·E/32). Edges on a cycle (which the service rejects) are kept.
function reduceEdges(tasks, deps) {
  const index = new Map(tasks.map((t, i) => [t.id, i])),
    n = tasks.length,
    words = Math.ceil(n / 32) || 1,
    out = tasks.map(() => []),
    indegree = new Uint32Array(n);
  for (const e of deps) {
    const a = index.get(e.prerequisite_id),
      b = index.get(e.dependent_id);
    if (a === undefined || b === undefined) continue;
    out[a].push([b, e]);
    indegree[b]++;
  }
  const order = [];
  for (let i = 0; i < n; i++) if (!indegree[i]) order.push(i);
  for (let i = 0; i < order.length; i++)
    for (const [b] of out[order[i]]) if (!--indegree[b]) order.push(b);
  const reach = [],
    kept = [],
    hidden = [],
    inOrder = new Set(order);
  for (let i = order.length - 1; i >= 0; i--) {
    const u = order[i],
      r = new Uint32Array(words);
    for (const [v] of out[u]) if (reach[v]) for (let w = 0; w < words; w++) r[w] |= reach[v][w];
    for (const [v, e] of out[u]) ((r[v >>> 5] >>> (v & 31)) & 1 ? hidden : kept).push(e);
    for (const [v] of out[u]) r[v >>> 5] |= 1 << (v & 31);
    reach[u] = r;
  }
  for (let u = 0; u < n; u++) if (!inOrder.has(u)) for (const [, e] of out[u]) kept.push(e);
  return { kept, hidden };
}
// Left to right, one column per longest-path rank over the drawn lines (the transitive reduction), ordered by three
// barycenter sweeps. Each Task is centered on the ports of its prerequisites and pushed down to keep the row gap, so a
// straight chain runs level. Tasks without a drawn line go in rows below or columns to the right, whichever Fits larger.
const cardWidth = 274,
  columnGap = 112,
  padX = 28,
  padY = 24,
  groupGap = 96;
let ports = new Map(),
  unitSizes = new Map(); // the port height and the height of each card, measured once per layout
let bends = new Map(); // the x and y where a line that skips columns crosses each of them, by 'prerequisite dependent'
function layout() {
  const wasHidden = panel.hidden;
  if (wasHidden) {
    panel.hidden = false;
    panel.style.visibility = 'hidden';
  }
  const tasks = graphTasks,
    byID = new Map(tasks.map((t) => [t.id, t])),
    rank = new Map(tasks.map((t) => [t.id, 0]));
  const degree = new Map(tasks.map((t) => [t.id, 0])),
    next = new Map(tasks.map((t) => [t.id, []])),
    linked = new Set();
  for (const e of graphEdges)
    if (byID.has(e.prerequisite_id) && byID.has(e.dependent_id)) {
      degree.set(e.dependent_id, degree.get(e.dependent_id) + 1);
      next.get(e.prerequisite_id).push(e.dependent_id);
      linked.add(e.prerequisite_id).add(e.dependent_id);
    }
  const queue = tasks
    .filter((t) => !degree.get(t.id))
    .map((t) => t.id)
    .sort();
  for (let i = 0; i < queue.length; i++)
    for (const id of next.get(queue[i])) {
      rank.set(id, Math.max(rank.get(id), rank.get(queue[i]) + 1));
      degree.set(id, degree.get(id) - 1);
      if (!degree.get(id)) queue.push(id);
    }
  // A Task with no prerequisites sits one column before its earliest dependent, so its lines do not cross a column.
  const needs = new Set();
  for (const ns of next.values()) for (const id of ns) needs.add(id);
  for (const t of tasks) {
    const ns = next.get(t.id);
    if (ns.length && !needs.has(t.id))
      rank.set(t.id, Math.min(...ns.map((id) => rank.get(id))) - 1);
  }
  const cols = [];
  for (const t of tasks) if (linked.has(t.id)) (cols[rank.get(t.id)] ??= []).push(t.id);
  // A line that skips columns gets a zero-height dummy in each column it crosses. The sweeps order the dummies like
  // cards, so the line runs through the gaps between cards instead of behind them (dagre and ELK do the same).
  const dummies = new Map(),
    long = [];
  let dn = 0;
  for (const [id, ns] of next)
    for (const n of ns) if (rank.get(n) - rank.get(id) > 1) long.push([id, n]);
  for (const [a, b] of long) {
    const key = a + ' ' + b,
      ns = next.get(a);
    let from = a;
    for (let k = rank.get(a) + 1; k < rank.get(b); k++) {
      const d = '~' + dn++;
      dummies.set(d, key);
      (cols[k] ??= []).push(d);
      if (from === a) ns[ns.indexOf(b)] = d;
      else next.set(from, [d]);
      from = d;
    }
    next.set(from, [b]);
  }
  // Barycenter sweeps place each Task near the Tasks it connects to, so fewer lines cross; ties keep the stable Task order.
  const prev = new Map([...tasks.map((t) => t.id), ...dummies.keys()].map((id) => [id, []]));
  for (const [id, ns] of next) for (const n of ns) prev.get(n).push(id);
  const order = new Map(),
    spread = (l) => l.forEach((id, i) => order.set(id, (i + 0.5) / l.length));
  cols.forEach(spread);
  const sweep = (l, near) => {
    const c = new Map(
      l.map((id) => {
        const n = near.get(id);
        return [id, n.length ? n.reduce((s, x) => s + order.get(x), 0) / n.length : order.get(id)];
      })
    );
    l.sort((a, b) => c.get(a) - c.get(b));
    spread(l);
  };
  for (let i = 1; i < cols.length; i++) sweep(cols[i], prev);
  for (let i = cols.length - 2; i >= 0; i--) sweep(cols[i], next);
  for (let i = 1; i < cols.length; i++) sweep(cols[i], prev);
  // Measure the full cards: a card that content-visibility skips, or a zoomed-out block, has another height, and
  // measuring 2,000 skipped cards one by one takes seconds. The sizes are written with the positions, after all reads.
  const sizes = new Map(),
    bodies = new Map(),
    compact = new Set();
  ports = new Map();
  unitSizes = sizes;
  graph.classList.remove('cv', 'far', 'farther');
  for (const t of tasks) {
    const c = cards.get(t.id);
    sizes.set(t.id, c.article.offsetHeight);
    bodies.set(t.id, c.button.offsetHeight);
    ports.set(t.id, c.button.offsetTop + c.button.offsetHeight / 2);
    if (c.article.classList.contains('compact')) compact.add(t.id);
  }
  for (const d of dummies.keys()) {
    sizes.set(d, 0);
    ports.set(d, 0);
  }
  const gap = (a, b) =>
      dummies.has(a)
        ? dummies.has(b)
          ? 7
          : 12
        : dummies.has(b)
          ? 12
          : compact.has(a) && compact.has(b)
            ? 16
            : 28,
    step = cardWidth + columnGap,
    pos = new Map();
  let h = 0;
  cols.forEach((col, k) => {
    let last = null;
    for (const id of col) {
      const ps = prev.get(id),
        floor = last === null ? -Infinity : pos.get(last).y + sizes.get(last) + gap(last, id);
      const want =
        k && ps.length
          ? ps.reduce((s, p) => s + pos.get(p).y + ports.get(p), 0) / ps.length - ports.get(id)
          : last === null
            ? 0
            : floor;
      pos.set(id, { x: k * step, y: Math.max(want, floor) });
      last = id;
    }
  });
  // A column can start above 0 when its Tasks center on a taller column.
  const top = Math.min(0, ...[...pos.values()].map((p) => p.y));
  for (const p of pos.values()) {
    p.y -= top;
    h = Math.max(h, p.y);
  }
  for (const [id, p] of pos) h = Math.max(h, p.y + sizes.get(id));
  const w = cols.length ? cols.length * step - columnGap : 0;
  const loose = tasks.filter((t) => !linked.has(t.id)).map((t) => t.id),
    viewW = Math.max(1, (panel.clientWidth || 1400) - 2 * padX),
    viewH = Math.max(1, (panel.clientHeight || 670) - 2 * padY);
  const below = () => {
    const out = [],
      perRow = Math.max(1, Math.floor((Math.max(w, viewW) + columnGap) / step));
    let y = h ? h + groupGap : 0;
    for (let i = 0; i < loose.length; i += perRow) {
      const row = loose.slice(i, i + perRow);
      row.forEach((id, j) => out.push([id, { x: j * step, y }]));
      y += Math.max(...row.map((id) => sizes.get(id))) + 28;
    }
    return out;
  };
  const right = () => {
    const out = [],
      limit = Math.max(h, viewH);
    let x = w ? w + groupGap : 0,
      y = 0,
      last = null;
    for (const id of loose) {
      if (last !== null) {
        y += gap(last, id);
        if (y + sizes.get(id) > limit) {
          x += step;
          y = 0;
        }
      }
      out.push([id, { x, y }]);
      y += sizes.get(id);
      last = id;
    }
    return out;
  };
  const box = (list) => {
    let W = w,
      H = h;
    for (const [id, p] of list) {
      W = Math.max(W, p.x + cardWidth);
      H = Math.max(H, p.y + sizes.get(id));
    }
    return [W, H];
  };
  const fitScale = (list) => {
    const [W, H] = box(list);
    return Math.min(viewW / W, viewH / H);
  };
  const a = loose.length ? below() : [],
    b = loose.length ? right() : [],
    extra = fitScale(a) >= fitScale(b) ? a : b;
  for (const [id, p] of extra) pos.set(id, p);
  const [W, H] = box(extra);
  positions.clear();
  bends = new Map();
  for (const [id, p] of pos) {
    const x = padX + p.x,
      y = padY + p.y,
      key = dummies.get(id);
    if (key) {
      let b = bends.get(key);
      if (!b) bends.set(key, (b = []));
      b.push(x, y);
      sizes.delete(id);
      ports.delete(id);
      continue;
    }
    positions.set(id, { x, y });
    const s = cards.get(id).article.style;
    s.left = x + 'px';
    s.top = y + 'px';
    s.setProperty('--uh', sizes.get(id) + 'px');
    s.setProperty('--h', bodies.get(id) + 'px');
  }
  // Tab order follows the layout: column by column, top to bottom. A focused card keeps the focus.
  const focused = document.activeElement;
  let ref = edgesSVG.nextSibling;
  for (const [id] of [...positions].sort((a, b) => a[1].x - b[1].x || a[1].y - b[1].y)) {
    const n = cards.get(id).article;
    if (n === ref) ref = n.nextSibling;
    else place(graph, n, ref);
  }
  if (focused && focused !== document.activeElement && focused.isConnected)
    focused.focus({ preventScroll: true });
  width = W + 2 * padX;
  height = H + 2 * padY; // tight around the Task units, so Fit fits the cards
  graph.style.width = width + 'px';
  graph.style.height = height + 'px';
  // Now cards out of view skip layout and paint, sized by the height just measured (--uh).
  graph.classList.add('cv');
  mapBase = null;
  applyZoom();
  drawEdges();
  if (wasHidden) {
    panel.hidden = true;
    panel.style.visibility = '';
  }
}
// A line leaves the output port at the right edge of the card body and ends 2px before the next card, as a cubic curve
// whose control points sit half the horizontal distance out. A line that skips columns makes that S-curve in each gap
// and runs straight across each column it crosses. The focused Task's lines are drawn last, on top.
function curve(e) {
  const a = positions.get(e.prerequisite_id),
    b = positions.get(e.dependent_id);
  if (!a || !b) return null;
  let x = a.x + cardWidth,
    y = a.y + (ports.get(e.prerequisite_id) ?? 0),
    d = `M${x},${y}`;
  const to = (x2, y2) => {
    const o = Math.max(Math.abs(x2 - x) / 2, 24);
    d += `C${x + o},${y} ${x2 - o},${y2} ${x2},${y2}`;
    x = x2;
    y = y2;
  };
  const via = bends.get(e.prerequisite_id + ' ' + e.dependent_id) || [];
  for (let i = 0; i < via.length; i += 2) {
    to(via[i], via[i + 1]);
    x += cardWidth;
    d += `H${x}`;
  }
  to(b.x - 2, b.y + (ports.get(e.dependent_id) ?? 0));
  return d;
}
function drawEdges() {
  const group = edgesSVG.querySelector('g'),
    lines = document.createDocumentFragment(),
    front = document.createDocumentFragment(),
    outs = new Set();
  for (const e of graphEdges) {
    const d = curve(e);
    if (!d) continue;
    outs.add(e.prerequisite_id);
    const c = connection(e, d);
    (c.classList.contains('active') ? front : lines).append(c);
  }
  // The focused Task also shows its direct lines that the reduction hides, dashed.
  if (state.focus)
    for (const e of hiddenEdges) {
      if (e.prerequisite_id !== state.focus && e.dependent_id !== state.focus) continue;
      const d = curve(e);
      if (!d) continue;
      const c = connection(e, d);
      c.classList.add('implied');
      front.append(c);
    }
  const portsFrag = document.createDocumentFragment();
  for (const id of outs) {
    const p = positions.get(id),
      c = document.createElementNS(svgNS, 'circle');
    c.setAttribute('cx', p.x + cardWidth);
    c.setAttribute('cy', p.y + (ports.get(id) ?? 0));
    c.setAttribute('r', '4.5');
    c.classList.add('port');
    if (id === state.focus || id === state.selected) c.classList.add('active');
    else if (focusIds && !focusIds.has(id)) c.classList.add('unfocused');
    portsFrag.append(c);
  }
  group.replaceChildren(lines, front, portsFrag);
}
function connection(e, d) {
  const p = document.createElementNS(svgNS, 'path');
  p.setAttribute('d', d);
  p.classList.add('connection');
  const near =
    e.prerequisite_id === state.focus ||
    e.dependent_id === state.focus ||
    e.prerequisite_id === state.selected ||
    e.dependent_id === state.selected;
  if (near) p.classList.add('active');
  else if (focusIds) p.classList.add('unfocused');
  p.setAttribute('marker-end', near ? 'url(#arrow-active)' : 'url(#arrow)');
  index();
  if (!matches(taskByID.get(e.prerequisite_id)) && !matches(taskByID.get(e.dependent_id)))
    p.classList.add('faded');
  return p;
}
function measure(name, run) {
  performance.clearMarks(name + '-start');
  performance.clearMarks(name + '-end');
  performance.clearMeasures(name);
  performance.mark(name + '-start');
  run();
  performance.mark(name + '-end');
  performance.measure(name, name + '-start', name + '-end');
}
function patchGraph() {
  if (state.focus && !graphTasks.some((t) => t.id === state.focus)) state.focus = null;
  const loose = state.unlinked ? unlinkedTasks() : [];
  if (!loose.length) state.unlinked = false;
  focusIds = state.focus ? focusSet() : state.unlinked ? new Set(loose.map((t) => t.id)) : null;
  mapBase = null; // statuses and filters color the minimap
  const ids = new Set(graphTasks.map((t) => t.id));
  for (const [id, c] of cards)
    if (!ids.has(id)) {
      c.article.remove();
      cards.delete(id);
    }
  // Archived prerequisites that the graph hides, named in the caption of the Tasks that need them.
  hiddenPrerequisites = new Map();
  for (const e of model.dependencies)
    if (!ids.has(e.prerequisite_id) && ids.has(e.dependent_id))
      hiddenPrerequisites.set(e.dependent_id, (hiddenPrerequisites.get(e.dependent_id) || 0) + 1);
  for (const t of graphTasks) {
    let c = cards.get(t.id);
    if (!c) {
      c = makeCard(t);
      cards.set(t.id, c);
      graph.append(c.article);
    }
    patchCard(c, t);
  }
  const key = JSON.stringify([
    graphTasks.map((t) => [
      t.id,
      t.title,
      owners(t),
      compactTask(t),
      t.needs_you,
      t.reference_count,
      t.cancelled_prerequisite_count,
      hiddenPrerequisites.get(t.id) || 0
    ]),
    model.dependencies.map((e) => [e.prerequisite_id, e.dependent_id])
  ]);
  if (geometryKey !== key) {
    geometryKey = key;
    measure('a-stack-layout', () => {
      measure('a-stack-reduce', () => {
        ({ kept: graphEdges, hidden: hiddenEdges } = reduceEdges(graphTasks, model.dependencies));
      });
      layout();
    });
  } else drawEdges();
}
// Open Tasks with neither prerequisites nor dependents, from the dependencies the view already has. The note in the
// graph highlights them, like the focus of one Task; it changes nothing.
function unlinkedTasks() {
  const linked = new Set();
  for (const e of model.dependencies) {
    linked.add(e.prerequisite_id);
    linked.add(e.dependent_id);
  }
  return model.tasks.filter((t) => !done(t) && !t.archived && !linked.has(t.id));
}
// Semantic zoom: below 50% (far) the cards are blocks in their status color with only the title, at a constant size on
// screen; below 30% (farther) only the blocks: a block is then too narrow for more than one cut word.
// CSS scales every size by 1/zoom (--z), so no new layout runs.
// --lines is the number of title lines that fit the smallest full card at this zoom. Both are set only while zoomed
// out: every card inherits them, so a change restyles the cards on screen.
function applyZoom() {
  const z = state.zoom;
  graph.style.transform = `scale(${z})`;
  graph.parentElement.style.width = width * z + 'px';
  graph.parentElement.style.height = height * z + 'px';
  setText($('zoom-reset'), (z < 0.1 ? (z * 100).toFixed(1) : Math.round(z * 100)) + '%');
  if (z < 0.5) {
    graph.style.setProperty('--z', z);
    graph.style.setProperty('--lines', Math.max(1, Math.floor((130 * z - 8) / 16)));
  }
  graph.classList.toggle('far', z < 0.5);
  graph.classList.toggle('farther', z < 0.3);
  updateHint();
  redrawMinimap();
}
// The minimap: one canvas at the bottom right of the graph, drawn from the positions and heights that the layout
// cached, never from the DOM. Its base picture is drawn once per graph change; a scroll redraws only the box of
// the visible part. It is hidden while the graph fits. The Minimap button in the footer, or m in the graph, turns it
// off or on, and the button shows which, also while the graph fits. The minimap itself is for the pointer only:
// screen readers skip it and it never takes the focus.
const minimap = $('minimap'),
  mapCanvas = minimap.firstElementChild,
  phone = matchMedia('(max-width: 700px)');
let mapBase = null,
  mapOn = load('a-stack-minimap') !== '0',
  mapFrame = 0;
const mapButton = $('minimap-toggle');
function setMinimap(on) {
  mapOn = on;
  save('a-stack-minimap', on ? '1' : '0');
  mapButton.setAttribute('aria-pressed', String(on));
  drawMinimap();
}
mapButton.setAttribute('aria-pressed', String(mapOn));
mapButton.onclick = () => setMinimap(!mapOn);
function buildMinimap() {
  const [cw, ch] = phone.matches ? [140, 91] : [200, 130],
    r = devicePixelRatio || 1,
    c = document.createElement('canvas');
  c.width = cw * r;
  c.height = ch * r;
  const x = c.getContext('2d'),
    s = Math.min((cw - 12) / width, (ch - 12) / height),
    ox = (cw - width * s) / 2,
    oy = (ch - height * s) / 2;
  // Canvas needs plain colors: the browser resolves each light-dark() token on the minimap itself.
  const color = (name) => {
    minimap.style.color = `var(--${name})`;
    return getComputedStyle(minimap).color;
  };
  const col = {
    needs: color('attention'),
    working: color('working'),
    waiting: color('waiting'),
    finished: color('finished'),
    cancelled: color('strong-line'),
    back: color('chrome'),
    view: color('accent')
  };
  minimap.style.color = '';
  x.scale(r, r);
  x.fillStyle = col.back;
  x.fillRect(0, 0, cw, ch);
  for (const t of graphTasks) {
    const p = positions.get(t.id);
    if (!p) continue;
    x.globalAlpha = !matches(t) ? 0.15 : t.needs_you ? 1 : done(t) ? 0.45 : 0.8;
    x.fillStyle = col[t.needs_you ? 'needs' : t.progress];
    x.fillRect(
      ox + p.x * s,
      oy + p.y * s,
      Math.max(1.5, cardWidth * s),
      Math.max(1.5, (unitSizes.get(t.id) || 0) * s)
    );
  }
  // A ring around Needs you, so one question shows among 2,000 blocks.
  x.globalAlpha = 1;
  x.strokeStyle = col.needs;
  x.lineWidth = 1.5;
  for (const t of graphTasks) {
    const p = positions.get(t.id);
    if (p && t.needs_you)
      x.strokeRect(
        ox + p.x * s - 3,
        oy + p.y * s - 3,
        cardWidth * s + 6,
        (unitSizes.get(t.id) || 0) * s + 6
      );
  }
  mapBase = { c, s, ox, oy, cw, ch, view: col.view };
}
function drawMinimap() {
  const z = state.zoom,
    show =
      mapOn &&
      !!model &&
      state.view === 'graph' &&
      graph.parentElement.style.visibility !== 'hidden' &&
      (width * z > panel.clientWidth + 1 || height * z > panel.clientHeight + 1);
  minimap.hidden = !show;
  if (!show) return;
  if (!mapBase) buildMinimap();
  const { c, s, ox, oy, cw, ch } = mapBase,
    r = devicePixelRatio || 1,
    x = mapCanvas.getContext('2d');
  if (mapCanvas.width !== c.width || mapCanvas.height !== c.height) {
    mapCanvas.width = c.width;
    mapCanvas.height = c.height;
  }
  x.setTransform(1, 0, 0, 1, 0, 0);
  x.drawImage(c, 0, 0);
  x.setTransform(r, 0, 0, r, 0, 0);
  // The graph is centered while it is smaller than the panel, so subtract that margin.
  const left = (panel.scrollLeft - Math.max(0, (panel.clientWidth - width * z) / 2)) / z,
    top = (panel.scrollTop - Math.max(0, (panel.clientHeight - height * z) / 2)) / z;
  const x1 = Math.max(1, ox + left * s),
    y1 = Math.max(1, oy + top * s),
    x2 = Math.min(cw - 1, ox + (left + panel.clientWidth / z) * s),
    y2 = Math.min(ch - 1, oy + (top + panel.clientHeight / z) * s);
  x.strokeStyle = mapBase.view;
  x.lineWidth = 1.5;
  x.strokeRect(x1, y1, Math.max(2, x2 - x1), Math.max(2, y2 - y1));
}
const redrawMinimap = () => {
  if (!mapFrame)
    mapFrame = requestAnimationFrame(() => {
      mapFrame = 0;
      drawMinimap();
    });
};
const resetMinimap = () => {
  mapBase = null;
  redrawMinimap();
};
panel.addEventListener('scroll', redrawMinimap, { passive: true });
window.addEventListener('resize', redrawMinimap);
phone.addEventListener('change', resetMinimap);
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', resetMinimap);
// A click or a drag on the minimap centers the view there.
function mapJump(e) {
  if (!mapBase) return;
  const b = mapCanvas.getBoundingClientRect(),
    gx = (((e.clientX - b.left) * mapBase.cw) / b.width - mapBase.ox) / mapBase.s,
    gy = (((e.clientY - b.top) * mapBase.ch) / b.height - mapBase.oy) / mapBase.s;
  panel.scrollLeft =
    gx * state.zoom +
    Math.max(0, (panel.clientWidth - width * state.zoom) / 2) -
    panel.clientWidth / 2;
  panel.scrollTop =
    gy * state.zoom +
    Math.max(0, (panel.clientHeight - height * state.zoom) / 2) -
    panel.clientHeight / 2;
}
let mapDrag = false;
minimap.addEventListener('pointerdown', (e) => {
  if (e.button !== 0) return;
  e.preventDefault();
  mapDrag = true;
  minimap.setPointerCapture(e.pointerId);
  mapJump(e);
});
minimap.addEventListener('pointermove', (e) => {
  if (mapDrag) mapJump(e);
});
for (const type of ['pointerup', 'pointercancel'])
  minimap.addEventListener(type, () => {
    mapDrag = false;
  });
minimap.addEventListener('mousedown', (e) => e.preventDefault()); // keeps the focus where it is
function setZoom(value) {
  const old = state.zoom;
  state.zoom = Math.max(0.0001, Math.min(1.5, value));
  const x = (panel.scrollLeft + panel.clientWidth / 2) / old,
    y = (panel.scrollTop + panel.clientHeight / 2) / old;
  applyZoom();
  panel.scrollLeft = x * state.zoom - panel.clientWidth / 2;
  panel.scrollTop = y * state.zoom - panel.clientHeight / 2;
}
$('zoom-out').onclick = () => setZoom(state.zoom / 1.2);
$('zoom-in').onclick = () => setZoom(state.zoom * 1.2);
$('zoom-reset').onclick = () => setZoom(1);
$('zoom-fit').onclick = () => {
  setZoom(Math.min((panel.clientWidth - 40) / width, (panel.clientHeight - 40) / height, 1));
  panel.scrollTo(
    (panel.scrollWidth - panel.clientWidth) / 2,
    (panel.scrollHeight - panel.clientHeight) / 2
  );
};
// A drag pans from anywhere, also from a card. It starts after 4px, so a plain click still opens the Task.
let drag,
  dragged = false;
panel.addEventListener('pointerdown', (e) => {
  if (e.button !== 0 || e.target.closest('button:not(.task-card)')) return;
  dragged = false;
  drag = {
    x: e.clientX,
    y: e.clientY,
    left: panel.scrollLeft,
    top: panel.scrollTop,
    id: e.pointerId,
    moving: false
  };
});
panel.addEventListener('pointermove', (e) => {
  if (!drag) return;
  if (!drag.moving) {
    if (Math.hypot(e.clientX - drag.x, e.clientY - drag.y) < 4) return;
    drag.moving = true;
    panel.setPointerCapture(drag.id);
    panel.classList.add('panning');
  }
  panel.scrollLeft = drag.left + drag.x - e.clientX;
  panel.scrollTop = drag.top + drag.y - e.clientY;
});
const endDrag = () => {
  drag = null;
  panel.classList.remove('panning');
};
// A click on empty space, without a drag, clears the focus.
panel.addEventListener('pointerup', (e) => {
  if (drag) {
    dragged = drag.moving;
    if (!dragged && !e.target.closest('.task-card') && (state.focus || state.unlinked))
      setFocus(null);
  }
  endDrag();
});
panel.addEventListener('pointercancel', endDrag);
panel.addEventListener(
  'click',
  (e) => {
    if (dragged) {
      e.stopPropagation();
      e.preventDefault();
    }
    dragged = false;
  },
  true
);
// The service decides which Tasks are archived (command, chain or age); the graph hides them unless the Archived toggle is on.
function pickGraphTasks() {
  graphTasks = state.archived ? model.tasks : model.tasks.filter((t) => !t.archived);
}

export {
  cards,
  graphTasks,
  height,
  mapOn,
  minimap,
  patchGraph,
  pickGraphTasks,
  ports,
  positions,
  redrawMinimap,
  resetMinimap,
  setMinimap,
  unlinkedTasks,
  width
};
