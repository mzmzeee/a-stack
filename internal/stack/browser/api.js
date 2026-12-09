// Access and polling: the view token, requests to the service, the snapshot model and the refresh loop.
import { $, setText, state } from './base.js';
import { markSeen } from './tasks.js';
import { loadDetail } from './detail.js';
import { notifyNew, render, updateSource } from './app.js';

let model = null,
  etag = '',
  instance = document.querySelector('meta[name="a-stack-instance"]').content,
  version = document.querySelector('meta[name="a-stack-version"]').content;
// The version and the asset files this page came with; after a restart the service may run others.
const pageVersion = version,
  pageAssets = document.querySelector('meta[name="a-stack-assets"]').content;
let timer,
  controller,
  failures = 0,
  busy = false,
  lastSuccess = 0,
  stale = false,
  answered = false;
const path = location.pathname.split('/');
const context = { workspace_id: path[2], session_id: path[3] };
const storageKey = 'a-stack-view:' + location.pathname;
let token = '',
  notice = '';
const linkUsed =
  'This link has expired or was already used. Run a-stack, or a-stack open, to open a new one.';
const accessEnded =
  'This view lost access: its view token expired, was revoked, or is not in a restored database. Run a-stack to open the view again.';
// A view link carries a one-time code in its fragment. The page trades it for a
// view token and keeps that in the tab's session storage, so a reload works.
async function readToken() {
  const code = location.hash.slice(1);
  history.replaceState(null, '', location.pathname);
  let saved = '';
  try {
    saved = sessionStorage.getItem(storageKey) || '';
  } catch {}
  if (!code) return saved;
  try {
    const response = await fetch('/v1/browser/redeem', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-A-Stack-Instance': instance },
      body: JSON.stringify({ ...context, code }),
      credentials: 'omit',
      cache: 'no-store',
      redirect: 'error'
    });
    if (!response.ok) throw new Error(response.status === 401 ? linkUsed : '');
    const fresh = (await response.json()).data.token;
    try {
      sessionStorage.setItem(storageKey, fresh);
    } catch {}
    return fresh;
  } catch (error) {
    if (!saved)
      notice =
        error.message ||
        'The local service did not answer. Run a-stack, or a-stack open, to open a new link.';
    return saved;
  }
}
// noAccess says on the page itself why the view cannot read.
function noAccess(text) {
  notice = text;
  if (!model) setText(document.querySelector('.workspace-title h1'), 'No access');
  setText(document.querySelector('.workspace-subtitle'), text);
  render();
}
// A new link in the same tab replaces the view token and clears an old notice.
async function connect() {
  clearTimeout(timer);
  controller?.abort();
  failures = 0;
  notice = '';
  etag = '';
  token = await readToken();
  if (token) {
    if (model) render();
    refresh();
  } else {
    stale = true;
    $('attention').disabled = true;
    noAccess(notice || 'Open this view with a-stack, or a-stack open.');
  }
}
window.addEventListener('hashchange', connect);
// The service sets X-A-Stack-Low-Disk on snapshot answers, 304 included.
let lowDisk = false;
async function request(endpoint, payload, headers = {}, signal) {
  const response = await fetch(endpoint, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: 'Bearer ' + token,
      'X-A-Stack-Instance': instance,
      ...headers
    },
    body: JSON.stringify({ ...context, ...payload }),
    credentials: 'omit',
    cache: 'no-store',
    redirect: 'error',
    signal
  });
  const low = response.headers.get('X-A-Stack-Low-Disk') === '1';
  if (response.status === 304) return { unchanged: true, etag: response.headers.get('ETag'), low };
  if (!response.ok) {
    const error = new Error('Request refused');
    error.status = response.status;
    try {
      const e = (await response.json()).error;
      error.code = e?.code;
      error.detail = e?.message || '';
    } catch {}
    throw error;
  }
  const result = await response.json();
  if (!result.data) throw new Error('Invalid read response');
  return { ...result, etag: response.headers.get('ETag'), low };
}
async function pages(kind, revision, task_id, signal) {
  const items = [];
  let after = '';
  do {
    const r = await request(
      '/v1/session/page',
      { kind, read_revision: revision, limit: 100, after, ...(task_id ? { task_id } : {}) },
      {},
      signal
    );
    if (r.data.read_revision !== revision) throw new Error('Read revision changed');
    items.push(...r.data.items);
    after = r.data.next || '';
  } while (after);
  return items;
}
async function refresh() {
  if (busy || !token) return;
  busy = true;
  controller = new AbortController();
  try {
    for (let attempt = 0; attempt < 3; attempt++) {
      try {
        const timedRefresh = model && Date.now() - Date.parse(model.snapshot.captured_at) >= 60000;
        const manifest = await request(
          '/v1/session/snapshot',
          { known_revision: timedRefresh ? 0 : model?.snapshot.session.read_revision || 0 },
          etag && !timedRefresh ? { 'If-None-Match': etag } : {},
          controller.signal
        );
        if (!manifest.unchanged && !manifest.data.unchanged) {
          const revision = manifest.data.session.read_revision;
          // Dependencies change only with graph_revision (a new Task or dependency), so the page keeps them otherwise.
          // It reads only their IDs; the progress fields in a kept edge may be old.
          const keep =
            model &&
            manifest.data.session.graph_revision === model.snapshot.session.graph_revision &&
            model.dependencies.length === manifest.data.counts.dependencies;
          const [tasks, agents, assignments, fresh] = await Promise.all(
            ['tasks', 'agents', 'assignments', ...(keep ? [] : ['dependencies'])].map((k) =>
              pages(k, revision, null, controller.signal)
            )
          );
          const dependencies = keep ? model.dependencies : fresh;
          for (const [key, items] of Object.entries({ tasks, agents, assignments, dependencies }))
            if (items.length !== manifest.data.counts[key])
              throw new Error('Incomplete collection');
          model = {
            snapshot: manifest.data,
            tasks: tasks.sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)),
            agents: agents.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0)),
            assignments,
            dependencies: keep
              ? dependencies
              : dependencies.sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0))
          };
          etag = manifest.etag || '';
          render();
          notifyNew();
        }
        lastSuccess = Date.now();
        stale = false;
        failures = 0;
        lowDisk = manifest.low;
        updateSource();
        if (state.selected && !document.hidden) loadDetail();
        break;
      } catch (error) {
        if (error.status === 409 && attempt < 2) {
          const shell = await fetch(location.pathname, {
            cache: 'no-store',
            credentials: 'omit',
            redirect: 'error',
            signal: controller.signal
          });
          if (shell.ok) {
            instance = shell.headers.get('X-A-Stack-Instance') || instance;
            version = shell.headers.get('X-A-Stack-Version') || version;
            updated(shell.headers.get('X-A-Stack-Assets') || pageAssets);
          }
          continue;
        }
        throw error;
      }
    }
  } catch (error) {
    if (error.name !== 'AbortError') {
      stale = true;
      failures++;
      answered = !(error instanceof TypeError) && error.status !== 401 && error.status !== 403;
      if (error.status === 401 || error.status === 403) {
        token = '';
        try {
          sessionStorage.removeItem(storageKey);
        } catch {}
        noAccess(accessEnded);
      } else if (model) updateSource();
      else {
        render();
        updateSource('Local service unavailable · retrying');
      }
    }
  } finally {
    busy = false;
    controller = null;
    schedule();
  }
}
// A hidden tab polls every 30 s, so its title, icon and notification still learn about Needs you; a 304 costs little.
// While the service does not answer at all, a visible tab tries every 4 s, so it soon learns that the service is
// back, or that this view lost access; an error answer backs off up to 30 s.
function schedule() {
  clearTimeout(timer);
  if (token)
    timer = setTimeout(
      refresh,
      document.hidden ? 30000 : Math.min(answered ? 30000 : 4000, 2000 * 2 ** Math.min(failures, 4))
    );
}
// After a restart, the service may run another version or other view files than this page: say so, with a Reload
// button. A reload keeps the view token, which is in the tab's session storage.
function updated(assets) {
  const same = version === pageVersion && assets === pageAssets;
  $('update-note').hidden = same;
  if (!same)
    setText(
      $('update-text'),
      `a-stack was updated${version !== pageVersion ? ' to ' + version : ''}. Reload to get the new view.`
    );
}
$('reload').onclick = () => location.reload();
document.addEventListener('visibilitychange', () => {
  document.documentElement.classList.toggle('tab-hidden', document.hidden);
  if (document.hidden) {
    markSeen();
    if (!busy) schedule();
  } else {
    clearTimeout(timer);
    render();
    refresh();
  }
});

export {
  answered,
  connect,
  context,
  failures,
  lastSuccess,
  lowDisk,
  model,
  notice,
  pages,
  refresh,
  request,
  stale,
  version
};
