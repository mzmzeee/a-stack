// The task details dialog, its answer form and the details read.
import { $, collapsedBars, el, iconNode, labels, setText, state } from './base.js';
import { model, pages, refresh, request } from './api.js';
import { done, index, listing, owners, status, taskByID } from './tasks.js';
import { mailSection, patchMail, resetMail } from './mail.js';
import { render } from './app.js';

let detailKey = '',
  detailEpoch = 0,
  returnFocus;
const dialog = $('task-dialog');
const top = el('div', 'detail-top'),
  kicker = el('span', 'detail-kicker', 'TASK DETAILS'),
  close = el('button', 'icon-button');
close.setAttribute('aria-label', 'Close task details');
close.append(iconNode('close'));
close.onclick = () => dialog.close();
top.append(kicker, close);
// The details: a property grid (status, Agents, Ticket, both directions of dependencies), then the sections that
// have content, then Task mail. Service details such as the read revision go in the footnote.
const body = el('div', 'detail-body'),
  detailTitle = el('h2'),
  detailStatus = el('div', 'status'),
  detailArchive = el('p', 'detail-archive'),
  detailLoading = el('p', 'detail-footnote'),
  props = el('dl', 'detail-props'),
  detailFields = {},
  propRows = {};
detailTitle.id = 'detail-title';
body.append(detailTitle, detailArchive, props);
for (const [key, label] of Object.entries({
  status: 'Status',
  owners: 'Agents',
  ticket: 'Ticket',
  requires: 'Requires',
  requiredBy: 'Required by'
})) {
  const row = el('div', 'detail-prop'),
    dd = el('dd');
  row.append(el('dt', '', label), dd);
  props.append(row);
  propRows[key] = row;
  detailFields[key] = dd;
}
detailFields.status.append(detailStatus);
for (const [key, label] of Object.entries({
  question: 'Needs you',
  answered: 'Answered',
  report: 'Latest report',
  description: 'Description',
  reason: 'Reason',
  result: 'Result',
  claims: 'File claims',
  claimWarnings: 'Overlapping claims',
  references: 'File references'
})) {
  const section = el('section', 'detail-section'),
    h = el('h3', '', label),
    content = el('div', 'detail-text');
  section.append(h, content);
  section.hidden = true;
  body.append(section);
  detailFields[key] = content;
}
detailFields.question.parentElement.classList.add('detail-question');
// The view's one write: the Operator's answer to the open Needs you question. Each answer gets a fresh operation ID;
// sending the same text to the same question again reuses it, so the service stores the answer once.
const answerInput = el('textarea', 'answer-input'),
  answerCount = el('span', 'answer-count'),
  answerSend = el('button', 'answer-send', 'Send'),
  answerNote = el('p', 'answer-note'),
  answerBox = el('div', 'answer-box');
{
  const label = el('label', 'answer-label', 'Your answer'),
    row = el('div', 'answer-row');
  answerInput.id = 'answer-text';
  label.htmlFor = answerInput.id;
  answerCount.id = 'answer-count';
  answerInput.rows = 3;
  answerInput.setAttribute('aria-describedby', answerCount.id);
  answerInput.setAttribute('aria-keyshortcuts', 'Control+Enter Meta+Enter');
  answerNote.setAttribute('role', 'status');
  answerNote.tabIndex = -1;
  row.append(answerCount, answerSend);
  answerBox.append(label, answerInput, row);
  answerBox.hidden = true;
  detailFields.question.parentElement.append(answerBox);
  detailFields.question.parentElement.after(answerNote);
}
const operatorLabel = (a) =>
  a.actor_name || (a.actor_login ? `Operator (${a.actor_login})` : 'Operator');
const answer = { task: null, question: '', op: '', sent: '', busy: false, refused: false };
let answerFocus = false;
function patchAnswer() {
  const n = new TextEncoder().encode(answerInput.value).length,
    over = n > 4096;
  setText(answerCount, `${n.toLocaleString('en-US')} / 4,096 bytes${over ? ' · too long' : ''}`);
  answerCount.classList.toggle('over', over);
  answerInput.setAttribute('aria-invalid', String(over));
  answerSend.disabled = !answer.question || over || !answerInput.value.trim();
  answerSend.setAttribute('aria-disabled', String(answer.busy));
  answerInput.readOnly = answer.busy; // busy keeps the focus on Send
}
function resetAnswer(id) {
  Object.assign(answer, { task: id, question: '', op: '', sent: '', refused: false });
  answerInput.value = '';
  setText(answerNote, '');
  answerBox.hidden = true;
  patchAnswer();
}
function answerSent() {
  const to = owners(taskByID.get(answer.task) || {}),
    inside = answerBox.contains(document.activeElement);
  Object.assign(answer, { sent: answer.question, op: '' });
  answerInput.value = '';
  answerBox.hidden = true;
  setText(
    answerNote,
    to.length
      ? `Sent to ${listing(to)}.`
      : 'Sent. The Task has no Agents yet; the answer waits in its Task mail.'
  );
  if (inside) answerNote.focus();
}
// After each details read: the box shows while the Task has an open question that this page did not just answer.
// When the question goes away after a send whose reply was lost, and the answered question holds this text, it arrived.
function showAnswer(q, a) {
  const id = q?.id || '';
  if (id !== answer.question) {
    if (answer.op && a?.id === answer.question && a.answer === answerInput.value) answerSent();
    else if (answer.question && answerInput.value.trim() && !answer.refused)
      setText(
        answerNote,
        id
          ? 'The question changed. Check your answer before you send it.'
          : 'This question was answered or resolved meanwhile.'
      );
    else if (id && !answer.refused) setText(answerNote, ''); // a new question: the last "Sent to" goes
    Object.assign(answer, { question: id, op: '', refused: false });
  }
  const inside = answerBox.contains(document.activeElement);
  answerBox.hidden = !id || answer.sent === id;
  patchAnswer();
  if (inside && answerBox.hidden) (answerNote.textContent ? answerNote : close).focus(); // the focus stays near, on the note that says why
  if (answerFocus) {
    answerFocus = false;
    if (!answerBox.hidden) answerInput.focus();
  }
}
const answerErrors = {
  forbidden: 'Open the view again with a-stack.',
  unauthorized: 'Open the view again with a-stack.',
  session_closed: 'This Session is closed, so it takes no more answers.',
  invalid_input:
    'The service refused the answer: it must be 1 to 4,096 bytes of plain text, without control characters.',
  not_found: 'This Task is no longer in the Session.'
};
async function sendAnswer() {
  patchAnswer();
  if (answerSend.disabled || answer.busy) return;
  const task = answer.task,
    question = answer.question;
  answer.op ||=
    'view-' +
    [...crypto.getRandomValues(new Uint8Array(12))]
      .map((b) => b.toString(16).padStart(2, '0'))
      .join('');
  answer.busy = true;
  patchAnswer();
  setText(answerNote, 'Sending…');
  try {
    await request('/v1/task/answer', {
      operation_id: answer.op,
      task_id: task,
      question_id: question,
      answer: answerInput.value
    });
    if (answer.task !== task || answer.question !== question) return;
    answerSent();
    refresh();
  } catch (error) {
    if (answer.task !== task) return;
    const restarted = error.status === 409 && /instance/.test(error.detail || ''),
      refused = error.code === 'conflict' && !restarted;
    answer.refused = refused;
    setText(
      answerNote,
      restarted
        ? 'The service restarted. Send again.'
        : refused
          ? error.detail ||
            'This question was already answered or replaced. The details show the current state.'
          : answerErrors[error.code] ||
            'The service did not answer. Send again: the answer is stored once.'
    );
    if (error.code === 'conflict') {
      detailKey = '';
      refresh();
    }
  } finally {
    answer.busy = false;
    patchAnswer();
  }
}
answerInput.addEventListener('input', () => {
  answer.op = '';
  patchAnswer();
});
answerInput.addEventListener('keydown', (e) => {
  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
    e.preventDefault();
    sendAnswer();
  }
});
answerSend.onclick = sendAnswer;
function detailText(name, text) {
  setText(detailFields[name], text || '');
  detailFields[name].parentElement.hidden = !text;
}
body.append(mailSection, detailLoading);
dialog.append(top, body);
dialog.addEventListener('close', () => {
  detailEpoch++;
  state.selected = null;
  detailKey = '';
  render();
  if (
    returnFocus?.isConnected &&
    !returnFocus.closest('[inert]') &&
    !returnFocus.closest('[hidden]')
  )
    returnFocus.focus();
  else
    (collapsedBars.top
      ? $({ now: 'now-panel', graph: 'graph-panel', agents: 'agents-panel' }[state.view])
      : $(state.view + '-tab')
    ).focus();
});
function openTask(id, focus) {
  if (state.view === 'graph') state.focus = id;
  if (state.selected !== id) {
    resetMail(id);
    resetAnswer(id);
    for (const name of [
      'description',
      'report',
      'reason',
      'result',
      'question',
      'answered',
      'claims',
      'claimWarnings',
      'references'
    ])
      detailText(name, '');
    delete detailFields.references.dataset.key;
  }
  returnFocus = focus || returnFocus;
  state.selected = id;
  detailKey = '';
  detailEpoch++;
  render();
  if (!dialog.open) {
    dialog.showModal();
    close.focus();
  }
}
const archiveReasons = {
  command: 'Archived with task archive.',
  chain: 'Archived: every Task that depends on it is finished or cancelled.',
  age: 'Archived: it ended more than 24 hours ago.'
};
function patchDetailMetadata(t) {
  setText(detailTitle, t.title);
  status(detailStatus, t);
  setText(detailArchive, t.archived ? archiveReasons[t.archived_reason] || 'Archived.' : '');
  detailArchive.hidden = !t.archived;
  setText(detailFields.ticket, t.ticket_ref || '');
  propRows.ticket.hidden = !t.ticket_ref;
  setText(detailFields.owners, owners(t).join(', ') || 'Unassigned');
  patchMail(t);
  patchDependencies(t, detailFields, propRows, Infinity, (o) => openTask(o.id, returnFocus));
}
// Both directions, each with the other Task's status icon: open Tasks first, then by title. The peek shows the
// first few and "+N more".
function patchDependencies(t, fields, rowsOf, limit, pick) {
  index();
  const order = (a, b) => done(a) - done(b) || (a.title < b.title ? -1 : a.title > b.title ? 1 : 0);
  const requires = model.dependencies
    .filter((e) => e.dependent_id === t.id)
    .map((e) => taskByID.get(e.prerequisite_id))
    .filter(Boolean)
    .sort(order);
  const requiredBy = model.dependencies
    .filter((e) => e.prerequisite_id === t.id)
    .map((e) => taskByID.get(e.dependent_id))
    .filter(Boolean)
    .sort(order);
  for (const [key, list] of [
    ['requires', requires],
    ['requiredBy', requiredBy]
  ]) {
    const dd = fields[key],
      signature = t.id + JSON.stringify(list.map((o) => [o.id, o.title, o.progress, o.archived]));
    rowsOf[key].hidden = !list.length;
    if (dd.dataset.key === signature) continue;
    dd.dataset.key = signature;
    dd.replaceChildren(
      ...list.slice(0, limit).map((o) => {
        const b = el('button', 'dep-link'),
          mark = el('span', 'status ' + o.progress);
        mark.append(iconNode(o.progress === 'cancelled' ? 'idle' : o.progress));
        b.append(mark, el('span', 'dependency-name', o.title));
        if (o.archived) b.append(el('span', 'dep-note', 'archived'));
        b.setAttribute(
          'aria-label',
          `${o.title}, ${labels[o.progress]}${o.archived ? ', archived' : ''}`
        );
        b.onclick = () => pick(o);
        return b;
      }),
      ...(list.length > limit ? [el('span', 'dep-note', `+${list.length - limit} more`)] : [])
    );
  }
}
async function loadDetail() {
  const t = model.tasks.find((t) => t.id === state.selected);
  if (!t) return;
  patchDetailMetadata(t);
  const key =
    t.id + ':' + t.revision + ':' + t.reference_count + ':' + model.snapshot.session.read_revision;
  if (detailKey === key) return;
  detailKey = key;
  const epoch = ++detailEpoch,
    revision = model.snapshot.session.read_revision;
  setText(detailLoading, 'Loading current details…');
  try {
    const [detail, refs] = await Promise.all([
      request('/v1/task/show', { task_id: t.id, read_revision: revision }),
      pages('references', revision, t.id)
    ]);
    if (epoch !== detailEpoch || state.selected !== t.id) return;
    for (const name of ['description', 'report', 'reason', 'result'])
      detailText(name, detail.data[name]);
    const q = detail.data.question;
    detailText(
      'question',
      q
        ? `${q.question}\nAsked by ${model.agents.find((a) => a.id === q.asker_id)?.name || q.asker_id} at ${new Date(q.asked_at).toLocaleString()}${q.note ? '\n' + q.note : ''}`
        : ''
    );
    showAnswer(q, detail.data.answered_question);
    const a = detail.data.answered_question;
    detailText(
      'answered',
      a
        ? `${a.question}\nAnswer: ${a.answer}\nAnswered by ${operatorLabel(a)} at ${new Date(a.resolved_at).toLocaleString()}`
        : ''
    );
    detailText('claims', (detail.data.claims || []).join('\n'));
    detailText(
      'claimWarnings',
      (detail.data.claim_warnings || [])
        .map(
          (w) =>
            `Warning: overlaps ${w.title} (${w.task_id}) · Agents: ${w.agents.join(', ') || 'Unassigned'} · ${w.paths.join(', ')}`
        )
        .join('\n')
    );
    const referencesKey = JSON.stringify(refs);
    if (detailFields.references.dataset.key !== t.id + referencesKey) {
      detailFields.references.dataset.key = t.id + referencesKey;
      detailFields.references.replaceChildren(
        ...refs.map((ref) => {
          const row = el('div', 'reference'),
            text = el('code', '', ref.location + (ref.revision ? ' @ ' + ref.revision : '')),
            copy = el('button', 'plain-button', 'Copy');
          copy.setAttribute('aria-label', 'Copy reference ' + ref.location);
          copy.onclick = async () => {
            try {
              await navigator.clipboard.writeText(ref.location);
              copy.textContent = 'Copied';
            } catch {
              copy.textContent = 'Select text to copy';
            }
          };
          row.append(text, copy);
          return row;
        })
      );
    }
    detailFields.references.parentElement.hidden = !refs.length;
    setText(
      detailLoading,
      `Viewing changes nothing; only Send answers a question. Read revision ${revision}${t.report_at ? ' · report received ' + new Date(t.report_at).toLocaleString() : ''}.`
    );
  } catch {
    if (epoch === detailEpoch) {
      detailKey = '';
      setText(
        detailLoading,
        'Details unavailable · saved content may be stale. Retrying with the next refresh.'
      );
    }
  }
}
// The peek's Answer button opens the details with the focus in the answer box.
function answerTask(id, focus) {
  answerFocus = true;
  openTask(id, focus);
}

export { answerTask, dialog, loadDetail, openTask, patchDependencies };
