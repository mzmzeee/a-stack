// Task mail in the details: the thread, its pages and mentions.
import { el, iconNode, setText, stamp } from './base.js';
import { model, request } from './api.js';
import { taskByID } from './tasks.js';

// Task mail loads only when the Operator opens the section, oldest first, in pages that follow the mail read cursor.
const mailToggle = el('button', 'mail-toggle'),
  mailThread = el('div', 'mail-thread'),
  mailList = el('ol', 'mail-list'),
  mailStatus = el('p', 'detail-footnote mail-status'),
  mailMore = el('button', 'plain-button mail-more', 'Load more'),
  mailSection = el('section', 'detail-section mail-section');
{
  const h = el('h3');
  mailThread.id = 'mail-thread';
  mailToggle.setAttribute('aria-controls', mailThread.id);
  mailToggle.append(iconNode('chevron'), el('span'));
  h.append(mailToggle);
  mailThread.append(mailList, mailStatus, mailMore);
  mailSection.append(h, mailThread);
}
const mail = {
  task: null,
  open: false,
  cursor: '',
  more: false,
  loaded: 0,
  busy: false,
  epoch: 0,
  ids: new Set()
};
function resetMail(id) {
  Object.assign(mail, {
    task: id,
    open: false,
    cursor: '',
    more: false,
    loaded: 0,
    busy: false,
    ids: new Set()
  });
  mail.epoch++;
  mailList.replaceChildren();
  setText(mailStatus, '');
  mailMore.hidden = true;
  mailThread.hidden = true;
  mailToggle.setAttribute('aria-expanded', 'false');
}
resetMail(null);
// Mentions of Agents in the Session are styled; everything stays text, never HTML.
function mailBody(text) {
  const names = new Set(model.agents.map((a) => a.name)),
    frag = document.createDocumentFragment();
  let last = 0;
  for (const m of text.matchAll(/(^|[^A-Za-z0-9_-])@([A-Za-z0-9][A-Za-z0-9_-]{0,63})/g)) {
    if (!names.has(m[2])) continue;
    const start = m.index + m[1].length;
    frag.append(text.slice(last, start), el('span', 'mention', '@' + m[2]));
    last = start + 1 + m[2].length;
  }
  frag.append(text.slice(last));
  return frag;
}
function mailMessage(m) {
  const li = el('li', 'mail-message'),
    meta = el('div', 'mail-meta'),
    who = el('strong', 'mail-sender', m.sender_name || m.sender_id),
    when = el('time', 'now-age'),
    text = el('div', 'mail-body');
  stamp(when, m.received_at);
  when.title = new Date(m.received_at).toLocaleString();
  meta.append(who, when);
  text.append(mailBody(m.body));
  li.append(meta, text);
  return li;
}
async function fetchMail() {
  if (mail.busy || !mail.task) return;
  mail.busy = true;
  const epoch = mail.epoch,
    task = mail.task;
  mailMore.disabled = true;
  if (!mail.loaded) setText(mailStatus, 'Loading Task mail…');
  try {
    const r = await request('/v1/mail/read', { task_id: task, cursor: mail.cursor, limit: 50 });
    if (epoch !== mail.epoch) return;
    for (const m of r.data.messages)
      if (!mail.ids.has(m.id)) {
        mail.ids.add(m.id);
        mailList.append(mailMessage(m));
      }
    mail.cursor = r.data.cursor;
    mail.more = r.data.more;
    mail.loaded = mail.ids.size;
    setText(mailStatus, mail.loaded ? '' : 'No Task mail yet.');
  } catch {
    if (epoch === mail.epoch)
      setText(mailStatus, 'Task mail unavailable · retrying with the next refresh.');
  } finally {
    if (epoch === mail.epoch) {
      mail.busy = false;
      mailMore.disabled = false;
      mailMore.hidden = !mail.more;
      labelMore();
    }
  }
}
// "Load 13 more": the next page, from the Task's mail count, or "Load more" when the count is behind.
function labelMore() {
  const left = (taskByID.get(mail.task)?.mail_count || 0) - mail.loaded;
  setText(mailMore, left > 0 ? `Load ${Math.min(50, left)} more` : 'Load more');
}
// On a poll, an open thread fetches the messages after its cursor, so the scroll position stays.
function patchMail(t) {
  setText(mailToggle.lastChild, `Task mail (${t.mail_count || 0})`);
  if (mail.more) labelMore();
  if (mail.open && !mail.more && !mail.busy && (t.mail_count || 0) > mail.loaded) fetchMail();
}
mailToggle.onclick = () => {
  mail.open = !mail.open;
  mailThread.hidden = !mail.open;
  mailToggle.setAttribute('aria-expanded', String(mail.open));
  const t = model?.tasks.find((t) => t.id === mail.task);
  if (mail.open && !mail.loaded) {
    if (t && !t.mail_count) setText(mailStatus, 'No Task mail yet.');
    else fetchMail();
  }
};
mailMore.onclick = () => fetchMail();

export { mailSection, patchMail, resetMail };
