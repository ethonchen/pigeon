'use strict';

// ---------- helpers ----------

const $ = (id) => document.getElementById(id);
const TRIM_INPUT_TYPES = new Set(['text', 'email', 'password', 'search', 'url', 'tel']);

const EDGE_WS_CHARS = String.fromCodePoint(0x200b, 0x200c, 0x200d, 0xfeff);
const EDGE_WS = new RegExp(`^[\\s${EDGE_WS_CHARS}]+|[\\s${EDGE_WS_CHARS}]+$`, 'g');
const trimInput = (s) => String(s ?? '').replace(EDGE_WS, '');
const ESCAPES = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ESCAPES[c]);
const LIST_LIMIT = 100;
const DEFAULT_REFRESH_MS = 60000;
const REFRESH_OPTIONS = [0, 30000, 60000, 120000, 300000, 900000];
const SERVER_SYNC_OPTIONS = [0, 300000, 900000, 1800000, 3600000];
const SYNC_INFO_MS = 30000;

// ---------- icons ----------

const ICON_PATHS = {
  mail: '<rect x="2" y="4" width="20" height="16" rx="2"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/>',
  inbox: '<polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>',
  send: '<path d="m22 2-7 20-4-9-9-4Z"/><path d="M22 2 11 13"/>',
  reply: '<polyline points="9 17 4 12 9 7"/><path d="M20 18v-2a4 4 0 0 0-4-4H4"/>',
  replyAll: '<polyline points="7 17 2 12 7 7"/><polyline points="12 17 7 12 12 7"/><path d="M22 18v-2a4 4 0 0 0-4-4H7"/>',
  forward: '<polyline points="15 17 20 12 15 7"/><path d="M4 18v-2a4 4 0 0 1 4-4h12"/>',
  archive: '<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>',
  undo: '<path d="M9 14 4 9l5-5"/><path d="M4 9h10.5a5.5 5.5 0 0 1 5.5 5.5a5.5 5.5 0 0 1-5.5 5.5H11"/>',
  file: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>',
  trash: '<path d="M3 6h18"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6"/><path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/>',
  alert: '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z"/><path d="M12 9v4"/><path d="M12 17h.01"/>',
  folder: '<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>',
  refresh: '<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>',
  chevron: '<path d="m6 9 6 6 6-6"/>',
  star: '<path d="M11.525 2.295a.53.53 0 0 1 .95 0l2.31 4.679a2.123 2.123 0 0 0 1.595 1.16l5.166.756a.53.53 0 0 1 .294.904l-3.736 3.638a2.123 2.123 0 0 0-.611 1.878l.882 5.14a.53.53 0 0 1-.771.56l-4.618-2.428a2.122 2.122 0 0 0-1.973 0L6.396 21.01a.53.53 0 0 1-.77-.56l.881-5.139a2.122 2.122 0 0 0-.611-1.879L2.16 9.795a.53.53 0 0 1 .294-.906l5.165-.755a2.122 2.122 0 0 0 1.597-1.16z"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/>',
  moon: '<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>',
  menu: '<line x1="4" x2="20" y1="6" y2="6"/><line x1="4" x2="20" y1="12" y2="12"/><line x1="4" x2="20" y1="18" y2="18"/>',
  back: '<path d="m15 18-6-6 6-6"/>',
  paperclip: '<path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/>',
  download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" x2="12" y1="15" y2="3"/>',
  shield: '<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/>',
  eye: '<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>',
  eyeOff: '<path d="M10.733 5.076a10.744 10.744 0 0 1 11.205 6.575 1 1 0 0 1 0 .696 10.747 10.747 0 0 1-1.444 2.49"/><path d="M14.084 14.158a3 3 0 0 1-4.242-4.242"/><path d="M17.479 17.499a10.75 10.75 0 0 1-15.417-5.151 1 1 0 0 1 0-.696 10.75 10.75 0 0 1 4.446-5.143"/><path d="m2 2 20 20"/>',
  copy: '<rect x="8" y="8" width="14" height="14" rx="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>',
  check: '<path d="M20 6 9 17l-5-5"/>',
  select: '<polyline points="9 11 12 14 22 4"/><path d="M21 12v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11"/>',
  plus: '<path d="M5 12h14"/><path d="M12 5v14"/>',
  pen: '<path d="M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.375 2.625a1 1 0 0 1 3 3l-9.013 9.014a2 2 0 0 1-.853.505l-2.873.84a.5.5 0 0 1-.62-.62l.84-2.873a2 2 0 0 1 .506-.852z"/>',
  lock: '<rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
  x: '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
  maximize: '<path d="M8 3H5a2 2 0 0 0-2 2v3"/><path d="M21 8V5a2 2 0 0 0-2-2h-3"/><path d="M3 16v3a2 2 0 0 0 2 2h3"/><path d="M16 21h3a2 2 0 0 0 2-2v-3"/>',
  minimize: '<path d="M8 3v3a2 2 0 0 1-2 2H3"/><path d="M21 8h-3a2 2 0 0 1-2-2V3"/><path d="M3 16h3a2 2 0 0 1 2 2v3"/><path d="M16 21v-3a2 2 0 0 1 2-2h3"/>',
  strikethrough: '<path d="M16 4H9a3 3 0 0 0-2.83 4"/><path d="M14 12a4 4 0 0 1 0 8H6"/><line x1="4" x2="20" y1="12" y2="12"/>',
  heading1: '<path d="M4 12h8"/><path d="M4 18V6"/><path d="M12 18V6"/><path d="m17 12 3-2v8"/>',
  heading2: '<path d="M4 12h8"/><path d="M4 18V6"/><path d="M12 18V6"/><path d="M21 18h-4c0-4 4-3 4-6 0-1.5-2-2.5-4-1"/>',
  heading3: '<path d="M4 12h8"/><path d="M4 18V6"/><path d="M12 18V6"/><path d="M17.5 10.5c1.7-1 3.5 0 3.5 1.5a2 2 0 0 1-2 2"/><path d="M17 17.5c2 1.5 4 .3 4-1.5a2 2 0 0 0-2-2"/>',
  quote: '<path d="M16 3a2 2 0 0 0-2 2v6a2 2 0 0 0 2 2 1 1 0 0 1 1 1v1a2 2 0 0 1-2 2 1 1 0 0 0-1 1v2a1 1 0 0 0 1 1 6 6 0 0 0 6-6V5a2 2 0 0 0-2-2z"/><path d="M5 3a2 2 0 0 0-2 2v6a2 2 0 0 0 2 2 1 1 0 0 1 1 1v1a2 2 0 0 1-2 2 1 1 0 0 0-1 1v2a1 1 0 0 0 1 1 6 6 0 0 0 6-6V5a2 2 0 0 0-2-2z"/>',
  code: '<path d="m16 18 6-6-6-6"/><path d="m8 6-6 6 6 6"/>',
  alignLeft: '<path d="M21 5H3"/><path d="M15 12H3"/><path d="M17 19H3"/>',
  alignCenter: '<path d="M21 5H3"/><path d="M17 12H7"/><path d="M19 19H5"/>',
  alignRight: '<path d="M21 5H3"/><path d="M21 12H9"/><path d="M21 19H7"/>',
  indentIncrease: '<path d="M21 5H11"/><path d="M21 12H11"/><path d="M21 19H11"/><path d="m3 8 4 4-4 4"/>',
  indentDecrease: '<path d="M21 5H11"/><path d="M21 12H11"/><path d="M21 19H11"/><path d="m7 8-4 4 4 4"/>',
  minus: '<path d="M5 12h14"/>',
  superscript: '<path d="m4 19 8-8"/><path d="m12 19-8-8"/><path d="M20 12h-4c0-1.5.442-2 1.5-2.5S20 8.334 20 7.002c0-.472-.17-.93-.484-1.29a2.105 2.105 0 0 0-2.617-.436c-.42.239-.738.614-.899 1.06"/>',
  subscript: '<path d="m4 5 8 8"/><path d="m12 5-8 8"/><path d="M20 19h-4c0-1.5.44-2 1.5-2.5S20 15.33 20 14c0-.47-.17-.93-.48-1.29a2.11 2.11 0 0 0-2.62-.44c-.42.24-.74.62-.9 1.07"/>',
  link2: '<path d="M9 17H7A5 5 0 0 1 7 7h2"/><path d="M15 7h2a5 5 0 1 1 0 10h-2"/><line x1="8" x2="16" y1="12" y2="12"/>',
  eraser: '<path d="M21 21H8a2 2 0 0 1-1.42-.587l-3.994-3.999a2 2 0 0 1 0-2.828l10-10a2 2 0 0 1 2.829 0l5.999 6a2 2 0 0 1 0 2.828L12.834 21"/><path d="m5.082 11.09 8.828 8.828"/>',
};

function icon(name, size = 18, filled = false) {
  const paths = ICON_PATHS[name] || ICON_PATHS.mail;
  const fill = filled ? 'currentColor' : 'none';
  return `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="${fill}" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${paths}</svg>`;
}

// ---------- formatting ----------

const FOLDER_ATTR_KEYS = {
  '\\sent': 'folder.sent',
  '\\drafts': 'folder.drafts',
  '\\trash': 'folder.trash',
  '\\junk': 'folder.junk',
  '\\archive': 'folder.archive',
  '\\all': 'folder.all',
  '\\flagged': 'folder.starred',
  '\\important': 'folder.important',
};

const FOLDER_NAME_KEYS = {
  'inbox': 'folder.inbox',
  '收件箱': 'folder.inbox',
  'sent': 'folder.sent',
  'sent items': 'folder.sent',
  'sent messages': 'folder.sent',
  'sent mail': 'folder.sent',
  '已发送': 'folder.sent',
  '已发送邮件': 'folder.sent',
  'drafts': 'folder.drafts',
  'draft': 'folder.drafts',
  '草稿箱': 'folder.drafts',
  '草稿': 'folder.drafts',
  'trash': 'folder.trash',
  'deleted': 'folder.trash',
  'deleted items': 'folder.trash',
  'deleted messages': 'folder.trash',
  'bin': 'folder.trash',
  '已删除': 'folder.trash',
  '已删除邮件': 'folder.trash',
  '垃圾桶': 'folder.trash',
  'junk': 'folder.junk',
  'junk email': 'folder.junk',
  'junk mail': 'folder.junk',
  'bulk mail': 'folder.junk',
  'spam': 'folder.junk',
  '垃圾邮件': 'folder.junk',
  '垃圾箱': 'folder.junk',
  'archive': 'folder.archive',
  'archives': 'folder.archive',
  '归档': 'folder.archive',
  'all mail': 'folder.all',
  'all': 'folder.all',
  '所有邮件': 'folder.all',
  'starred': 'folder.starred',
  'flagged': 'folder.starred',
  '星标': 'folder.starred',
  '星标邮件': 'folder.starred',
  'important': 'folder.important',
  '重要': 'folder.important',
  '重要邮件': 'folder.important',
  '[gmail]/sent mail': 'folder.sent',
  '[gmail]/drafts': 'folder.drafts',
  '[gmail]/spam': 'folder.junk',
  '[gmail]/trash': 'folder.trash',
  '[gmail]/all mail': 'folder.all',
  '[gmail]/starred': 'folder.starred',
  '[gmail]/important': 'folder.important',
  '广告邮件': 'folder.ads',
  '推广邮件': 'folder.promotions',
  '订阅邮件': 'folder.subscriptions',
  '病毒邮件': 'folder.virus',
  '病毒文件夹': 'folder.virusFolder',
  // Taiwan and Hong Kong servers answer in Traditional Chinese, which shares no
  // characters with the Simplified names above for most folders.
  '收件匣': 'folder.inbox',
  '寄件備份': 'folder.sent',
  '寄件匣': 'folder.sent',
  '已寄郵件': 'folder.sent',
  '草稿匣': 'folder.drafts',
  '刪除的郵件': 'folder.trash',
  '垃圾郵件': 'folder.junk',
  '封存': 'folder.archive',
  '所有郵件': 'folder.all',
  '全部郵件': 'folder.all',
  '星號郵件': 'folder.starred',
  '重要郵件': 'folder.important',
  '廣告郵件': 'folder.ads',
  '促銷郵件': 'folder.promotions',
  '訂閱郵件': 'folder.subscriptions',
  '病毒郵件': 'folder.virus',
  '病毒資料夾': 'folder.virusFolder',
};

function folderKey(mb) {
  for (const a of (mb.attrs || []).map((x) => x.toLowerCase())) {
    if (FOLDER_ATTR_KEYS[a]) return FOLDER_ATTR_KEYS[a];
  }
  if (isInbox(mb)) return 'folder.inbox';
  return FOLDER_NAME_KEYS[(mb.name || mb.path || '').trim().toLowerCase()] || '';
}

// Display-only localization: server paths stay untouched for API calls.
function mailboxLabel(mb) {
  const key = folderKey(mb);
  return key ? t(key) : (mb.name || mb.path || '');
}

function fmtSize(n) {
  if (!n) return '0 B';
  if (n > 1048576) return (n / 1048576).toFixed(1) + ' MB';
  if (n > 1024) return Math.round(n / 1024) + ' KB';
  return n + ' B';
}

// Cached per locale: Intl.DateTimeFormat construction is expensive and the
// list re-renders every row on every scroll.
const MONTH_DAY_CACHE = new Map();

function fmtMonthDay(d) {
  const locale = langInfo(state.lang).locale;
  let fmt = MONTH_DAY_CACHE.get(locale);
  if (!fmt) {
    fmt = new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric' });
    MONTH_DAY_CACHE.set(locale, fmt);
  }
  return fmt.format(d);
}

function fmtDate(ts) {
  const d = new Date(ts * 1000);
  const now = new Date();
  // Today's mail shows a bare clock time and older years a bare YYYY/M/D:
  // both stay numeric because a locale-formatted "5/7" is ambiguous between
  // month-first and day-first readers.
  if (d.toDateString() === now.toDateString()) {
    return String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0');
  }
  if (d.getFullYear() === now.getFullYear()) return fmtMonthDay(d);
  return `${d.getFullYear()}/${d.getMonth() + 1}/${d.getDate()}`;
}

function fmtFull(ts) {
  const d = new Date(ts * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

// Avatar letter for a display name. charAt(0) would take half of a combining
// sequence, so take a whole grapheme cluster. toUpperCase() is already a no-op
// for scripts without case (Hangul, Devanagari, CJK, emoji).
const SEGMENTER = typeof Intl !== 'undefined' && Intl.Segmenter
  ? new Intl.Segmenter(undefined, { granularity: 'grapheme' })
  : null;

function initialOf(name) {
  const s = String(name ?? '').trim();
  if (!s) return '?';
  return (SEGMENTER ? [...SEGMENTER.segment(s)][0].segment : s[0]).toUpperCase();
}

function fmtAgo(ts) {
  if (!ts) return t('time.never');
  const diff = Math.max(0, Math.floor(Date.now() / 1000 - ts));
  if (diff < 60) return t('time.justNow');
  if (diff < 3600) return t('time.minutesAgo', { n: Math.floor(diff / 60) });
  if (diff < 86400) return t('time.hoursAgo', { n: Math.floor(diff / 3600) });
  return t('time.daysAgo', { n: Math.floor(diff / 86400) });
}

// ---------- API client ----------

class ApiError extends Error {
  constructor(status, message, code) {
    super(message);
    this.status = status;
    this.code = code || '';
  }
}

async function api(path, { method = 'GET', body } = {}) {
  const headers = {};
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  let res;
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: 'same-origin',
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, t('error.network'));
  }
  if (res.status === 204) return null;
  const text = await res.text();
  let data = null;
  if (text) {
    try { data = JSON.parse(text); } catch { /* non-JSON body */ }
  }
  if (!res.ok) {
    if (res.status === 401) showAuth(t('error.authRequired'));
    throw new ApiError(res.status, (data && data.error) || `HTTP ${res.status}`, data && data.code);
  }
  return data;
}

// ---------- state ----------

function storedRefreshMs() {
  const raw = localStorage.getItem('pigeon.refresh');
  const n = raw === null ? NaN : Number(raw);
  return REFRESH_OPTIONS.includes(n) ? n : DEFAULT_REFRESH_MS;
}

const state = {
  // Validated against LANGS in boot(), once i18n.js has loaded.
  lang: localStorage.getItem('pigeon.lang') || 'en',
  refreshMs: storedRefreshMs(),
  accounts: [],
  mailboxes: new Map(), // accountId -> Mailbox[]
  expandedAccounts: new Set(),
  sel: null,            // {accountId, mailbox}, the unified sentinel {unified: true, accountId: 0, mailbox: null},
                        // or the starred sentinel {starred: true, accountId: 0, mailbox: null}
  unifiedInbox: false,
  messages: [],
  listSeq: 0,
  listFetched: 0,       // rows requested from the server for the current list (paging offset)
  loading: false,
  lastPageFull: false,  // the last fetched page was a full LIST_LIMIT page
  fetchingOlder: false, // a fetch-older backfill request is in flight
  olderState: new Map(), // mailboxId -> true/false: older mail known to exist or exhausted
  syncingAccounts: new Set(),
  current: null,
  currentGroup: null,   // sender-group key shown in the reader pane
  openMsgId: null,      // message expanded inside the group view
  openMsg: null,        // fully loaded message backing the expanded row
  groupBySender: false,
  serverSyncMs: 0,      // server-side background sync interval, 0 = off
  notifyNewMail: false, // browser notifications for newly synced mail
  threadView: false,
  threads: [],          // conversation rows of the current mailbox in thread view
  threadsFetched: 0,    // thread rows requested from the server (paging offset)
  currentThread: null,  // thread object currently shown in the reader pane
  threadMsgs: [],       // fully loaded messages of the open thread, oldest first
  threadLoading: false,
  search: { active: false, q: '', from: '', subject: '', since: '', until: '', body: false },
  readerSeq: 0,
  allowImages: false,
  autoLoadImages: false,
  setupFirstRun: false,
  detectSeq: 0,
  detectedFor: '',
  webmailOpenedFor: '',
  webmailFor: '',
  loopback: false, // served to the machine running Pigeon; controls lock settings
  // Outbound proxy used for IMAP, SMTP and provider detection. The password is
  // deliberately absent: it is write-only and never held in state.
  proxyEnabled: false,
  proxyType: 'socks5',
  proxyHost: '',
  proxyPort: 1080,
  proxyUsername: '',
  proxyPasswordSet: false,
  version: '',       // running app version, eg "0.2.0-dirty-20261208-1030"
  latestVersion: '', // newer release reported by /api/update, '' = none
  updateUrl: '',
  selectMode: false,
  selected: new Set(), // message ids checked in select mode
  bulkRunning: false,
  groupSelectMode: false, // selection inside the group view (reader pane)
};

// ---------- theme & toast ----------

function applyTheme(theme) {
  document.documentElement.dataset.theme = theme;
  localStorage.setItem('pigeon.theme', theme);
  $('btn-theme').innerHTML = icon(theme === 'dark' ? 'sun' : 'moon');
  if (state.current && state.current.subject !== undefined) renderReader(state.current);
  else if (state.currentGroup) renderGroupView();
  else if (state.currentThread) renderThreadView();
}

function initTheme() {
  const saved = localStorage.getItem('pigeon.theme');
  const theme = saved || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light');
  document.documentElement.dataset.theme = theme;
  $('btn-theme').innerHTML = icon(theme === 'dark' ? 'sun' : 'moon');
}

function toast(message, type = '') {
  const el = document.createElement('div');
  el.className = 'toast' + (type ? ' ' + type : '');
  el.textContent = message;
  $('toast-root').appendChild(el);
  setTimeout(() => el.remove(), 3500);
}

// ---------- i18n application ----------

// Options come from LANGS so the picker stays in sync with the registry, minus
// any language that has no translation file yet. Labels are native names and
// must not be translated — a Japanese user has to find 日本語 while the UI is
// in Japanese.
function renderLangOptions() {
  const sel = $('settings-lang');
  if (!sel || sel.options.length === LANGS_READY.length) return;
  sel.innerHTML = LANGS.filter((l) => LANGS_READY.includes(l.code))
    .map((l) => `<option value="${esc(l.code)}">${esc(l.label)}</option>`).join('');
}

function applyLang() {
  const info = langInfo(state.lang);
  document.documentElement.lang = info.locale;
  document.documentElement.dir = info.rtl ? 'rtl' : 'ltr';
  for (const el of document.querySelectorAll('[data-i18n]')) el.textContent = t(el.dataset.i18n);
  for (const el of document.querySelectorAll('[data-i18n-html]')) el.innerHTML = t(el.dataset.i18nHtml);
  for (const el of document.querySelectorAll('[data-i18n-ph]')) el.placeholder = t(el.dataset.i18nPh);
  for (const el of document.querySelectorAll('[data-i18n-title]')) el.title = t(el.dataset.i18nTitle);
  for (const el of document.querySelectorAll('[data-i18n-aria]')) el.setAttribute('aria-label', t(el.dataset.i18nAria));
  renderLangOptions();
  $('settings-lang').value = state.lang;
  $('settings-refresh').value = String(state.refreshMs);
  renderPwToggle();
  renderSettingsPwToggle();
  renderProxyPwToggle();
  for (const id of ['btn-compose', 'btn-compose-mobile']) {
    const btn = $(id);
    if (btn) btn.title = `${t('sidebar.compose')} (w)`;
  }
  if (!$('setup-submit').disabled) $('setup-submit').textContent = t('setup.submit');
  renderSidebar();
  renderVersionInfo();
  updateSyncTooltip();
  updateMailboxSub();
  updateAccountSyncInfo();
  // These panes are rendered from state and carry no data-i18n attributes, so
  // the loop above leaves them in the previous language. renderSettingsPassword
  // is deliberately absent: it clears a password that is still being typed.
  if (!$('settings-overlay').hidden) {
    renderSettingsAccounts();
    renderSettingsLock();
    renderSettingsRemove();
  }
  if (state.sel && !state.loading) renderMessages();
  if (state.current && state.current.subject !== undefined) renderReader(state.current);
  else if (state.currentGroup) renderGroupView();
  else if (state.currentThread) renderThreadView();
}

