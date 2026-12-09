// Task helpers shared by the tabs: model indexes, the filter match, status marks, "new since you looked" and quiet.
import { el, iconNode, labels, load, plural, save, state } from './base.js';
import { model } from './api.js';

// Indexes of the current model, built once per snapshot: Agent names by Task, Task IDs by Agent,
// prerequisite edges by dependent Task, and Tasks by ID. A 2,000-Task Session made the linear scans quadratic.
let indexed = null,
  ownerNames = new Map(),
  agentTasks = new Map(),
  prerequisites = new Map(),
  taskByID = new Map();
function index() {
  if (indexed === model) return;
  indexed = model;
  ownerNames = new Map();
  agentTasks = new Map();
  prerequisites = new Map();
  taskByID = new Map(model.tasks.map((t) => [t.id, t]));
  const add = (map, key, value) => {
    let list = map.get(key);
    if (!list) map.set(key, (list = []));
    list.push(value);
  };
  for (const a of model.assignments) {
    add(ownerNames, a.task_id, a.agent_name);
    add(agentTasks, a.agent_id, a.task_id);
  }
  for (const names of ownerNames.values()) names.sort();
  for (const e of model.dependencies) add(prerequisites, e.dependent_id, e);
}
function owners(t) {
  index();
  return ownerNames.get(t.id) || [];
}
function matches(t) {
  return (
    (state.filter === 'all' ||
      (state.filter === 'blocked' ? t.needs_you : t.progress === state.filter)) &&
    [t.title, t.ticket_ref, t.report_preview, ...owners(t)]
      .join(' ')
      .toLowerCase()
      .includes(state.query.trim().toLowerCase())
  );
}
function status(n, t) {
  const key = t.progress + ':' + t.needs_you;
  if (n.dataset.key === key) return;
  n.dataset.key = key;
  n.className = 'status ' + t.progress;
  n.replaceChildren(
    iconNode(t.progress === 'cancelled' ? 'idle' : t.progress),
    el('span', 'status-label', labels[t.progress] || t.progress)
  );
  if (t.needs_you) n.append(el('span', 'sr-only', ', '), el('span', 'status blocked', 'Needs you')); // the comma is for screen readers
}
// Every card has a left border in its status color, so status still reads at a small zoom; Needs you has a ring.
function statusMark(button, t) {
  const v = t.needs_you ? 'needs-you' : t.progress;
  if (button.dataset.status !== v) button.dataset.status = v;
}
// The number of messages in the Task's mail, as an envelope and a count; hidden without mail.
function mailCount(n, count) {
  const v = String(count || 0);
  n.hidden = !count;
  if (n.dataset.count === v) return;
  n.dataset.count = v;
  n.replaceChildren(...(count ? [iconNode('mail'), document.createTextNode(v)] : []));
}
const mailText = (t) => (t.mail_count ? ` ${plural(t.mail_count, 'Task mail message')}.` : '');
// "New since you looked": a Task or feed item changed after the last-seen time, which this browser keeps per Session
// path. It is saved when the tab is hidden or closed, or by Mark all seen. Without storage, nothing is new.
const seenKey = 'a-stack-seen:' + location.pathname;
let seenAt = Number(load(seenKey)) || 0;
const fresh = (at) => seenAt > 0 && Date.parse(at) > seenAt,
  isNew = (t) => fresh(t.updated_at),
  newText = (t) => (isNew(t) ? ' Changed since you looked.' : '');
function markSeen() {
  if (!model) return;
  seenAt = Math.max(seenAt, ...model.tasks.map((t) => Date.parse(t.updated_at) || 0));
  save(seenKey, String(seenAt));
}
// A quiet Task is Working without a change or Task mail for 30 minutes (the service decides): a "quiet" chip, and
// "Quiet for 45 min." in the label, counted from the later of the last change and the last Task mail.
function quietFor(t) {
  const m = Math.max(
    0,
    Math.floor(
      (Date.now() - Math.max(Date.parse(t.updated_at) || 0, Date.parse(t.last_mail_at) || 0)) /
        60000
    )
  );
  return m < 60 ? `${m} min` : m < 1440 ? `${Math.floor(m / 60)} h` : `${Math.floor(m / 1440)} d`;
}
const quietText = (t) => (t.quiet ? ` Quiet for ${quietFor(t)}.` : '');
function quietChip(n, t) {
  n.hidden = !t.quiet;
  const tip = t.quiet ? `No change and no Task mail for ${quietFor(t)}` : '';
  if (n.title !== tip) n.title = tip;
}
const chip = () => el('span', 'quiet-chip', 'quiet');
// Screen reader labels: a sentence ends with one mark, so a question keeps its own; a list reads "A, B and C".
const sentence = (s) => (/[.?!…]$/.test(s) ? s : s + '.');
const listing = (a) =>
  a.length < 3 ? a.join(' and ') : a.slice(0, -1).join(', ') + ' and ' + a.at(-1);
const asked = (t) =>
  t.needs_you
    ? ' ' + sentence(t.question_preview ? 'Needs you: ' + t.question_preview : 'Needs you')
    : '';
const done = (t) => t.progress === 'finished' || t.progress === 'cancelled';
const compactTask = (t) => done(t) && !t.needs_you;

export {
  agentTasks,
  asked,
  chip,
  compactTask,
  done,
  fresh,
  index,
  isNew,
  listing,
  mailCount,
  mailText,
  markSeen,
  matches,
  newText,
  owners,
  prerequisites,
  quietChip,
  quietText,
  seenAt,
  sentence,
  status,
  statusMark,
  taskByID
};
