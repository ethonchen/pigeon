'use strict';

// ---------- boot ----------

async function boot() {
  initTheme();
  if (!isSupportedLang(state.lang)) state.lang = 'en';
  await loadLang(state.lang);
  applyLang();
  bindStatic();
  await migrateStoredToken();
  startAutoRefresh();
  try {
    await loadSettings();
    await enterApp();
    await finishGoogleLogin();
  } catch (err) {
    if (err.status === 401) showAuth('');
    else toast(err.message || t('list.failed'), 'error');
  }
}

async function enterApp() {
  const [accounts, meta] = await Promise.all([api('/api/accounts'), api('/api/meta')]);
  state.accounts = accounts;
  state.loopback = meta.loopback === true;
  if (!state.accounts.length) {
    $('app').hidden = true;
    showSetup({ first: true });
    return;
  }
  await loadMailboxes();
  $('app').hidden = false;
  renderSidebar();
  state.version = meta.version || '';
  renderVersionInfo();
  checkForUpdate();
  if (state.unifiedInbox && inboxEntries().length) {
    await selectUnified();
    return;
  }
  const target = findInbox();
  if (target) await selectMailbox(target.accountId, target.mailbox);
}

// afterLogin reveals the app straight from the first-run wizard, so it never
// goes through enterApp and has to fetch the version itself.
async function loadVersion() {
  const meta = await api('/api/meta');
  state.version = meta.version || '';
  renderVersionInfo();
  checkForUpdate();
}

function coreVersion(v) {
  const m = /^v?(\d+\.\d+\.\d+)/i.exec(String(v || ''));
  return m ? m[1] : String(v || '');
}

function renderVersionInfo() {
  if (!state.version) return;
  $('version-current').textContent = 'v' + coreVersion(state.version);
  $('side-version').title = state.version;
  $('side-version').hidden = false;
  const link = $('version-update');
  link.hidden = !state.latestVersion;
  if (state.latestVersion) {
    link.textContent = t('sidebar.updateAvailable', { version: 'v' + coreVersion(state.latestVersion) });
    if (state.updateUrl) link.href = state.updateUrl;
  }
}

// The server answers from its cache and checks GitHub in the background, so
// poll a few times instead of waiting on the network here.
async function checkForUpdate() {
  for (let attempt = 0; attempt < 5; attempt++) {
    let info;
    try {
      info = await api('/api/update');
    } catch {
      return;
    }
    if (info.latest && info.updateAvailable) {
      state.latestVersion = info.latest;
      state.updateUrl = info.url || '';
      renderVersionInfo();
      return;
    }
    if (!info.checking) return;
    await new Promise((resolve) => setTimeout(resolve, 2000));
  }
}

async function loadMailboxes() {
  await Promise.all(state.accounts.map(async (acc) => {
    try {
      state.mailboxes.set(acc.id, await api(`/api/accounts/${acc.id}/mailboxes`));
    } catch (err) {
      state.mailboxes.set(acc.id, []);
      if (err.status === 401) throw err;
    }
  }));
}

function isNoselect(mb) {
  return (mb.attrs || []).some((a) => a.toLowerCase() === '\\noselect');
}

function isInbox(mb) {
  const attrs = (mb.attrs || []).map((a) => a.toLowerCase());
  return attrs.includes('\\inbox') || (mb.path || '').toLowerCase() === 'inbox' || (mb.name || '').toLowerCase() === 'inbox';
}

function findInbox() {
  for (const acc of state.accounts) {
    const list = state.mailboxes.get(acc.id) || [];
    const mb = list.find(isInbox);
    if (mb) return { accountId: acc.id, mailbox: mb };
  }
  for (const acc of state.accounts) {
    const mb = (state.mailboxes.get(acc.id) || []).find((m) => !isNoselect(m));
    if (mb) return { accountId: acc.id, mailbox: mb };
  }
  return null;
}

function isUnifiedSel() {
  return !!(state.sel && state.sel.unified);
}

function isStarredSel() {
  return !!(state.sel && state.sel.starred);
}

function isCrossAccountView() {
  return isUnifiedSel() || isStarredSel() || isSearching();
}

// Title for the message list header; safe for sentinels whose mailbox is null.
function listTitle() {
  if (isUnifiedSel()) return t('folder.allInboxes');
  if (isStarredSel()) return t('folder.starred');
  return state.sel ? mailboxLabel(state.sel.mailbox) : t('list.defaultTitle');
}

function isSearching() {
  return state.search.active;
}

// Thread view only reshapes plain single-mailbox lists; the cross-account
// views (unified, starred) and search results stay flat.
function isThreadView() {
  return state.threadView && !isSearching() && !isUnifiedSel() && !isStarredSel()
    && !!state.sel && !!state.sel.mailbox;
}

function inboxEntries() {
  const out = [];
  for (const acc of state.accounts) {
    const mb = (state.mailboxes.get(acc.id) || []).find(isInbox);
    if (mb) out.push({ accountId: acc.id, mailbox: mb });
  }
  return out;
}

function inboxTotals() {
  let total = 0;
  let unread = 0;
  for (const { mailbox } of inboxEntries()) {
    total += mailbox.total || 0;
    unread += mailbox.unread || 0;
  }
  return { total, unread };
}


function accountFor(accountId) {
  return state.accounts.find((a) => a.id === accountId) || null;
}

