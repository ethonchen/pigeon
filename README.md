# Pigeon

English | [简体中文](README.zh.md)

**A modern, local-first email client in a single binary** — mail aggregation, a beautiful web UI, and MCP for AI agents.

## Highlights

- **Mail aggregation** — group messages by sender, thread conversations, and merge every account into one unified inbox.
- **AI agents welcome** — 10 MCP mail tools plus a curl-friendly REST API; agents can list, search, read and send your mail.
- **Modern and keyboard-first** — a clean contemporary UI with dark mode and English/Chinese. Press `w` to compose, `/` to search, `v` for a wide preview, arrow keys to navigate.
- **Every provider** — Gmail, Outlook, Yahoo, iCloud, QQ, 163, 126, Foxmail and thousands more, plus any custom domain. Settings are detected automatically from the Thunderbird ISPDB, MX records and hostname probing.
- **One-click everything** — `pigeon serve` starts the whole stack; `pigeon backup` packs the database and key into a single archive.
- **Local, cross-platform, remote-ready** — all mail lives in local SQLite; one static binary runs on Linux, macOS and Windows. Serve it on a home server and use it from any browser, API client or MCP agent.

## Quick start

```bash
curl -fsSL https://raw.githubusercontent.com/mars-base/pigeon/main/scripts/install.sh | bash
pigeon serve      # then open http://127.0.0.1:8787
```

```powershell
irm https://raw.githubusercontent.com/mars-base/pigeon/main/scripts/install.ps1 | iex
```

Sign in with your email address and password — Gmail needs an app password, QQ / 163 an authorization code. The bash one-liner covers Linux and macOS; the PowerShell one installs per-user on Windows and leaves a **Pigeon-Mail** icon on the Desktop — double-click it and Pigeon starts and opens your browser, with no console window to keep open.

Run the same line again to update — it replaces the binary and leaves your mail and settings alone. Pin a version with `--version v0.3.0` / `-Version v0.3.0` to stay put or roll back.

To keep Pigeon running after the terminal closes (Linux and macOS):

```bash
nohup pigeon serve >/dev/null 2>&1 &
```

Logs land in `~/.pigeon/logs/`, so redirecting the output loses nothing. Stop it with `pkill -x pigeon`.

## Documentation

**Full documentation: https://mail-pigeon.pages.dev/docs/** (Chinese: https://mail-pigeon.pages.dev/zh/docs/)

The docs cover the REST API, MCP, CLI, remote access, security and everything else. Source in `site/`.

## MCP

`pigeon serve` also exposes MCP at `http://127.0.0.1:8787/mcp` (Streamable HTTP; remote clients send a Bearer token):

```json
{
  "mcpServers": {
    "pigeon": {
      "type": "http",
      "url": "http://127.0.0.1:8787/mcp",
      "headers": { "Authorization": "Bearer pigeon_xxx" }
    }
  }
}
```

10 mail tools ship built in — `mail_list_messages`, `mail_search_messages`, `mail_send_email` and more.

## CLI

```bash
pigeon serve                    # web UI + REST + MCP
pigeon digest --unread          # unread summary
pigeon token create --name ci   # create an API token
pigeon backup                   # database + secret key to tar.gz
```

See the docs for the rest.

## License

[Apache-2.0](LICENSE)