// The Agents tab: one card per Agent with its Task rows.
import {
  $,
  age,
  el,
  iconNode,
  labels,
  load,
  placeAll,
  plural,
  save,
  setText,
  stamp,
  state
} from './base.js';
import { model } from './api.js';
import {
  agentTasks,
  asked,
  chip,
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
  taskByID
} from './tasks.js';
import { openTask } from './detail.js';

const rows = new Map();
// The Agents tab: one card per Agent, the most urgent first or by name, Unassigned last. Needs you and Working
// always show; Waiting shows its 4 newest, then "N more waiting", but all 5 of 5, since a fold of one row saves
// nothing; finished and cancelled Tasks fold away. While a search or a filter is set, every matching Task shows.
// Cards and rows are patched in place, so focus stays.
const rank = (t) =>
  t.needs_you ? 0 : t.progress === 'working' ? 1 : t.progress === 'waiting' ? 2 : 3;
const newest = (a, b) =>
  a.updated_at < b.updated_at ? 1 : a.updated_at > b.updated_at ? -1 : a.id < b.id ? -1 : 1;
const chipKinds = [
  ['needs', 'attention', 'needs you'],
  ['working', 'working', 'working'],
  ['waiting', 'waiting', 'waiting'],
  ['done', 'finished', 'done']
];
const folds = new Set(); // the open folds, only in memory: 'w' or 'd' and the Agent ID
state.agentSort = load('a-stack-agent-sort') === 'name' ? 'name' : 'urgency';
function agentGroups() {
  index();
  const groups = [...model.agents, { id: 'unassigned', name: 'Unassigned' }]
    .map((a) => {
      const all =
        a.id === 'unassigned'
          ? model.tasks.filter((t) => t.unassigned)
          : (agentTasks.get(a.id) || []).map((id) => taskByID.get(id)).filter(Boolean);
      const tasks = all
          .filter((t) => state.archived || !t.archived)
          .sort((x, y) => rank(x) - rank(y) || newest(x, y)),
        counts = [0, 0, 0, 0];
      for (const t of tasks) counts[rank(t)]++;
      return {
        a,
        tasks,
        counts,
        hidden: all.length - tasks.length,
        ask:
          tasks
            .filter((t) => t.needs_you)
            .map((t) => t.updated_at)
            .sort()[0] || ''
      };
    })
    .filter((g) => g.a.id !== 'unassigned' || g.tasks.length);
  // Most urgent: Needs you first, the oldest question first; then the most Working, then the most Waiting.
  const key = (g) => [
    g.a.id === 'unassigned' ? 1 : 0,
    ...(state.agentSort === 'urgency'
      ? [g.counts[0] ? 0 : 1, g.ask, -g.counts[1], -g.counts[2]]
      : [])
  ];
  return groups.sort((x, y) => {
    const a = key(x),
      b = key(y);
    for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return a[i] < b[i] ? -1 : 1;
    return x.a.name < y.a.name ? -1 : x.a.name > y.a.name ? 1 : 0;
  });
}
function makeAgentCard(id) {
  const section = el('section', 'agent-row'),
    heading = el('header', 'agent-heading'),
    identity = el('div', 'agent-identity'),
    avatar = el('span', 'agent-avatar'),
    names = el('div'),
    name = el('h2', 'agent-name'),
    meta = el('div', 'agent-meta'),
    notice = el('span', 'chip notice-off', 'Notices off'),
    chips = el('div', 'chips');
  const mailWait = el('p', 'agent-meta');
  const open = el('ul', 'task-rows'),
    moreWaiting = el('button', 'fold'),
    moreDone = el('button', 'fold'),
    doneList = el('ul', 'task-rows done'),
    empty = el('p', 'agent-empty');
  avatar.setAttribute('aria-hidden', 'true');
  identity.append(avatar, names);
  names.append(name, meta, notice, mailWait);
  heading.append(identity, chips);
  section.append(heading, open, moreWaiting, moreDone, doneList, empty);
  for (const [button, kind] of [
    [moreWaiting, 'w'],
    [moreDone, 'd']
  ]) {
    button.append(iconNode('chevron'), el('span'));
    button.onclick = () => {
      const k = kind + id;
      if (!folds.delete(k)) folds.add(k);
      patchAgents();
    };
  }
  return {
    section,
    name,
    avatar,
    meta,
    notice,
    mailWait,
    chips,
    open,
    moreWaiting,
    moreDone,
    doneList,
    empty,
    rows: new Map()
  };
}
function makeRow(t) {
  const li = el('li'),
    b = el('button', 'task-row'),
    st = el('span', 'row-status'),
    main = el('span', 'row-main'),
    title = el('span', 'row-title'),
    question = el('span', 'row-question'),
    others = el('span', 'row-meta'),
    side = el('span', 'row-side'),
    quiet = chip(),
    mail = el('span', 'mail-count'),
    when = el('time', 'now-age');
  main.append(title, question, others);
  side.append(quiet, mail, when);
  b.append(st, main, side);
  li.append(b);
  b.dataset.openTask = t.id;
  b.addEventListener('click', () => openTask(t.id, b));
  return { li, b, st, title, question, others, quiet, mail, when };
}
function patchRow(r, t, agent) {
  const kind = t.needs_you ? 'needs-you' : t.progress;
  if (r.st.dataset.key !== kind) {
    r.st.dataset.key = kind;
    r.st.className = 'row-status ' + kind;
    r.st.replaceChildren(
      iconNode(t.needs_you ? 'attention' : t.progress === 'cancelled' ? 'idle' : t.progress)
    );
  }
  const others = owners(t).filter((n) => n !== agent);
  setText(r.title, t.title);
  setText(r.question, t.needs_you ? t.question_preview || '' : '');
  r.question.hidden = !r.question.textContent;
  setText(
    r.others,
    others.length
      ? 'with ' +
          others.slice(0, 2).join(', ') +
          (others.length > 2 ? ` +${others.length - 2}` : '')
      : ''
  );
  r.others.hidden = !others.length;
  mailCount(r.mail, t.mail_count);
  quietChip(r.quiet, t);
  stamp(r.when, t.updated_at);
  r.b.classList.toggle('selected', state.selected === t.id);
  r.b.classList.toggle('archived', !!t.archived);
  r.b.setAttribute(
    'aria-label',
    `${sentence(t.title)} ${labels[t.progress]}.${quietText(t)}${t.archived ? ' Archived.' : ''}${asked(t)}${others.length ? ' With ' + listing(others) + '.' : ''}${mailText(t)} Changed ${age(t.updated_at)}.${newText(t)}`
  );
  r.b.classList.toggle('is-new', isNew(t));
  return r.li;
}
function patchAgents() {
  const focused = document.activeElement,
    filtering = !!state.query.trim() || state.filter !== 'all',
    groups = agentGroups(),
    live = new Set();
  let needs = 0,
    working = 0,
    idle = 0;
  for (const g of groups) {
    const id = g.a.id,
      me = id === 'unassigned' ? '' : g.a.name,
      [n, w, wait] = g.counts;
    live.add(id);
    if (id !== 'unassigned') {
      if (n) needs++;
      if (w) working++;
      if (!n && !w && !wait) idle++;
    }
    let r = rows.get(id);
    if (!r) {
      r = makeAgentCard(id);
      rows.set(id, r);
    }
    setText(r.name, g.a.name);
    setText(r.avatar, g.a.name.slice(0, 2));
    setText(r.meta, id === 'unassigned' ? 'No assignee' : agentMeta(g.a));
    setText(
      r.mailWait,
      [g.a.orchestrator_warning, ...(g.a.mail_waits || []).map((w) => w.text)]
        .filter(Boolean)
        .join('. ')
    );
    r.mailWait.hidden = !r.mailWait.textContent;
    const warning = g.a.notice_warning;
    r.notice.hidden = !warning;
    r.notice.title = warning ? `${warning.reason}: ${warning.fix}` : '';
    r.notice.textContent = warning?.unresolved_uncertain
      ? `Notices uncertain (${warning.unresolved_uncertain})`
      : warning?.reason?.startsWith('notice_waiting_')
        ? 'Notice waiting'
        : 'Notices off';
    r.notice.setAttribute(
      'aria-label',
      warning ? `${r.notice.textContent}: ${r.notice.title}` : ''
    );
    r.section.classList.toggle('urgent', n > 0);
    r.section.classList.toggle('idle', !n && !w && !wait);
    const chipKey = g.counts.join();
    if (r.chips.dataset.key !== chipKey) {
      r.chips.dataset.key = chipKey;
      r.chips.replaceChildren(
        ...chipKinds.flatMap(([kind, name, word], i) => {
          if (!g.counts[i]) return [];
          const c = el('span', 'chip ' + kind);
          c.append(iconNode(name), document.createTextNode(`${g.counts[i]} ${word}`));
          return [c];
        })
      );
    }
    const ids = new Set(g.tasks.map((t) => t.id));
    for (const k of r.rows.keys()) if (!ids.has(k)) r.rows.delete(k);
    const row = (t) => {
      let x = r.rows.get(t.id);
      if (!x) {
        x = makeRow(t);
        r.rows.set(t.id, x);
      }
      return patchRow(x, t, me);
    };
    const shown = filtering ? g.tasks.filter(matches) : g.tasks,
      waiting = shown.filter((t) => rank(t) === 2),
      doneTasks = shown.filter((t) => rank(t) === 3);
    const allWaiting = filtering || waiting.length <= 5 || folds.has('w' + id),
      allDone = filtering || folds.has('d' + id);
    placeAll(
      r.open,
      shown
        .filter((t) => rank(t) < 2)
        .concat(allWaiting ? waiting : waiting.slice(0, 4))
        .map(row)
    );
    placeAll(r.doneList, allDone ? doneTasks.map(row) : []);
    r.moreWaiting.hidden = filtering || waiting.length <= 5;
    r.moreDone.hidden = filtering || !doneTasks.length;
    setText(
      r.moreWaiting.lastChild,
      allWaiting ? 'Show fewer waiting' : `${waiting.length - 4} more waiting`
    );
    r.moreWaiting.setAttribute('aria-expanded', String(allWaiting));
    setText(r.moreDone.lastChild, `${plural(doneTasks.length, 'finished or cancelled Task')}`);
    r.moreDone.setAttribute('aria-expanded', String(allDone));
    r.open.hidden = !r.open.children.length;
    r.doneList.hidden = !r.doneList.children.length;
    setText(
      r.empty,
      g.tasks.length ? '' : g.hidden ? `${plural(g.hidden, 'archived Task')} hidden.` : 'No Tasks.'
    );
    r.empty.hidden = !!g.tasks.length;
    r.section.hidden = filtering && !shown.length;
  }
  for (const [id, r] of rows)
    if (!live.has(id)) {
      r.section.remove();
      rows.delete(id);
    }
  placeAll(
    $('agent-list'),
    groups.map((g) => rows.get(g.a.id).section)
  );
  const agents = model.agents.length;
  setText(
    $('agents-summary'),
    agents
      ? `${plural(agents, 'Agent')}: ${needs} with Needs you, ${working} working, ${idle} with nothing open`
      : ''
  );
  document.querySelector('.agents-bar').hidden = !agents;
  for (const b of document.querySelectorAll('[data-sort]'))
    b.setAttribute('aria-pressed', String(b.dataset.sort === state.agentSort));
  if (focused && focused !== document.activeElement && focused.isConnected)
    focused.focus({ preventScroll: true });
}
for (const b of document.querySelectorAll('[data-sort]'))
  b.addEventListener('click', () => {
    state.agentSort = b.dataset.sort;
    save('a-stack-agent-sort', state.agentSort);
    if (model) patchAgents();
  });
// The runtime state is what the service last observed, so it says "unverified" and its age.
function agentMeta(a) {
  return `${a.id === model.snapshot.session.orchestrator_id ? 'Orchestrator' : 'Agent'}${a.machine ? ' · ' + a.machine : ''} · runtime ${a.runtime_attached ? a.runtime_state || 'unknown' : 'unbound'} · unverified${a.observed_at ? ' · ' + age(a.observed_at) : ''}`;
}
function updateRuntimeAges() {
  if (model && state.view === 'agents')
    for (const a of model.agents) {
      const r = rows.get(a.id);
      if (r) setText(r.meta, agentMeta(a));
    }
}

export { newest, patchAgents, updateRuntimeAges };
