// The entry module: render, the bars and controls, the attention list and startup.
// Modules import each other in cycles, so top-level code in a module must not
// call an import: it may not be initialized yet.
import {
  $,
  age,
  agentsPanel,
  barNames,
  collapsedBars,
  el,
  graph,
  iconNode,
  load,
  nowPanel,
  panel,
  placeAll,
  plural,
  save,
  setText,
  stamp,
  state,
  views
} from './base.js';
import {
  answered,
  connect,
  context,
  failures,
  lastSuccess,
  lowDisk,
  model,
  notice,
  stale,
  version
} from './api.js';
import { done, isNew, markSeen, matches, seenAt } from './tasks.js';
import {
  graphTasks,
  height,
  minimap,
  patchGraph,
  pickGraphTasks,
  redrawMinimap,
  resetMinimap,
  unlinkedTasks,
  width
} from './graph.js';
import { collectEvents, feedModel, patchNow, stalledSection } from './now.js';
import { patchAgents, updateRuntimeAges } from './agents.js';
import { dialog, loadDetail, openTask } from './detail.js';
import { patchPeek, peekBox } from './navigate.js';

// Ages tick every second only where they show: the Now and Agents tabs and the open Task mail.
function updateNowAges() {
  for (const root of [
    state.view === 'now' && nowPanel,
    state.view === 'agents' && agentsPanel,
    !peekBox.hidden && peekBox,
    dialog.open && dialog,
    $('attention-dialog').open && $('attention-dialog')
  ])
    if (root) for (const n of root.querySelectorAll('time[data-at]')) setText(n, age(n.dataset.at));
}
function render() {
  if (state.theme === 'system') delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = state.theme;
  document
    .querySelectorAll('.theme-button')
    .forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.theme === state.theme)));
  document.querySelectorAll('[data-view]').forEach((b) => {
    const active = b.dataset.view === state.view;
    b.setAttribute('aria-selected', String(active));
    b.tabIndex = active ? 0 : -1;
  });
  panel.hidden = state.view !== 'graph';
  agentsPanel.hidden = state.view !== 'agents';
  nowPanel.hidden = state.view !== 'now';
  $('zoom-controls').hidden = $('minimap-toggle').hidden = state.view !== 'graph';
  $('archived').hidden = state.view === 'now';
  minimap.hidden = true;
  if (!model) {
    // Nothing is known before the first snapshot, so no column may say that nothing needs you.
    const failed = !!notice || failures > 0;
    $('empty').hidden = false;
    setText($('empty').querySelector('h2'), failed ? 'No Session data' : 'Loading the Session…');
    setText(
      $('empty').querySelector('p'),
      failed
        ? 'The view shows the Session once the local service answers.'
        : 'Reading it from the local service.'
    );
    $('clear-filters').hidden = true;
    graph.parentElement.style.visibility = 'hidden';
    nowPanel.querySelector('.now-layout').style.visibility = 'hidden';
    stalledSection.hidden = true;
    updateSource();
    return;
  }
  setText(document.querySelector('.workspace-title h1'), model.snapshot.session.name);
  setText($('project-name'), model.snapshot.workspace_name || '');
  $('project-name').hidden = !model.snapshot.workspace_name; // the Workspace folder name, never its full path
  const orders = model.snapshot.session.standing_orders?.body || '';
  setText($('orders-text'), orders);
  $('orders').hidden = !orders; // the Workspace's standing orders, read-only
  setText(
    document.querySelector('.workspace-subtitle'),
    `${plural(model.agents.length, 'agent')} · ${plural(model.tasks.length, 'task')}${model.snapshot.session.closed ? ' · Closed Session' : ''}`
  );
  const count = model.tasks.filter(matches).length,
    attention = model.tasks.filter((t) => t.needs_you);
  const attentionText = attention.length ? `Needs you (${attention.length})` : 'All clear';
  if ($('attention').textContent !== attentionText)
    $('attention').replaceChildren(
      iconNode(attention.length ? 'attention' : 'finished'),
      document.createTextNode(attentionText)
    );
  $('attention').disabled = !attention.length;
  patchCompactAttention();
  setText(
    $('result-count'),
    state.query || state.filter !== 'all' ? `${count} of ${model.tasks.length} tasks` : ''
  );
  pickGraphTasks();
  if (feedModel !== model) collectEvents(); // the feed sees every snapshot, also while another tab shows
  if (!document.hidden) patchView(state.view);
  // In the graph, all matching Tasks can be archived and hidden.
  const onlyHidden = state.view === 'graph' && count > 0 && !graphTasks.some(matches);
  // An empty Session says what comes next; Clear filters shows only when a filter is set.
  const noAgents = state.view === 'agents' && !model.agents.length,
    noTasks = !model.tasks.length && state.view !== 'agents',
    start = ' To start, brief an Orchestrator with the a-stack skill.';
  $('empty').hidden = !(noAgents || noTasks || onlyHidden || (model.tasks.length && !count));
  setText(
    $('empty').querySelector('h2'),
    noAgents
      ? 'No Agents yet'
      : noTasks
        ? 'No Tasks yet'
        : onlyHidden
          ? 'Only archived Tasks match'
          : 'No matching work'
  );
  setText(
    $('empty').querySelector('p'),
    noAgents
      ? 'Agents appear here when the Orchestrator registers them.' + start
      : noTasks
        ? 'Tasks appear here when the Orchestrator adds them.' + start
        : onlyHidden
          ? 'Turn on Archived to see them in the graph.'
          : 'Try another Agent name, Task or status.'
  );
  $('clear-filters').hidden = !state.query.trim() && state.filter === 'all';
  graph.parentElement.style.visibility = count && !onlyHidden ? 'visible' : 'hidden';
  nowPanel.querySelector('.now-layout').style.visibility = count ? 'visible' : 'hidden';
  updateHint();
  if (state.selected) {
    if (model.tasks.some((t) => t.id === state.selected)) loadDetail();
    else $('task-dialog').close();
  }
  if ($('attention-dialog').open) renderAttention();
  // The Archived toggle works in the Graph and Agents tabs.
  const archived = model.tasks.filter((t) => t.archived).length;
  setText($('archived-label'), `Archived (${archived})`);
  $('archived').setAttribute('aria-pressed', String(state.archived));
  $('archived').setAttribute(
    'aria-label',
    `${state.archived ? 'Hide' : 'Show'} ${plural(archived, 'archived Task')} in the Graph and Agents tabs`
  );
  const loose =
      state.view === 'graph' && model.tasks.filter((t) => !done(t)).length > 1
        ? unlinkedTasks()
        : [],
    note = $('unlinked');
  note.hidden = !loose.length;
  setText(
    note,
    loose.length === 1 ? '1 open Task has no links' : `${loose.length} open Tasks have no links`
  );
  note.setAttribute('aria-pressed', String(state.unlinked));
  const changed = model.tasks.filter(isNew).length;
  $('mark-seen').hidden = !changed;
  $('mark-seen').setAttribute(
    'aria-label',
    `Mark all seen: ${plural(changed, 'Task')} changed since you looked`
  );
  if (state.view === 'graph') redrawMinimap();
  patchPeek();
  updateSource();
}
$('mark-seen').onclick = () => {
  markSeen();
  render();
};
addEventListener('pagehide', markSeen);
// Only the visible view is patched. The others are patched when they show, if their inputs changed since.
const patched = {},
  patchers = { now: () => patchNow(), graph: () => patchGraph(), agents: () => patchAgents() };
function patchView(view) {
  const inputs = [
      model,
      state.query,
      state.filter,
      state.archived,
      state.focus,
      state.unlinked,
      state.selected,
      state.allFinished,
      seenAt
    ],
    last = patched[view];
  if (last && inputs.every((x, i) => x === last[i])) return;
  patched[view] = inputs;
  patchers[view]();
}
// Saved data older than 10 s, or no data at all, gets a banner above the view and "Stale" in the tab title.
// If the service still answers, it is busy (Task changes keep restarting the collection);
// if not, a restart on a new port needs a-stack.
function staleShown() {
  return stale && (!model || Date.now() - lastSuccess > 10000);
}
const clock = (ms) => new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
function updateBanner() {
  const since = lastSuccess ? ` since ${clock(lastSuccess)}` : '';
  const text =
    notice ||
    (!staleShown()
      ? ''
      : !model
        ? 'The local service does not answer. Retrying. If you restarted it, run a-stack again.'
        : answered
          ? `The service is busy${since}: Task changes keep restarting the read. Showing the last complete view.`
          : `The local service has not answered${since}. Showing saved data. If you restarted it, run a-stack again.`);
  setText($('banner'), text);
  $('banner').hidden = !text;
  document.querySelector('main').classList.toggle('stale', !!text && !!model);
}
function updateHint() {
  const hint = $('footer-hint');
  hint.classList.toggle('lost', lowDisk);
  setText(
    hint,
    lowDisk
      ? 'Disk space is low. Run a-stack storage status.'
      : state.view !== 'graph'
        ? 'Select a task for its report and dependencies.'
        : state.zoom < 0.3
          ? 'Overview: blocks in status colors. Zoom in for titles.'
          : state.zoom < 0.5
            ? 'Titles only. Zoom past 50% for reports and Agents.'
            : 'Drag to pan. Select a task to see its neighbours.'
  );
  updateBanner();
}
function updateSource(message) {
  const service = version ? 'Local service ' + version : 'Local service';
  // While polls succeed, "just now" keeps the footer still, so it causes no layout every second.
  const text =
    message ||
    (notice
      ? 'No access · run a-stack'
      : lastSuccess
        ? `${stale ? 'Saved · stale' : service} · checked ${!stale && Date.now() - lastSuccess < 60000 ? 'just now' : age(new Date(lastSuccess).toISOString())}`
        : service + ' · connecting');
  updateHint();
  setText(document.querySelector('.preview-label'), version || 'Version unknown');
  const full = text.startsWith(service) ? text : service + ' · ' + text;
  $('about-button').title = full;
  $('about-button').classList.toggle('lost', stale || !!notice);
  setText(
    $('source-info'),
    `${text}${model ? '. Snapshot captured ' + model.snapshot.captured_at + ' · revision ' + model.snapshot.session.read_revision + '. Runtime observations have their own age and are unverified.' : ''}`
  );
  $('about-button').setAttribute('aria-label', full + '. About this read-only view');
  updateTitle();
}
// The tab title and icon count the Needs you requests, so a background tab shows them.
const favicon = document.querySelector('link[rel="icon"]'),
  plainIcon = favicon.href;
const dotIcon = plainIcon.replace(
  '%3C/svg%3E',
  "%3Ccircle cx='25' cy='7' r='6.5' fill='%23d93025' stroke='%23ffffff' stroke-width='2'/%3E%3C/svg%3E"
);
function updateTitle() {
  const n = model ? model.tasks.filter((t) => t.needs_you).length : 0;
  const title =
    (notice ? 'No access · ' : staleShown() ? 'Stale · ' : '') +
    (n ? `(${n}) Needs you · ` : '') +
    (model ? model.snapshot.session.name + ' – a-stack' : 'a-stack');
  if (document.title !== title) document.title = title;
  const href = n ? dotIcon : plainIcon;
  if (favicon.getAttribute('href') !== href) favicon.setAttribute('href', href);
}
// Notify me is off by default and kept per browser. A notification names the Session and the number of
// requests, never a question. It is local to the browser: nothing is sent to the service.
const canNotify = 'Notification' in window;
let notify = canNotify && load('a-stack-notify') === '1',
  needIDs = null;
function patchNotify() {
  const b = $('notify');
  b.hidden = !canNotify;
  if (!canNotify) return;
  const on = notify && Notification.permission === 'granted',
    blocked = Notification.permission === 'denied';
  b.setAttribute('aria-pressed', String(on));
  b.disabled = blocked;
  b.title = blocked
    ? 'Notifications are blocked for this page in the browser settings'
    : on
      ? 'Notifications are on: a Task that newly needs you shows one'
      : 'Show a notification when a Task newly needs you';
}
$('notify').onclick = async () => {
  if (notify && Notification.permission === 'granted') notify = false;
  else {
    try {
      if (Notification.permission === 'default') await Notification.requestPermission();
    } catch {}
    notify = Notification.permission === 'granted';
  }
  save('a-stack-notify', notify ? '1' : '0');
  patchNotify();
};
function notifyNew() {
  const ids = new Set(model.tasks.filter((t) => t.needs_you).map((t) => t.id)),
    fresh = needIDs ? [...ids].some((id) => !needIDs.has(id)) : false;
  needIDs = ids;
  if (
    !fresh ||
    !notify ||
    Notification.permission !== 'granted' ||
    (!document.hidden && document.hasFocus())
  )
    return;
  try {
    const n = new Notification('Needs you · ' + model.snapshot.session.name, {
      body: `${ids.size === 1 ? '1 Task needs' : ids.size + ' Tasks need'} you. Open the a-stack tab to answer.`,
      tag: 'a-stack-needs-you-' + context.session_id
    });
    n.onclick = () => {
      window.focus();
      n.close();
    };
  } catch {}
}
function patchCompactAttention() {
  const b = $('compact-attention'),
    n = model ? model.tasks.filter((t) => t.needs_you).length : 0;
  if ((!collapsedBars.session || !n) && document.activeElement === b)
    document.querySelector('[data-bar="session"]').focus({ preventScroll: true });
  b.hidden = !collapsedBars.session || !n;
  $('collapsed-title').hidden = !collapsedBars.session;
  setText($('collapsed-title'), model?.snapshot.session.name || 'Session');
  const text = `Needs you (${n})`;
  if (b.textContent !== text)
    b.replaceChildren(iconNode('attention'), document.createTextNode(text));
}
function sizeBars() {
  const css = document.documentElement.style;
  css.setProperty('--top', $('top-bar').offsetHeight + 'px');
  css.setProperty('--foot', $('footer-bar').offsetHeight + 'px');
  css.setProperty('--strip', collapsedBars.session ? '28px' : '0px');
  redrawMinimap();
}
function patchBars() {
  for (const [name, label] of Object.entries(barNames)) {
    const hidden = !!collapsedBars[name],
      content = $(name + '-content'),
      button = document.querySelector(`[data-bar="${name}"]`);
    if (hidden && content.contains(document.activeElement)) button.focus({ preventScroll: true });
    content.hidden = hidden;
    $(name + '-bar').classList.toggle('collapsed', hidden);
    button.setAttribute('aria-expanded', String(!hidden));
    button.setAttribute('aria-label', `${hidden ? 'Expand' : 'Collapse'} ${label}`);
    button.title = button.getAttribute('aria-label');
  }
  patchCompactAttention();
  sizeBars();
}
// Keep the same world point at the centre, without re-laying out cards or resetting zoom. On a scrolling page,
// keep the graph at its screen position too (unless the shorter page reaches its end).
function toggleBars(names, hidden) {
  const visible = state.view === 'graph',
    z = state.zoom,
    top = panel.getBoundingClientRect().top,
    scrollY = window.scrollY;
  const x =
    (panel.scrollLeft + panel.clientWidth / 2 - Math.max(0, (panel.clientWidth - width * z) / 2)) /
    z;
  const y =
    (panel.scrollTop +
      panel.clientHeight / 2 -
      Math.max(0, (panel.clientHeight - height * z) / 2)) /
    z;
  for (const name of names) {
    collapsedBars[name] = hidden;
    save('a-stack-bar-' + name, hidden ? '1' : '0');
  }
  patchBars();
  if (visible) {
    panel.scrollLeft =
      x * z + Math.max(0, (panel.clientWidth - width * z) / 2) - panel.clientWidth / 2;
    panel.scrollTop =
      y * z + Math.max(0, (panel.clientHeight - height * z) / 2) - panel.clientHeight / 2;
    if (scrollY) window.scrollBy(0, panel.getBoundingClientRect().top - top);
  }
}
for (const b of document.querySelectorAll('[data-bar]'))
  b.onclick = () => toggleBars([b.dataset.bar], !collapsedBars[b.dataset.bar]);
for (const b of document.querySelectorAll('[data-view]')) {
  b.addEventListener('click', () => {
    state.view = b.dataset.view;
    save('a-stack-view', state.view);
    render();
  });
  b.addEventListener('keydown', (e) => {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return;
    e.preventDefault();
    const i = views.indexOf(state.view),
      v =
        e.key === 'Home'
          ? views[0]
          : e.key === 'End'
            ? views.at(-1)
            : views[(i + (e.key === 'ArrowRight' ? 1 : views.length - 1)) % views.length];
    $(v + '-tab').click();
    $(v + '-tab').focus();
  });
}
for (const b of document.querySelectorAll('.theme-button'))
  b.addEventListener('click', () => {
    state.theme = b.dataset.theme;
    save('a-stack-theme', state.theme);
    resetMinimap();
    render();
  });
$('search').addEventListener('input', (e) => {
  state.query = e.target.value;
  render();
});
$('search').addEventListener('keydown', (e) => {
  if (e.key === 'Enter') {
    e.preventDefault();
    const root = { now: nowPanel, graph, agents: agentsPanel }[state.view];
    const c = [...root.querySelectorAll('.task-card, .task-row')].find(
      (b) => !b.closest('[hidden]') && !b.closest('[inert]')
    );
    if (c) c.focus();
  }
});
$('status-filter').addEventListener('change', (e) => {
  state.filter = e.target.value;
  render();
});
$('clear-filters').addEventListener('click', () => {
  state.query = '';
  state.filter = 'all';
  $('search').value = '';
  $('status-filter').value = 'all';
  render();
  $('search').focus();
});
$('about-button').onclick = () => {
  $('about-dialog').showModal();
};
document
  .querySelectorAll('[data-close]')
  .forEach((b) => (b.onclick = () => $(b.dataset.close).close()));
const attentionChoices = new Map();
function renderAttention() {
  // Oldest request first, with the question preview and the age of the last change.
  const list = $('attention-list'),
    tasks = model.tasks
      .filter((t) => t.needs_you)
      .sort((a, b) => (a.updated_at < b.updated_at ? -1 : a.updated_at > b.updated_at ? 1 : 0)),
    ids = new Set(tasks.map((t) => t.id));
  const focused = document.activeElement,
    oldOrder = [...list.children],
    oldIndex = oldOrder.indexOf(focused);
  for (const [id, b] of attentionChoices)
    if (!ids.has(id)) {
      b.remove();
      attentionChoices.delete(id);
    }
  placeAll(
    list,
    tasks.map((t) => {
      let b = attentionChoices.get(t.id);
      if (!b) {
        b = el('button', 'dependency choice');
        b.dataset.attentionTask = t.id;
        b.append(
          el('span', 'dependency-name'),
          el('time', 'now-age'),
          el('span', 'choice-question')
        );
        b.onclick = () => {
          $('attention-dialog').close();
          openTask(t.id, collapsedBars.session ? $('compact-attention') : $('attention'));
        };
        attentionChoices.set(t.id, b);
      }
      setText(b.children[0], t.title);
      stamp(b.children[1], t.updated_at);
      setText(b.children[2], t.question_preview || '');
      return b;
    })
  );
  if (!tasks.length && $('attention-dialog').open) {
    $('attention-dialog').close();
    (collapsedBars.top
      ? $({ now: 'now-panel', graph: 'graph-panel', agents: 'agents-panel' }[state.view])
      : $(state.view + '-tab')
    ).focus();
  } else if (oldIndex >= 0 && !focused.isConnected)
    list.children[Math.min(oldIndex, tasks.length - 1)]?.focus();
}
$('attention').onclick = () => {
  const tasks = model.tasks.filter((t) => t.needs_you);
  if (tasks.length === 1)
    openTask(tasks[0].id, collapsedBars.session ? $('compact-attention') : $('attention'));
  else {
    renderAttention();
    $('attention-dialog').showModal();
  }
};
$('compact-attention').onclick = () => $('attention').click();
$('archived').addEventListener('click', () => {
  state.archived = !state.archived;
  save('a-stack-archived', state.archived ? '1' : '0');
  render();
});
setInterval(() => {
  if (!document.hidden && model) {
    updateSource();
    updateRuntimeAges();
    updateNowAges();
  }
}, 1000);
patchBars();
const barObserver = new ResizeObserver(sizeBars);
for (const name of Object.keys(barNames)) barObserver.observe($(name + '-bar'));
patchNotify();
render();
connect();

export { notifyNew, render, toggleBars, updateHint, updateSource };
