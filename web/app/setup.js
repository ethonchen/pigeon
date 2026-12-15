'use strict';

// ---------- account setup ----------

function setupError(message) {
  const el = $('setup-error');
  el.hidden = false;
  el.textContent = message;
}

// Gmail rejects plain-password IMAP/SMTP logins; on failure show the exact
// app-password recipe instead of only the raw IMAP error.
function setupGmailError(raw) {
  const el = $('setup-error');
  const appPw = 'https://myaccount.google.com/apppasswords';
  const twofaUrl = 'https://myaccount.google.com/signinoptions/two-step-verification';
  const info = langInfo(state.lang);
  const docs = `https://mail-pigeon.pages.dev${info.docs ? '/' + info.docs : ''}/docs/providers/#gmail`;
  const twofa = `<a href="${twofaUrl}" target="_blank" rel="noopener">${esc(t('setup.gmail2faLink'))}</a>`;
  const link = `<a href="${appPw}" target="_blank" rel="noopener">${esc(t('setup.gmailLink'))}</a>`;
  const authish = /login|auth|credential|password/i.test(raw);
  const steps = authish
    ? `<ol><li>${t('setup.gmailFail2fa', { twofa })}</li>` +
      `<li>${t('setup.gmailFailAppPw', { link })}</li>` +
      `<li>${esc(t('setup.gmailFailUse'))}</li></ol>`
    : '';
  el.innerHTML = `<strong>${esc(t('setup.gmailFailTitle'))}</strong>${steps}` +
    `<p>${t('setup.gmailFailMore', { docs: `<a href="${docs}" target="_blank" rel="noopener">${esc(t('setup.gmailFailDocs'))}</a>` })}</p>` +
    `<p class="setup-error-detail">${esc(t('setup.gmailFailDetail', { error: raw }))}</p>`;
  el.hidden = false;
}

const OUTLOOK_DOCS_URL = 'https://support.microsoft.com/en-us/outlook/pop-imap-and-smtp-settings-for-outlook-com';

function outlookLinks() {
  return {
    docs: `<a href="${OUTLOOK_DOCS_URL}" target="_blank" rel="noopener">${esc(t('setup.outlookDocsLink'))}</a>`,
  };
}

// Microsoft turned off password sign-in for IMAP, POP and SMTP on Outlook.com
// and accepts only OAuth2, which Pigeon does not implement. Neither the account
// password nor an app password gets past LOGIN, so every Outlook.com address
// fails the same way and the only useful thing to say is why.
function setupOutlookError(raw) {
  const el = $('setup-error');
  const info = langInfo(state.lang);
  const docs = `https://mail-pigeon.pages.dev${info.docs ? '/' + info.docs : ''}/docs/providers/#outlook`;
  const links = outlookLinks();
  el.innerHTML = `<strong>${esc(t('setup.outlookFailTitle'))}</strong>` +
    `<p>${esc(t('setup.outlookFailBasic'))}</p>` +
    `<p>${esc(t('setup.outlookFailOauth'))}</p>` +
    `<p>${esc(t('setup.outlookFailUse'))}</p>` +
    `<p>${t('setup.outlookFailMore', { docs: `<a href="${docs}" target="_blank" rel="noopener">${esc(t('setup.outlookFailDocs'))}</a>` })}</p>` +
    `<p class="setup-error-detail">${esc(t('setup.gmailFailDetail', { error: raw }))}</p>`;
  el.hidden = false;
}

function clearSetupError() {
  $('setup-error').hidden = true;
}

function setDetectHint(html) {
  const el = $('setup-detect');
  el.hidden = false;
  el.innerHTML = html;
}

function showSetup({ first = false } = {}) {
  state.setupFirstRun = first;
  $('setup-overlay').hidden = false;
  $('setup-cancel').hidden = first;
  $('setup-esc-hint').hidden = first;
  clearSetupError();
  setTimeout(() => $('setup-email').focus(), 30);
}

function renderPwToggle() {
  const btn = $('btn-toggle-password');
  const visible = $('setup-password').type === 'text';
  btn.innerHTML = icon(visible ? 'eyeOff' : 'eye', 17);
  btn.title = t(visible ? 'setup.hidePassword' : 'setup.showPassword');
  btn.setAttribute('aria-label', btn.title);
  btn.setAttribute('aria-pressed', String(visible));
}

function hideSetup() {
  $('setup-overlay').hidden = true;
  $('setup-form').reset();
  renderProvider();
  $('setup-detect').hidden = true;
  $('setup-webmail').hidden = true;
  $('setup-advanced').open = false;
  state.detectedFor = '';
  state.webmailOpenedFor = '';
  state.webmailFor = '';
  $('setup-password').type = 'password';
  renderPwToggle();
  for (const id of ['setup-imap-host', 'setup-imap-port', 'setup-imap-sec', 'setup-smtp-host', 'setup-smtp-port', 'setup-smtp-sec']) {
    delete $(id).dataset.auto;
  }
}

function setAuto(id, value) {
  if (value === undefined || value === null || value === '') return;
  const el = $(id);
  if (!el.value.trim() || el.dataset.auto === '1') {
    el.value = value;
    el.dataset.auto = '1';
  }
}

function autofillServers(res) {
  setAuto('setup-imap-host', res.imap?.host);
  setAuto('setup-imap-port', res.imap?.port);
  setAuto('setup-imap-sec', res.imap?.security);
  setAuto('setup-smtp-host', res.smtp?.host);
  setAuto('setup-smtp-port', res.smtp?.port);
  setAuto('setup-smtp-sec', res.smtp?.security);
}

async function runDetect(email) {
  const seq = ++state.detectSeq;
  setDetectHint(`<span class="spinner"></span> ${esc(t('setup.detecting'))}`);
  try {
    const res = await api('/api/detect?email=' + encodeURIComponent(email));
    if (seq !== state.detectSeq) return null;
    state.detectedFor = email;
    autofillServers(res);
    let text = esc(t('setup.detected', { provider: res.provider || t('setup.providerFallback') }));
    if (res.source === 'guess') {
      text = esc(t('setup.guess', {
        provider: res.provider ? t('setup.providerParen', { provider: res.provider }) : '',
      }));
    }
    // Outlook's help URL is the same Microsoft settings page the hint below
    // already links with an accurate label; the generic "get an authorization
    // code" wording here would promise a code that no longer exists.
    if (res.helpUrl && !isOutlookDomain(emailDomain(email))) {
      text += ` · <a href="${esc(res.helpUrl)}" target="_blank" rel="noopener">${esc(t('setup.helpLink'))}</a>`;
    }
    setDetectHint(text);
    return res;
  } catch (err) {
    if (seq !== state.detectSeq || err.status === 401) return null;
    setDetectHint(esc(t('setup.detectFailed')));
    return null;
  }
}

const WEBMAIL = {
  '163.com': ['webmail.netease', 'https://mail.163.com/', 'webmail.hintNetease'],
  '126.com': ['webmail.netease', 'https://mail.126.com/', 'webmail.hintNetease'],
  'yeah.net': ['webmail.netease', 'https://mail.yeah.net/', 'webmail.hintNetease'],
  '188.com': ['webmail.netease', 'https://mail.188.com/', 'webmail.hintNetease'],
  'qq.com': ['webmail.qq', 'https://mail.qq.com/', 'webmail.hintQQ'],
  'vip.qq.com': ['webmail.qq', 'https://mail.qq.com/', 'webmail.hintQQ'],
  'foxmail.com': ['webmail.foxmail', 'https://mail.qq.com/', 'webmail.hintQQ'],
};

const GMAIL_DOMAINS = new Set(['gmail.com', 'googlemail.com']);
const CORP_DOMAINS = new Set(['corp.netease.com']);

// Consumer Outlook.com domains, including the regional ones (outlook.de,
// live.cn, hotmail.co.uk, ...). Work or school Microsoft 365 accounts on a
// custom domain are deliberately excluded: their IMAP switch is an admin
// setting, so the webmail recipe below would send the user somewhere wrong.
const OUTLOOK_PREFIXES = ['outlook.', 'hotmail.', 'live.', 'msn.'];

function isOutlookDomain(domain) {
  return OUTLOOK_PREFIXES.some((p) => domain.startsWith(p));
}

function emailDomain(email) {
  const at = email.lastIndexOf('@');
  return at < 0 ? '' : email.slice(at + 1).toLowerCase();
}

// NetEase and Tencent reject plain account passwords over standard IMAP;
// open their webmail once per dialog so users can enable IMAP and create an
// app-specific password. Gmail needs an app password too, but it is created
// in Google account settings, so only link there.
async function copyToClipboard(text) {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch { /* fall back to execCommand below */ }
  }
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  document.body.appendChild(ta);
  ta.select();
  let ok = false;
  try { ok = document.execCommand('copy'); } catch { /* ignore */ }
  ta.remove();
  return ok;
}

function maybeOpenWebmail(email) {
  const hint = $('setup-webmail');
  const domain = emailDomain(email);
  const info = WEBMAIL[domain];
  const outlook = isOutlookDomain(domain);
  if (!domain || (!GMAIL_DOMAINS.has(domain) && !CORP_DOMAINS.has(domain) && !outlook && !info)) {
    hint.hidden = true;
    state.webmailFor = '';
    return;
  }
  // Blurring the email field fires this again; re-rendering would swap the
  // copy button out mid-click.
  if (state.webmailFor === email) return;
  state.webmailFor = email;
  if (CORP_DOMAINS.has(domain)) {
    hint.textContent = t('setup.corpHint');
    hint.hidden = false;
    return;
  }
  // Outlook does not open its webmail automatically: the user needs to sign in
  // there anyway, and a tab that appears before they finish typing the address
  // is just a tab they have to close.
  if (outlook) {
    hint.innerHTML = t('setup.outlookHint', outlookLinks());
    hint.hidden = false;
    return;
  }
  if (GMAIL_DOMAINS.has(domain)) {
    const appPwUrl = 'https://myaccount.google.com/apppasswords';
    const twofa = `<a href="https://myaccount.google.com/signinoptions/two-step-verification" target="_blank" rel="noopener">${esc(t('setup.gmail2faLink'))}</a>`;
    const link = `<a href="${appPwUrl}" target="_blank" rel="noopener">${esc(t('setup.gmailLink'))}</a>`;
    hint.innerHTML = t('setup.gmailHint', { link, twofa }) +
      `<span class="copy-url-row"><a class="copy-url" href="${appPwUrl}" target="_blank" rel="noopener">${esc(appPwUrl)}</a>` +
      `<button type="button" class="copy-url-btn" aria-label="${esc(t('setup.copyLink'))}" title="${esc(t('setup.copyLink'))}">${icon('copy', 15)}</button></span>`;
    hint.hidden = false;
    hint.querySelector('.copy-url-btn').addEventListener('click', async (ev) => {
      const btn = ev.currentTarget;
      const ok = await copyToClipboard(appPwUrl);
      if (ok) {
        btn.classList.add('copied');
        btn.innerHTML = icon('check', 15);
        setTimeout(() => {
          btn.classList.remove('copied');
          btn.innerHTML = icon('copy', 15);
        }, 1500);
      }
      toast(t(ok ? 'setup.copied' : 'setup.copyFailed'), ok ? 'success' : 'error');
    });
    return;
  }
  const [nameKey, url, hintKey] = info;
  const link = `<a href="${esc(url)}" target="_blank" rel="noopener">${esc(t('webmail.link', { name: t(nameKey) }))}</a>`;
  let openedNow = false;
  if (state.webmailOpenedFor !== domain) {
    state.webmailOpenedFor = domain;
    const win = window.open(url, '_blank');
    openedNow = !!win;
    if (win) { try { win.opener = null; } catch { /* cross-origin */ } }
  }
  hint.innerHTML = (openedNow ? t('setup.webmailOpened', { link }) : t('setup.webmailNeeded', { link })) +
    esc(t(hintKey));
  hint.hidden = false;
}

function setupBusy(busy, label) {
  const btn = $('setup-submit');
  btn.disabled = busy;
  btn.innerHTML = busy ? `<span class="spinner" style="border-top-color:#fff"></span>${esc(label || t('setup.busy'))}` : esc(t('setup.submit'));
}

async function afterLogin(accountId) {
  hideSetup();
  state.accounts = await api('/api/accounts');
  await loadMailboxes();
  $('app').hidden = false;
  renderSidebar();
  await loadVersion();
  const list = state.mailboxes.get(accountId) || [];
  state.expandedAccounts.add(accountId);
  renderSidebar();
  const mb = list.find(isInbox) || list.find((m) => !isNoselect(m));
  if (mb) await selectMailbox(accountId, mb);
  else toast(t('toast.accountAdded'), 'success');
}

function renderProvider() {
  const mode = $('setup-provider').value;
  $('worker-fields').hidden = mode !== 'cloudflare';
  $('google-info').hidden = mode !== 'google';
  $('imap-login').hidden = $('setup-advanced').hidden = mode !== 'imap';
  $('setup-webmail').hidden = $('setup-detect').hidden = true;
  clearSetupError();
}

async function providerLogin(mode, email, callback) {
  setupBusy(true, t('setup.busyConnect'));
  let account;
  try {
    if (mode === 'google') {
      const result = await api('/api/google', { method: 'POST', body: { email, ...callback } });
      if (!callback) {
        sessionStorage.setItem('google-email', email);
        location.assign(result.url);
        return;
      }
      account = result;
    } else {
      const token = trimInput($('worker-token').value);
      if (!token) throw new Error('Address JWT required');
      account = await api('/api/accounts', { method: 'POST', body: {
        email, imapHost: trimInput($('worker-url').value), imapSecurity: 'cloudflare',
        password: token + '\n' + $('worker-site').value,
      } });
    }
    setupBusy(true, t('setup.busySync'));
    await api(`/api/accounts/${account.id}/sync`, { method: 'POST', body: {} });
  } catch (err) {
    if (account) {
      try { await api(`/api/accounts/${account.id}`, { method: 'DELETE' }); } catch { /* keep original error */ }
    }
    return setupError(err.message);
  } finally {
    setupBusy(false);
  }
  await afterLogin(account.id);
}

async function finishGoogleLogin() {
  const params = new URLSearchParams(location.search);
  const email = sessionStorage.getItem('google-email');
  if (!email || !params.has('state')) return;
  sessionStorage.removeItem('google-email');
  history.replaceState(null, '', '/');
  showSetup({ first: !state.accounts.length });
  $('setup-provider').value = 'google';
  $('setup-email').value = email;
  renderProvider();
  const code = params.get('code');
  if (!code) return setupError(params.get('error') || 'Google authorization cancelled');
  await providerLogin('google', email, { code, state: params.get('state') });
}

async function submitSetup(ev) {
  ev.preventDefault();
  clearSetupError();
  const email = trimInput($('setup-email').value);
  const password = trimInput($('setup-password').value);
  $('setup-email').value = email;
  $('setup-password').value = password;
  if (!email || !email.includes('@')) return setupError(t('setup.emailRequired'));
  const mode = $('setup-provider').value;
  if (mode !== 'imap') return providerLogin(mode, email);
  if (!password) return setupError(t('setup.passwordRequired'));

  let imapHost = trimInput($('setup-imap-host').value);
  let smtpHost = trimInput($('setup-smtp-host').value);
  // Auto-filled server settings are re-detected on every submit so stale
  // guesses from a previous attempt never get reused.
  const autoServers = $('setup-imap-host').dataset.auto === '1' && $('setup-smtp-host').dataset.auto === '1';
  if (!imapHost || !smtpHost || autoServers) {
    setupBusy(true, t('setup.busyDetect'));
    await runDetect(email);
    setupBusy(false);
    imapHost = trimInput($('setup-imap-host').value);
    smtpHost = trimInput($('setup-smtp-host').value);
    if (!imapHost || !smtpHost) {
      $('setup-advanced').open = true;
      return setupError(t('setup.detectFailedManual'));
    }
  }

  setupBusy(true, t('setup.busyConnect'));
  let account = null;
  try {
    account = await api('/api/accounts', {
      method: 'POST',
      body: {
        email,
        password,
        name: trimInput($('setup-name').value),
        username: trimInput($('setup-username').value),
        imapHost,
        imapPort: Number($('setup-imap-port').value) || 0,
        imapSecurity: $('setup-imap-sec').value,
        smtpHost,
        smtpPort: Number($('setup-smtp-port').value) || 0,
        smtpSecurity: $('setup-smtp-sec').value,
      },
    });
    setupBusy(true, t('setup.busySync'));
    await api(`/api/accounts/${account.id}/sync`, { method: 'POST', body: {} });
  } catch (err) {
    if (account) {
      try { await api(`/api/accounts/${account.id}`, { method: 'DELETE' }); } catch { /* ignore */ }
    }
    setupBusy(false);
    if (err.status === 401) return;
    if (GMAIL_DOMAINS.has(emailDomain(email))) return setupGmailError(err.message);
    if (isOutlookDomain(emailDomain(email))) return setupOutlookError(err.message);
    return setupError(t('setup.loginFailed', { error: err.message }));
  }
  setupBusy(false);
  toast(t('toast.loggedIn', { email }), 'success');
  try {
    await afterLogin(account.id);
  } catch (err) {
    if (err.status !== 401) toast(t('toast.listLoadFailed', { error: err.message }), 'error');
  }
}

// ---------- API token login ----------

function showAuth(message) {
  $('auth-overlay').hidden = false;
  const el = $('auth-error');
  if (message) {
    el.hidden = false;
    el.textContent = message;
  } else {
    el.hidden = true;
  }
  setTimeout(() => $('auth-token').focus(), 30);
}

// One-time upgrade path: swap a token saved by older versions for an
// HttpOnly session cookie, then scrub it from localStorage.
async function migrateStoredToken() {
  const token = localStorage.getItem('pigeon.token');
  if (!token) return;
  try {
    await fetch('/api/session', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'same-origin',
      body: JSON.stringify({ token }),
    });
    localStorage.removeItem('pigeon.token');
  } catch {
    // network error: keep the token and retry on the next load
  }
}

async function signOutBrowser() {
  try {
    await fetch('/api/session', { method: 'DELETE', credentials: 'same-origin' });
  } catch { /* reload regardless */ }
  window.location.reload();
}

async function submitAuth(ev) {
  ev.preventDefault();
  const token = trimInput($('auth-token').value);
  $('auth-token').value = token;
  if (!token) return;
  let res;
  try {
    res = await fetch('/api/session', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'same-origin',
      body: JSON.stringify({ token }),
    });
  } catch {
    showAuth(t('auth.connectFailed'));
    return;
  }
  if (!res.ok) {
    showAuth(res.status === 401 ? t('auth.invalidToken') : t('auth.connectFailed'));
    return;
  }
  try {
    await enterApp();
    await loadSettings();
    $('auth-overlay').hidden = true;
    $('auth-token').value = '';
  } catch (err) {
    showAuth(err.status === 401 ? t('auth.invalidToken') : (err.message || t('auth.connectFailed')));
  }
}

