---
title: Features
description: What makes Pigeon different — the highlights at a glance.
weight: 15
icon: fa-solid fa-star
menus:
  main:
    identifier: docs-features
    parent: docs
    weight: 15
    params:
      icon: fa-solid fa-star
---

Pigeon is a simple, beautiful, practical email client, with a REST API and
MCP for AI agents. Everything below ships in one binary.

## One binary, zero setup

- **Single static binary.** The web UI, REST API, MCP server and CLI live in
  one executable — no external database, no frontend build chain.
- **One command to run.** `pigeon serve` opens the web UI at
  `http://127.0.0.1:8787`; data lives in `~/.pigeon`.
- **One-line install.** An install script downloads the latest release for
  Linux amd64/arm64 — see [Quick Start](../quickstart/).

## Local-first

- **Mail stays close.** IMAP messages are cached in a local SQLite database,
  so cached mail can be browsed and searched offline.
- **No middleman.** Mail is fetched directly from your IMAP servers — no cloud
  relay and no telemetry.
- **Live sync.** Mailboxes auto-sync while the page is open; the interval is
  configurable from 30 seconds to 15 minutes, or off.
- **Full history.** The first sync pulls the most recent week; “Load more”
  then walks back day by day to older mail.

## Data that moves with you

- **One archive, any platform.** `pigeon backup` writes a single `.tar.gz` holding
  the database, the `secret.key` that decrypts your account passwords, and a
  manifest of SHA-256 checksums. The same archive restores on Linux, macOS and
  Windows — nothing is converted, because SQLite and the AES-256-GCM key are
  platform-independent and the archive stores bare file names, no drive letters.
- **Move a machine without re-syncing.** Restore on the new machine and you have
  every account, its app passwords, cached mail, attachments, settings and API
  tokens — no re-downloading mail and no re-entering app passwords.
- **Verified before it installs.** `pigeon restore` checks every file against the
  manifest and runs SQLite's `integrity_check` before writing anything, so a
  truncated transfer fails before it touches the data directory. It refuses to
  overwrite an existing instance rather than merge into it.
- **Separate program and data.** Mail lives in the data directory
  (`~/.pigeon`, or `%USERPROFILE%\.pigeon` on Windows), never in the binary, so
  updating or reinstalling Pigeon never touches it.
- **Safe while the server runs.** Backups use SQLite's `VACUUM INTO`, so they
  stay consistent while Pigeon keeps syncing — no downtime to take one.

See [Backup & Restore](../backup/) for the commands, including a
[Windows walkthrough](../backup/#windows) and cross-platform migration steps.

## Three ways to use it

| Interface | Best for |
| --- | --- |
| **Web UI** | Browsing and reading mail in the browser |
| **REST API** | Scripts and integrations — curl-friendly JSON |
| **MCP server** | Claude Code, Claude Desktop and other MCP clients (Streamable HTTP recommended, stdio available, 10 mail tools) |
| **CLI** | `pigeon digest` prints an unread summary, with JSON output |

## Web UI highlights

- **Works out of the box.** Sign in with just your email and password — the
  provider (Gmail, Outlook, QQ, 163 and more) is detected automatically.
- **Configurable sender grouping.** Turn on “Group messages by sender” in
  Settings to collapse the list into one row per sender; open a sender to see
  their messages in the reader pane and expand any of them in place. The
  switch is stored server-side and shared by every browser.
- **Cross-account search.** The search box above the message list searches
  every account's cached mail at once. Metadata (subject, sender, recipients)
  is matched by default for speed; an advanced panel adds sender, subject and
  date filters plus an opt-in body search. Results carry a per-account chip.
  Press `/` anywhere to jump to the search box.
- **Remote-image privacy.** Remote images are blocked by default; a banner
  offers one-click reveal, and a setting can auto-load them instead.
- **Attachments on demand.** Attachment names and sizes render under the
  message body; click one to download it. Files are cached locally during sync
  (up to 25 MB each, larger ones skipped), so message detail stays fast and
  downloads never re-fetch from the provider.
- **Account display names.** The Settings → Accounts tab sets a display name
  per account; it appears in the sidebar and as the sender name of outgoing
  mail.
- **Bilingual and themed.** English and Chinese UI, light and dark themes and
  a mobile-friendly layout.
- **Keyboard control.** Most actions work without the mouse: `w` opens a
  compose window, `/` focuses the search box and `v` opens the current
  message in a wide preview. ↑/↓ move through the
  message list (or sender groups when grouping is on) with the reader
  following; in grouped view → enters the open group's message list,
  expanding the first message when none is open, and ←
  returns to the group column, where ↑/↓ walk the messages and expand each
  one and Enter/Space toggles it. `Delete` removes the open message (or the
  checked ones in select mode), and `Esc` unwinds one layer at a time —
  dialogs and the move-to dropdown first, then select mode or search.
  `Esc` inside the search box leaves it, dropping an active search.
  Inside compose and reply: `Ctrl/⌘+Enter` sends, `Ctrl/⌘+S` saves a draft
  and `Esc` closes the window. See [Keyboard Shortcuts](../shortcuts/) for
  the full table.
- **Shared settings.** Language, sync interval, image policy and sender
  grouping are stored server-side and shared by every browser.

## Security

- Account passwords are encrypted with AES-256-GCM; API tokens are stored as
  SHA-256 hashes only.
- Loopback requests need no token; remote access requires a Bearer token.
- Message HTML renders in a sandboxed iframe with a strict CSP.

See [Security & Deployment](../security/) for the details.