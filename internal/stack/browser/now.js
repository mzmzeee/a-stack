// The Now tab: the status columns, Stalled and the feed of changes.
import { $, age, el, iconNode, labels, placeAll, plural, setText, stamp, state } from './base.js';
import { model } from './api.js';
import {
  asked,
  chip,
  done,
  fresh,
  isNew,
  listing,
  mailCount,
  mailText,
  matches,
  newText,
  owners,
  prerequisites,
  quietChip,
  quietText,
  sentence,
  status,
  statusMark
} from './tasks.js';
import { newest } from './agents.js';
import { openTask } from './detail.js';
import { render } from './app.js';

// The Now board: one card per Task, moved between columns in place, so focus and scroll positions survive polls.
const columns = [
  { key: 'attention', title: 'Needs you', empty: 'Nothing needs you.' },
  { key: 'working', title: 'Working', empty: 'Nothing is working.' },
  { key: 'waiting', title: 'Waiting', empty: 'Nothing is waiting.' },
  { key: 'done', title: 'Recently finished', empty: 'Nothing has finished yet.' }
].map((c) => {
  const section = el('section', 'now-column'),
    head = el('header', 'now-head'),
    h = el('h2', '', c.title),
    count = el('span', 'now-count'),
    list = el('div', 'now-list'),
    empty = el('p', 'now-empty', c.empty);
  section.dataset.column = c.key;
  h.id = 'now-' + c.key;
  section.setAttribute('aria-labelledby', h.id);
  head.append(h, count);
  section.append(head, list, empty);
  $('now-board').append(section);
  return { ...c, section, count, list, emptyNode: empty };
});
const doneColumn = columns[3],
  more = el('button', 'plain-button now-more');
more.hidden = true;
doneColumn.section.append(more);
more.onclick = () => {
  state.allFinished = !state.allFinished;
  render();
};
const stalledSection = el('section', 'now-column'),
  stalledHead = el('header', 'now-head'),
  stalledTitle = el('h2', '', 'Stalled'),
  stalledList = el('div', 'now-list'),
  stalledCards = new Map();
stalledTitle.id = 'stalled-heading';
stalledSection.setAttribute('aria-labelledby', stalledTitle.id);
stalledHead.append(stalledTitle);
stalledSection.append(stalledHead, stalledList);
$('now-board').parentElement.before(stalledSection);
const nowCards = new Map();
const column = (t) =>
  t.needs_you
    ? 'attention'
    : t.progress === 'working'
      ? 'working'
      : t.progress === 'waiting'
        ? 'waiting'
        : 'done';
const firstLine = (text) =>
  (text || '')
    .split('\n')
    .find((l) => l.trim())
    ?.trim() || '';
function makeNowCard(t) {
  const button = el('button', 'task-card now-card'),
    top = el('span', 'now-top'),
    st = el('span', 'status'),
    quiet = chip(),
    mail = el('span', 'mail-count'),
    when = el('time', 'now-age'),
    title = el('span', 'task-title'),
    own = el('span', 'now-owners'),
    question = el('span', 'now-question'),
    waits = el('span', 'now-waits'),
    note = el('span', 'task-note');
  top.append(st, quiet, mail, when);
  button.append(top, title, own, question, waits, note);
  button.dataset.openTask = t.id;
  button.addEventListener('click', () => openTask(t.id, button));
  return { button, st, quiet, mail, when, title, own, question, waits, note };
}
function patchNowCard(c, t, byID) {
  const names = owners(t),
    blockers = (prerequisites.get(t.id) || [])
      .map((e) => byID.get(e.prerequisite_id))
      .filter((p) => p && !done(p))
      .map((p) => p.title);
  status(c.st, t);
  statusMark(c.button, t);
  mailCount(c.mail, t.mail_count);
  quietChip(c.quiet, t);
  stamp(c.when, t.updated_at);
  setText(c.title, t.title);
  const ownKey = names.join('\n');
  if (c.own.dataset.key !== ownKey) {
    c.own.dataset.key = ownKey;
    c.own.replaceChildren(
      iconNode('agent'),
      el('span', 'owner-name', names.join(', ') || 'Unassigned')
    );
  }
  setText(c.question, t.question_preview || '');
  c.question.hidden = !t.needs_you || !t.question_preview;
  setText(
    c.waits,
    blockers.length
      ? 'Waits for: ' +
          blockers.slice(0, 3).join(', ') +
          (blockers.length > 3 ? ` +${blockers.length - 3} more` : '')
      : ''
  );
  c.waits.hidden = t.progress !== 'waiting' || !blockers.length;
  const report = firstLine(t.report_preview),
    acks = t.overdue_acks ? `${plural(t.overdue_acks, 'overdue acknowledgement')}. ` : '';
  setText(
    c.note,
    acks +
      (t.mail_waits || [])
        .map((w) => `Waiting on ${w.recipient_name} for ${w.minutes} min. `)
        .join('') +
      (report || 'No report yet.')
  );
  c.button.classList.toggle('selected', state.selected === t.id);
  c.button.classList.toggle('archived', !!t.archived);
  c.button.setAttribute(
    'aria-label',
    `${sentence(t.title)} ${labels[t.progress]}.${quietText(t)}${t.archived ? ' Archived.' : ''}${asked(t)} Assigned to ${listing(names) || 'Unassigned'}.${c.waits.hidden ? '' : ' ' + sentence(c.waits.textContent)}${mailText(t)} ${acks}${(t.mail_waits || []).map((w) => `Waiting on ${w.recipient_name} for ${w.minutes} min. `).join('')}Changed ${age(t.updated_at)}.${newText(t)}`
  );
  c.button.classList.toggle('is-new', isNew(t));
}
function patchNow() {
  const focused = document.activeElement,
    byID = new Map(model.tasks.map((t) => [t.id, t]));
  for (const [id] of nowCards) if (!byID.has(id)) nowCards.delete(id);
  const stalled = model.tasks
    .filter(matches)
    .flatMap((t) => (t.mail_waits || []).filter((w) => w.stalled).map((w) => ({ t, w })));
  stalledSection.hidden = !stalled.length;
  const liveStalls = new Set();
  placeAll(
    stalledList,
    stalled.map(({ t, w }) => {
      const key = `${t.id}/${w.recipient_id}/${w.sender_name}`;
      liveStalls.add(key);
      let b = stalledCards.get(key);
      if (!b) {
        b = el('button', 'task-card');
        b.onclick = () => openTask(t.id, b);
        stalledCards.set(key, b);
      }
      setText(b, w.text);
      return b;
    })
  );
  for (const key of stalledCards.keys()) if (!liveStalls.has(key)) stalledCards.delete(key);
  const archivedAll = model.tasks.filter((t) => t.archived).sort(newest),
    archivedShown = archivedAll.filter(matches);
  for (const col of columns) {
    const all = model.tasks.filter((t) => column(t) === col.key && !t.archived).sort(newest),
      shown = all.filter(matches);
    const listed = col === doneColumn && state.allFinished ? shown.concat(archivedShown) : shown;
    placeAll(
      col.list,
      listed.map((t) => {
        let c = nowCards.get(t.id);
        if (!c) {
          c = makeNowCard(t);
          nowCards.set(t.id, c);
        }
        patchNowCard(c, t, byID);
        return c.button;
      })
    );
    setText(
      col.count,
      shown.length === all.length ? String(all.length) : `${shown.length} of ${all.length}`
    );
    col.section.classList.toggle('has-items', all.length > 0);
    setText(col.emptyNode, all.length ? 'No matching Tasks.' : col.empty);
    col.emptyNode.hidden = listed.length > 0;
    if (col === doneColumn) {
      more.hidden = !archivedAll.length;
      setText(
        more,
        state.allFinished
          ? 'Hide archive'
          : `Show archive (${archivedShown.length === archivedAll.length ? archivedAll.length : archivedShown.length + ' of ' + archivedAll.length})`
      );
      more.setAttribute('aria-expanded', String(state.allFinished));
    }
  }
  patchFeed(byID);
  if (focused && focused !== document.activeElement && focused.isConnected)
    focused.focus({ preventScroll: true });
}
// The feed keeps the changes this page has seen: each Task's last action at its updated_at, its report time,
// and differences between polls. A change that is not a Task's latest one shows only while the page watched it.
const events = new Map();
let feedModel = null;
const feedRows = new Map();
const actionKinds = {
  'task.create': 'create',
  'task.status': 'status',
  'task.reopen': 'status',
  'task.report': 'report',
  'task.attention.set': 'ask',
  'task.attention.resolve': 'resolve',
  'task.assign': 'assign',
  'task.unassign': 'assign',
  'task.reference.add': 'refs',
  'task.reference.remove': 'refs',
  'task.archive': 'archive',
  'task.unarchive': 'unarchive',
  'task.answer': 'answer'
};
function addEvent(t, kind, at) {
  if (!at) return;
  const key = `${t.id}|${kind}|${at}`;
  if (events.has(key)) return;
  events.set(key, {
    key,
    task: t.id,
    kind,
    at,
    progress: t.progress,
    text:
      kind === 'report'
        ? firstLine(t.report_preview)
        : kind === 'ask'
          ? t.question_preview || ''
          : ''
  });
}
function collectEvents() {
  const before = feedModel ? new Map(feedModel.tasks.map((t) => [t.id, t])) : null;
  feedModel = model;
  for (const t of model.tasks) {
    const kind = actionKinds[t.last_action] || 'edit';
    if (kind !== 'report') addEvent(t, kind, t.updated_at); // a report is keyed by report_at, a moment before updated_at
    addEvent(t, 'report', t.report_at);
    const p = before?.get(t.id);
    if (!p) continue;
    if (p.progress !== t.progress) addEvent(t, 'status', t.updated_at);
    if (p.needs_you !== t.needs_you && !(kind === 'answer' && !t.needs_you))
      addEvent(t, t.needs_you ? 'ask' : 'resolve', t.updated_at);
  }
  const ids = new Set(model.tasks.map((t) => t.id));
  for (const [k, e] of events) if (!ids.has(e.task)) events.delete(k);
  if (events.size > 300)
    [...events.values()]
      .sort((a, b) => (a.at < b.at ? -1 : 1))
      .slice(0, events.size - 300)
      .forEach((e) => events.delete(e.key));
}
// The action is its own line under the title, so a long title never hides it.
function eventText(e) {
  return {
    status: `Changed to ${labels[e.progress] || e.progress}`,
    create: 'Added',
    report: e.text ? 'Reported: ' + e.text : 'Reported',
    ask: e.text ? 'Needs you: ' + e.text : 'Needs you',
    resolve: 'Needs you resolved',
    assign: 'Agents changed',
    refs: 'File references changed',
    archive: 'Archived',
    unarchive: 'Unarchived',
    answer: 'Answered by the Operator',
    edit: 'Edited'
  }[e.kind];
}
const feedIcons = {
  answer: 'mail',
  ask: 'attention',
  resolve: 'finished',
  archive: 'archive',
  unarchive: 'archive',
  report: 'report',
  refs: 'file',
  assign: 'agents',
  create: 'plus',
  edit: 'edit'
};
function patchFeed(byID) {
  if (feedModel !== model) collectEvents();
  const list = $('feed-list'),
    shown = [...events.values()]
      .filter((e) => byID.has(e.task) && matches(byID.get(e.task)))
      .sort((a, b) => (a.at < b.at ? 1 : a.at > b.at ? -1 : a.key < b.key ? -1 : 1))
      .slice(0, 12);
  for (const k of feedRows.keys()) if (!events.has(k)) feedRows.delete(k);
  placeAll(
    list,
    shown.map((e) => {
      let r = feedRows.get(e.key),
        t = byID.get(e.task);
      if (!r) {
        const li = el('li'),
          b = el('button', 'feed-item'),
          mark = el('span', 'feed-mark'),
          text = el('span', 'feed-text'),
          title = el('span', 'feed-title'),
          what = el('span', 'feed-what'),
          when = el('time', 'now-age');
        mark.append(
          iconNode(
            e.kind === 'status'
              ? e.progress === 'cancelled'
                ? 'idle'
                : e.progress
              : feedIcons[e.kind]
          )
        );
        mark.className = 'feed-mark ' + (e.kind === 'status' ? e.progress : e.kind);
        text.append(title, what);
        b.append(mark, text, when);
        li.append(b);
        b.onclick = () => openTask(e.task, b);
        r = { li, b, title, what, when };
        feedRows.set(e.key, r);
      }
      setText(r.title, t.title);
      setText(r.what, eventText(e));
      stamp(r.when, e.at);
      r.b.setAttribute(
        'aria-label',
        `${t.title}: ${eventText(e)}, ${age(e.at)}.${fresh(e.at) ? ' New since you looked.' : ''}`
      );
      r.b.classList.toggle('is-new', fresh(e.at));
      return r.li;
    })
  );
  $('feed-empty').hidden = shown.length > 0;
}

export { collectEvents, feedModel, patchNow, stalledSection };
