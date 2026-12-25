# Red Tea Image Hub Toolbox (img-hub)

[简体中文](README.md) | English

A self-hosted image hub and repository manager built with Go / Gin and an embedded `ginmcp` server. It uses GitHub repositories as storage and jsDelivr as CDN, and exposes both a Web workbench and an MCP endpoint. No `GITHUB_TOKEN` is required at startup: GitHub accounts, tokens, and repositories are registered per system account in the Web UI.

## Features

- **Multiple GitHub accounts and repositories**: Register multiple PATs and repositories, isolated per system account. Tree navigation on the left lets you switch repositories, create/delete directories, delete files and directories, and browse with pagination.
- **Ready out of the box**: Starts without `GITHUB_TOKEN`. Default administrator is `admin` / `imghub.redtea.top`; sign in at `/app`, then add your PAT and repository URL.
- **Any file format, with processing**: Upload any file type. Configure automatic format conversion, WebP thumbnails for images, and first-frame thumbnails for videos (requires `ffmpeg` on `PATH`). Upload and conversion history is stored locally.
- **CDN and cache control**: jsDelivr by default, with a configurable CDN base URL. Commit-pinned URLs reduce stale content when replacing files with the same name.
- **Proxy support**: Global fallback proxy, per-account proxy, and per-request proxy override (`http`, `https`, `socks5`, `socks5h`).
- **Web workbench**: URL-driven state, list/grid views, upload progress, in-place delete confirmation, dedicated history pages (uploads / conversions / activity), Chinese & English UI, and light/dark theme persisted in a cookie.
- **System accounts and email flow**: Administrators can enable email registration and verification-code login and configure an oqumail-compatible mail API. A verification code automatically registers the account with a single email, and first-time users must set a password. Password login accepts either username or email; system accounts support keyword search.
- **MCP server**: Streamable HTTP `/mcp` (protocol `2025-03-26`) with Bearer Token mapped to a system account, exposing 8 core tools for clients such as Cursor, Claude Desktop, and Cline.
- **SEO and first-party analytics**: Serves `robots.txt`, `sitemap.xml`, canonical / Open Graph / Twitter Card tags, and JSON-LD. Anonymous first-party analytics (no IP, email, filename, or token collection) powers the admin `/app/analytics` dashboard with PV/UV, attribution sources, language split, and a conversion funnel.

## Quick Start

Requirements: Go 1.23+; install `ffmpeg` and add it to `PATH` if you want video first-frame thumbnails.

```bash
git clone <your-repo-url> img-hub
cd img-hub
cp .env.example .env      # optional; all settings have defaults
CGO_ENABLED=0 go run ./cmd/img-hub
```

Then open:

- Home (public): <http://127.0.0.1:8080/>
- Workbench (login required): <http://127.0.0.1:8080/app>
- Health check: <http://127.0.0.1:8080/healthz>
- MCP endpoint: <http://127.0.0.1:8080/mcp>

Sign in with the default administrator `admin` / `imghub.redtea.top` and change the password after your first login.

### First-Time Setup

1. Open `/app/upload` and click **+ Account** on the left. Enter a GitHub PAT and an account name (a visual guide is shown in the dialog).
2. Click **+ Repository** and paste `https://github.com/<owner>/<repo>`.
3. Drop or select files in the upload area, then copy the primary / thumbnail CDN URL after upload.
4. Open **MCP Access** in the top bar to copy the MCP URL, your account's Bearer Token, and a ready-to-use client config.

## Web Guide

| Route | Description |
| --- | --- |
| `/` | Public landing page with a "Go to Upload" call to action |
| `/app/login`, `/app/register` | Password login (username or email), email code registration and login |
| `/app/set-password` | Mandatory password setup after first email-code registration |
| `/app/upload` | Workbench: resource tree, upload, file browser, directory management, settings dialog |
| `/app/history` | Upload history, conversion history, and activity log |
| `/app/users` | System account management (only visible when account mode is enabled) |
| `/app/analytics` | Admin analytics dashboard (only visible when account mode is enabled): PV/UV, attribution sources, languages, and conversion funnel |

- **Settings dialog** (admin only): CDN base URL, proxy switch, account mode, list/grid view, format conversion and concurrency, "Enable client-side format processing" (Web uploads convert and generate thumbnails in the browser via Canvas; MCP uploads still use server-side processing), max file size (1–100 MB, default 20 MB), email registration / code login switches, oqumail configuration, and a test mail button.
- **Promotion and analytics**: Public pages emit canonical, Open Graph / Twitter Card, and JSON-LD tags, plus `/robots.txt`, `/sitemap.xml`, and `/og.png`. First-touch attribution comes from `utm_source` / `utm_medium` / `utm_campaign` or the Referer header and is kept in an anonymous cookie. Admins can view aggregated 7 / 30 / 90-day data at `/app/analytics`. No IP addresses, emails, filenames, tokens, or third-party tracking scripts are involved.
- The landing page `/` requires no login; all operational features live under `/app`, and signing out returns you to `/`.

## MCP Integration

The MCP endpoint is `http://127.0.0.1:8080/mcp`. For public deployments, set `IMG_HUB_MCP_BASE_URL` to the external base URL. Copy your system account's Bearer Token from the **MCP Access** dialog in the Web workbench.

Client configuration example (Cursor / Claude Desktop / Cline):

```json
{
  "mcpServers": {
    "img-hub": {
      "url": "https://imghub.redtea.top/mcp",
      "headers": {
        "Authorization": "Bearer <YOUR_MCP_TOKEN>"
      }
    }
  }
}
```

Available tools (8):

| Tool | Purpose |
| --- | --- |
| `upload_image` | Upload a file to a registered repository and return its CDN URL |
| `get_image_url` | Build a CDN URL from a SHA-256 hash or a repository file path |
| `list_assets` | Query local upload history |
| `list_files` | List files and subdirectories in a repository directory |
| `create_directory` | Create a directory in a repository |
| `delete_file` | Delete a file at the given path from a repository |
| `get_repo` | Get metadata for a registered repository |
| `list_repositories` | List all registered repositories with their accounts |

Account and repository registration are performed in the Web UI and are not exposed over MCP.

## Configuration

Copy `.env.example` to `.env` to override defaults; the application starts with no configuration file as well. GitHub accounts, tokens, repositories, proxies, and CDN preferences are persisted in SQLite (`data/img-hub.db` by default) and managed in the Web UI.

| Environment Variable | Default | Description |
| --- | --- | --- |
| `IMG_HUB_PORT` | `8080` | Listen port (digits only, no colon; legacy `IMG_HUB_ADDR` is accepted) |
| `IMG_HUB_DB` | `data/img-hub.db` | SQLite database path |
| `IMG_HUB_MAX_BYTES` | `20971520` | Max file size in bytes (up to 100 MB; overridable in settings) |
| `IMG_HUB_GIT_DATA_THRESHOLD` | `1048576` | Use Git Data API above this size in bytes |
| `IMG_HUB_CDN_BASE` | `https://cdn.jsdelivr.net` | CDN base URL |
| `IMG_HUB_COMMITTER_NAME` | `imghub.redtea.top` | Git committer name |
| `IMG_HUB_COMMITTER_EMAIL` | `service@redtea.top` | Git committer email |
| `IMG_HUB_PROXY` | empty | Global fallback proxy (`http` / `https` / `socks5` / `socks5h`) |
| `IMG_HUB_PROXY_USERNAME` / `IMG_HUB_PROXY_PASSWORD` | empty | Proxy credentials |
| `IMG_HUB_MCP_PATH` | `/mcp` | MCP mount path |
| `IMG_HUB_MCP_BASE_URL` | derived from port | External MCP base URL shown in docs, e.g. `https://imghub.redtea.top` |
| `IMG_HUB_AUTH_TOKEN` | empty | Optional access token protecting `/mcp` and Web access |
| `IMG_HUB_ALLOWED_ORIGINS` | empty | Comma-separated MCP Origin allowlist |

```bash
# Build and test
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./... -count=1
```

## Project Layout

```text
cmd/img-hub/                 Entry point
internal/imagehub/           Core service: config, store, GitHub, image/video, MCP tools, mail
internal/imagehub/web/       Web routes, templates, static assets, i18n (embedded via go:embed)
internal/ginmcp/             Embedded Gin MCP framework
```

## License

Licensed under **MIT (copyright service@redtea.top) with an additional public-deployment clause**. See [LICENSE](LICENSE).

- Personal use, internal deployment, modification, and distribution follow the MIT terms.
- **Deploying this software as a publicly accessible service (binding a public domain, or offering image-hosting / MCP services to third parties) requires prior written authorization from redtea.top.** Contact: <service@redtea.top>.

## Site Information and Legal Documents

Bilingual "About Us" and legal texts for the hosted service are stored under `internal/imagehub/web/docs/` and served as public, login-free pages (with Chinese / English switching and a unified copyright notice `© 2026 redtea.top · Red Tea Image Toolbox` in the footer):

| Document | English | 简体中文 | Web Route |
| --- | --- | --- | --- |
| About Us | [about.en.md](internal/imagehub/web/docs/about.en.md) | [about.zh.md](internal/imagehub/web/docs/about.zh.md) | `/about` |
| Terms of Service | [terms.en.md](internal/imagehub/web/docs/legal/terms.en.md) | [terms.zh.md](internal/imagehub/web/docs/legal/terms.zh.md) | `/terms` |
| Privacy Policy | [privacy.en.md](internal/imagehub/web/docs/legal/privacy.en.md) | [privacy.zh.md](internal/imagehub/web/docs/legal/privacy.zh.md) | `/privacy` |
| Disclaimer | [disclaimer.en.md](internal/imagehub/web/docs/legal/disclaimer.en.md) | [disclaimer.zh.md](internal/imagehub/web/docs/legal/disclaimer.zh.md) | `/disclaimer` |

These documents are general drafts; have them reviewed by qualified counsel against your actual operations and applicable jurisdiction before launching a public service.

## Contact

Feedback and public-service authorization: <service@redtea.top>
