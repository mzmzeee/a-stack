// The graph peek, the focused Task and keyboard navigation.
import {
  $,
  agentsPanel,
  barNames,
  collapsedBars,
  el,
  graph,
  iconNode,
  nowPanel,
  panel,
  plural,
  setText,
  stamp,
  state
} from './base.js';
import { model } from './api.js';
import { isNew, owners, status, taskByID } from './tasks.js';
import { cards, mapOn, ports, positions, setMinimap, unlinkedTasks } from './graph.js';
import { answerTask, openTask, patchDependencies } from './detail.js';
import { render, toggleBars } from './app.js';

// The side peek: a non-modal panel at the right of the graph (a bottom sheet on phones) with a summary of one Task.
// A click on a card, or Space, opens it. It never takes or traps the focus: j and k move the focus to the next or
// previous card in layout order and the peek follows. Escape closes it and puts the focus back on the card. The title
// is a polite live region, so a screen reader hears the new Task. The full details stay a modal dialog.
const peekBox = $('peek'),
  peekCount = el('span', 'peek-count'),
  peekClose = el('button', 'icon-button'),
  peekTitle = el('h2'),
  peekStatus = el('div', 'status'),
  peekQuestion = el('p', 'peek-question'),
  peekProps = el('dl', 'detail-props'),
  peekWhen = el('time', 'now-age'),
  peekNew = el('span'),
  peekReport = el('p', 'peek-report'),
  peekOpen = el('button', 'plain-button', 'Open details'),
  peekAnswer = el('button', 'plain-button peek-answer', 'Answer'),
  peekFields = {},
  peekRows = {};
let peekID = null;
{
  const head = el('div', 'detail-top'),
    inner = el('div', 'peek-body');
  peekTitle.id = 'peek-title';
  peekTitle.setAttribute('aria-live', 'polite');
  peekClose.setAttribute('aria-label', 'Close peek');
  peekClose.append(iconNode('close'));
  peekClose.onclick = () => closePeek();
  head.append(peekCount, peekClose);
  for (const [key, label] of Object.entries({
    status: 'Status',
    owners: 'Agents',
    ticket: 'Ticket',
    requires: 'Requires',
    requiredBy: 'Required by',
    mail: 'Task mail',
    changed: 'Changed'
  })) {
    const row = el('div', 'detail-prop'),
      dd = el('dd');
    row.append(el('dt', '', label), dd);
    peekProps.append(row);
    peekRows[key] = row;
    peekFields[key] = dd;
  }
  peekFields.status.append(peekStatus);
  peekFields.changed.append(peekWhen, peekNew);
  peekOpen.onclick = () => openTask(peekID, cards.get(peekID)?.button);
  peekAnswer.setAttribute('aria-label', 'Answer in the details');
  peekAnswer.onclick = () => answerTask(peekID, cards.get(peekID)?.button);
  inner.append(peekTitle, peekQuestion, peekAnswer, peekProps, peekReport, peekOpen);
  peekBox.append(head, inner);
}
const layoutCards = () => [...graph.querySelectorAll('.task-unit:not([inert]) > .task-card')]; // the DOM follows the layout
function peek(id) {
  peekID = id;
  setFocus(id);
}
function closePeek() {
  const c = cards.get(peekID),
    inside = peekBox.contains(document.activeElement);
  peekID = null;
  patchPeek();
  if (inside && c) c.button.focus();
}
function patchPeek() {
  const t = model && taskByID.get(peekID),
    c = cards.get(peekID);
  if (peekID && (!t || !c || c.article.inert)) peekID = null; // gone, archived away or filtered out
  peekBox.hidden = !peekID || state.view !== 'graph';
  if (peekBox.hidden) return;
  const list = layoutCards();
  setText(peekCount, `${list.indexOf(c.button) + 1} of ${list.length}`);
  setText(peekTitle, t.title);
  status(peekStatus, t);
  setText(peekQuestion, t.needs_you ? t.question_preview || 'Needs you' : '');
  peekQuestion.hidden = peekAnswer.hidden = !t.needs_you;
  setText(peekFields.owners, owners(t).join(', ') || 'Unassigned');
  setText(peekFields.ticket, t.ticket_ref || '');
  peekRows.ticket.hidden = !t.ticket_ref;
  setText(peekFields.mail, t.mail_count ? plural(t.mail_count, 'message') : 'None');
  stamp(peekWhen, t.updated_at);
  setText(peekNew, isNew(t) ? ' · new since you looked' : '');
  setText(peekReport, t.report_preview || 'No report yet.');
  patchDependencies(t, peekFields, peekRows, 4, (o) =>
    cards.get(o.id) && !cards.get(o.id).article.inert ? goTo(o.id) : openTask(o.id, c.button)
  );
}
function setFocus(id) {
  linkCycle = null;
  state.focus = id;
  state.unlinked = false;
  if (!id) peekID = null;
  render();
}
$('unlinked').onclick = () => {
  const on = !state.unlinked;
  state.focus = null;
  peekID = null;
  state.unlinked = on;
  render();
  const first = on && cards.get(unlinkedTasks()[0]?.id);
  if (first) first.button.scrollIntoView({ block: 'nearest', inline: 'nearest' });
};
// Navigation focuses and highlights a card; an open peek follows.
function goTo(id) {
  const b = cards.get(id).button;
  b.focus({ preventScroll: true });
  b.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  if (peekID) peekID = id;
  setFocus(id);
}
function navigationHint(text) {
  const n = $('navigation-hint');
  n.textContent = '';
  requestAnimationFrame(() => {
    n.textContent = text;
  });
}
// Use every direct dependency, including implied lines. Filtered and hidden archived cards are not destinations.
// H/L keep the starting Task as their anchor until another motion or selection, so they visit siblings, not a chain.
function linkedTask(id, direction, cycle) {
  const previous =
      cycle &&
      linkCycle?.direction === direction &&
      linkCycle.last === id &&
      positions.has(linkCycle.anchor)
        ? linkCycle
        : null,
    anchor = previous ? previous.anchor : id;
  if (!positions.has(anchor)) return;
  const from = direction === 'h' ? 'dependent_id' : 'prerequisite_id',
    to = direction === 'h' ? 'prerequisite_id' : 'dependent_id';
  const ids = [
    ...new Set(model.dependencies.filter((e) => e[from] === anchor).map((e) => e[to]))
  ].filter((id) => cards.has(id) && !cards.get(id).article.inert);
  const y = (id) => positions.get(id).y + (ports.get(id) || 0),
    origin = y(anchor);
  ids.sort((a, b) => y(a) - y(b) || a.localeCompare(b));
  if (!ids.length) {
    navigationHint(`No visible ${direction === 'h' ? 'prerequisite' : 'dependent'}.`);
    return;
  }
  const nearest = ids.reduce((a, b) => (Math.abs(y(b) - origin) < Math.abs(y(a) - origin) ? b : a));
  const next = previous && ids.includes(id) ? ids[(ids.indexOf(id) + 1) % ids.length] : nearest;
  goTo(next);
  if (cycle) linkCycle = { anchor, direction, last: next };
}
// Keys. Single-key shortcuts work only while the focus is in the Graph tab (its peek included) or the Agents tab
// (WCAG 2.1.4), so typing elsewhere never triggers one; never with Ctrl, Alt or Meta, and never under a modal dialog.
// Every key only moves around or shows something: none changes the Session. Ctrl-d/u remain browser shortcuts.
let prefix = '',
  prefixAt = 0,
  linkCycle = null;
const resetKeys = () => {
  prefix = '';
  linkCycle = null;
};
document.addEventListener('pointerdown', resetKeys);
document.addEventListener('focusin', () => {
  prefix = '';
});
$('keys-button').onclick = () => $('keys-dialog').showModal();
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && e.target === $('search') && state.query) {
    e.preventDefault();
    $('search').value = '';
    state.query = '';
    render();
    return;
  } // the search text goes first
  if (
    e.ctrlKey ||
    e.metaKey ||
    e.altKey ||
    e.isComposing ||
    document.querySelector('dialog[open]')
  ) {
    resetKeys();
    return;
  }
  const where =
      panel.contains(e.target) || peekBox.contains(e.target)
        ? 'graph'
        : agentsPanel.contains(e.target)
          ? 'agents'
          : '',
    k = e.key;
  if (!where || e.target.closest('input, select, textarea') || e.target.isContentEditable) {
    resetKeys();
    return;
  }
  const pending = Date.now() - prefixAt < 1500 ? prefix : '';
  prefix = '';
  if (k !== 'H' && k !== 'L' && k !== 'Shift') linkCycle = null;
  if (k === 'Escape') {
    if (where !== 'graph') return;
    if (peekID) {
      e.preventDefault();
      closePeek();
    } else if (state.focus || state.unlinked) {
      e.preventDefault();
      setFocus(null);
    }
    return;
  }
  const card = e.target.closest('.task-card'),
    current = card?.dataset.openTask || state.focus;
  const end = (last) => {
    const list = layoutCards(),
      b = last ? list.at(-1) : list[0];
    if (b) goTo(b.dataset.openTask);
  };
  const centre = () => {
    const b = cards.get(current)?.button;
    if (b && !b.closest('[inert]')) b.scrollIntoView({ block: 'center', inline: 'center' });
    else navigationHint('Focus a Task to centre it.');
  };
  const needs = (direction) => {
    const list =
      where === 'graph'
        ? layoutCards()
        : [...agentsPanel.querySelectorAll('.task-row')].filter(
            (b) => !b.closest('[hidden], [inert]')
          );
    const asks = list.filter((b) =>
      where === 'graph'
        ? b.dataset.status === 'needs-you'
        : b.querySelector('.row-status.needs-you')
    );
    const i = list.indexOf(e.target.closest('.task-card, .task-row') || cards.get(current)?.button);
    const b =
      direction > 0
        ? asks.find((b) => list.indexOf(b) > i) || asks[0]
        : asks.findLast((b) => i < 0 || list.indexOf(b) < i) || asks.at(-1);
    if (!b) {
      navigationHint('No visible Task needs you.');
      return;
    }
    if (where === 'graph') goTo(b.dataset.openTask);
    else {
      b.focus({ preventScroll: true });
      b.scrollIntoView({ block: 'nearest' });
    }
  };
  const act = {
    '?': () => $('keys-dialog').showModal(),
    '/': () => {
      if (collapsedBars.session) toggleBars(['session'], false);
      $('search').focus();
    },
    g: e.repeat
      ? null
      : () => {
          prefix = 'g';
          prefixAt = Date.now();
        },
    u: () => needs(1),
    ']': () => needs(1),
    '[': () => needs(-1),
    t: e.repeat
      ? null
      : () => toggleBars(Object.keys(barNames), !Object.values(collapsedBars).every(Boolean))
  };
  if (where === 'graph')
    Object.assign(act, {
      j: () => step(1),
      k: () => step(-1),
      h: () => linkedTask(current, 'h', false),
      l: () => linkedTask(current, 'l', false),
      H: () => linkedTask(current, 'h', true),
      L: () => linkedTask(current, 'l', true),
      G: () => end(true),
      c: centre,
      z: e.repeat
        ? null
        : () => {
            prefix = 'z';
            prefixAt = Date.now();
          },
      ' ': card
        ? () => {
            const id = card.dataset.openTask;
            if (peekID === id) closePeek();
            else peek(id);
          }
        : null,
      f: () => $('zoom-fit').click(),
      '+': () => $('zoom-in').click(),
      '=': () => $('zoom-in').click(),
      '-': () => $('zoom-out').click(),
      0: () => $('zoom-reset').click(),
      m: e.repeat ? null : () => setMinimap(!mapOn)
    });
  function step(d) {
    const list = layoutCards();
    if (!list.length) return;
    let i = list.indexOf(card || cards.get(state.focus)?.button);
    i = i < 0 ? (d > 0 ? 0 : list.length - 1) : Math.max(0, Math.min(list.length - 1, i + d));
    goTo(list[i].dataset.openTask);
  }
  const run =
    pending === 'g' && ['n', 'v', 'a'].includes(k)
      ? () => {
          const v = { n: 'now', v: 'graph', a: 'agents' }[k];
          $(v + '-tab').click();
          ({ now: nowPanel, graph: panel, agents: agentsPanel })[v].focus();
        }
      : !e.repeat && where === 'graph' && pending === 'g' && k === 'g'
        ? () => end(false)
        : !e.repeat && where === 'graph' && pending === 'z' && k === 'z'
          ? centre
          : Object.hasOwn(act, k) && act[k];
  if (!run) return;
  e.preventDefault();
  run();
});

export { patchPeek, peek, peekBox, setFocus };
