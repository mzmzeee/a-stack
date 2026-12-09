// Shared page basics: icons, element lookups, the view state, browser storage and small DOM and text helpers.
const icons = {
  archive:
    '<rect x="3" y="4" width="18" height="5" rx="1.5"/><path d="M5 9v9a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V9m-9 4h4"/>',
  now: '<path d="M3 12h4l3-7 4 14 3-7h4"/>',
  graph:
    '<rect x="3" y="9" width="5" height="6" rx="1.5"/><rect x="16" y="3" width="5" height="6" rx="1.5"/><rect x="16" y="15" width="5" height="6" rx="1.5"/><path d="M8 12h4V6h4m-4 6v6h4"/>',
  agents:
    '<circle cx="9" cy="8" r="3"/><path d="M3 20v-2a6 6 0 0 1 12 0v2M16 5a3 3 0 0 1 0 6m2 3a5 5 0 0 1 3 4v2"/>',
  agent: '<rect x="4" y="5" width="16" height="15" rx="4"/><path d="M12 2v3M8 11v1m8-1v1m-7 4h6"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5"/>',
  moon: '<path d="M20.5 14A8.8 8.8 0 0 1 10 3.5 9 9 0 1 0 20.5 14Z"/>',
  search: '<circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 4.5 4.5"/>',
  attention:
    '<path d="m10.3 4-8 14a2 2 0 0 0 1.7 3h16a2 2 0 0 0 1.7-3l-8-14a2 2 0 0 0-3.4 0Z"/><path d="M12 9v4m0 3v.2"/>',
  working:
    '<circle cx="12" cy="12" r="9"/><path d="M12 3a9 9 0 0 1 9 9" stroke-width="4"/><circle cx="12" cy="12" r="2" fill="currentColor" stroke="none"/>',
  finished: '<circle cx="12" cy="12" r="9"/><path d="m8 12 3 3 5-6"/>',
  waiting: '<circle cx="12" cy="12" r="9"/><path d="M10 9v6m4-6v6"/>',
  idle: '<circle cx="12" cy="12" r="8"/><path d="M9 12h6"/>',
  minus: '<path d="M5 12h14"/>',
  plus: '<path d="M5 12h14M12 5v14"/>',
  fit: '<path d="M8 3H3v5m13-5h5v5M3 16v5h5m13-5v5h-5"/>',
  close: '<path d="m6 6 12 12M6 18 18 6"/>',
  chevron: '<path d="m9 6 6 6-6 6"/>',
  info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v6m0-10v.2"/>',
  report: '<path d="M7 3h7l5 5v13H7Z"/><path d="M14 3v5h5M10 13h6m-6 4h6"/>',
  file: '<path d="m20 11-8.5 8.5a5 5 0 0 1-7-7L13 4a3.5 3.5 0 0 1 5 5l-8.5 8.5a2 2 0 0 1-3-3L14 7"/>',
  edit: '<path d="M4 20h4L19 9l-4-4L4 16Z"/>',
  system: '<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8m-4-4v4"/>',
  bell: '<path d="M6 16v-5a6 6 0 0 1 12 0v5l2 2H4Z"/><path d="M10 21a2 2 0 0 0 4 0"/>',
  mail: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="m3 7 9 6 9-6"/>',
  map: '<rect x="3" y="5" width="18" height="14" rx="2"/><rect x="12" y="11" width="6" height="5" rx="1"/>'
};
const icon = (name) =>
  `<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${icons[name] || icons.info}</svg>`;
document
  .querySelectorAll('[data-icon]')
  .forEach((el) =>
    el.replaceWith(
      Object.assign(document.createElement('span'), { innerHTML: icon(el.dataset.icon) })
    )
  );

const $ = (id) => document.getElementById(id);
const graph = $('graph-world'),
  panel = $('graph-panel'),
  agentsPanel = $('agents-panel'),
  nowPanel = $('now-panel');
const svgNS = 'http://www.w3.org/2000/svg';
const views = ['now', 'graph', 'agents'];
// focus is the Task highlighted in the graph with its direct neighbours; it stays after the details close.
const state = {
  view: 'now',
  theme: 'light',
  query: '',
  filter: 'all',
  zoom: 1,
  selected: null,
  focus: null,
  unlinked: false,
  archived: false,
  allFinished: false
};
// The theme survives browser restarts. System, the default, follows the light or dark setting of the system.
function savedTheme() {
  try {
    const t = localStorage.getItem('a-stack-theme');
    if (t === 'dark' || t === 'light') return t;
  } catch {}
  return 'system';
}
state.theme = savedTheme();
// The last tab and the Archived toggle are remembered per browser, like the theme.
function load(key) {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}
function save(key, value) {
  try {
    localStorage.setItem(key, value);
  } catch {}
}
if (views.includes(load('a-stack-view'))) state.view = load('a-stack-view');
state.archived = load('a-stack-archived') === '1';
const barNames = { top: 'top bar', session: 'Session header', footer: 'footer' },
  collapsedBars = {};
for (const name of Object.keys(barNames)) collapsedBars[name] = load('a-stack-bar-' + name) === '1';
const labels = {
  waiting: 'Waiting',
  working: 'Working',
  finished: 'Finished',
  cancelled: 'Cancelled'
};
function el(tag, cls, text) {
  const n = document.createElement(tag);
  if (cls) n.className = cls;
  if (text !== undefined) n.textContent = text;
  return n;
}
function setText(n, text) {
  if (n.textContent !== String(text)) n.textContent = text;
}
function iconNode(name) {
  const n = el('span');
  n.innerHTML = icon(name);
  return n;
} // only constant artwork
function stamp(n, at) {
  if (n.dataset.at !== at) {
    n.dataset.at = at;
    n.dateTime = at;
  }
  setText(n, at ? age(at) : '');
}
// Moving a node keeps its focus where the browser supports moveBefore.
function place(list, node, ref) {
  if (node.nextSibling === ref && node.parentNode === list) return;
  try {
    if (list.moveBefore && node.isConnected && node.ownerDocument === list.ownerDocument) {
      list.moveBefore(node, ref);
      return;
    }
  } catch {}
  list.insertBefore(node, ref);
}
function placeAll(list, nodes) {
  nodes.forEach((n, i) => place(list, n, list.children[i] || null));
  while (list.children.length > nodes.length) list.lastChild.remove();
}
function age(timestamp) {
  const seconds = Math.max(0, Math.floor((Date.now() - new Date(timestamp).getTime()) / 1000));
  return seconds < 60
    ? `${seconds}s ago`
    : seconds < 3600
      ? `${Math.floor(seconds / 60)}m ago`
      : seconds < 86400
        ? `${Math.floor(seconds / 3600)}h ago`
        : `${Math.floor(seconds / 86400)}d ago`;
}
function plural(n, word) {
  return `${n} ${word}${n === 1 ? '' : 's'}`;
}

export {
  $,
  age,
  agentsPanel,
  barNames,
  collapsedBars,
  el,
  graph,
  iconNode,
  labels,
  load,
  nowPanel,
  panel,
  place,
  placeAll,
  plural,
  save,
  setText,
  stamp,
  state,
  svgNS,
  views
};
