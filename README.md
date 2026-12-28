# The Ark

Self-hosted homelab dashboard and embeddable telemetry hub written in Go and TypeScript.

- 12-column widget grid: drag widgets by their headers, resize them by their corners, or do both from the keyboard. Each widget is compact, standard or detailed, shows the sections you choose, and can be about one connector
- Light and dark themes, two palettes, and an accent of any hue
- Command palette (`Cmd+K` / `Ctrl+K`), and service bookmarks with HTTP/TCP health probes, as cards or as a status board with 24-hour uptime and days left on TLS certificates
- Alerts to Telegram, email and signed webhooks, with a starter pack, hold times, grouping, quiet hours, mutes and a 7-day preview
- Connectors for Proxmox VE (including guarded VM/LXC power actions), Tailscale, Grafana, and CLIProxyAPI (including guarded management actions)
- External plugins as sandboxed gRPC processes, with a Go SDK, checksums, optional signatures and permissions that an admin approves
- Tokenized `/embed/<token>` iframes and `/badge/<token>.svg` shields with default field redaction and `frame-ancestors` CSP
- Password auth with 6-digit email 2FA over SMTP (tested with Stalwart), trusted devices, optional Tailscale fast-path, recovery codes, and audit logs
- Periodic GitHub release checks with manual UI updates and automatic rollback via a Docker Compose updater sidecar

## Stack

- API: Go 1.27, `net/http` + [Huma](https://huma.rocks) (OpenAPI 3.1)
- Database: PostgreSQL 17, `pgx/v5`, `sqlc`, embedded `goose` migrations
- Web: React Router (SSR), TypeScript, Tailwind CSS 4, [lein3000-ui](https://github.com/lein3000zzz/lein3000-ui), `uPlot`
- Observability: [the-watchers](https://github.com/lein3000zzz/the-watchers) (structured logs, Prometheus metrics, OpenTelemetry traces, pprof/Pyroscope on an internal admin port)
- Reverse proxy: Caddy

## Quick start

Copy the example environment file and set `ARK_SECRET_KEY` and `POSTGRES_PASSWORD`:

```sh
cp .env.example .env
```

Build from source and start the stack:

```sh
make up
```

Or run released images from GHCR:

```sh
docker compose -f deployments/docker-compose.yml --env-file .env --profile app up -d
```

Open `http://localhost:3000` to create the admin account at `/setup` and save the 10 one-time recovery codes. For headless setup, set `ARK_ADMIN_EMAIL` and `ARK_ADMIN_PASSWORD` in `.env` before the first start.

Optional Compose profiles:

- `--profile updater` runs the `ark-updater` sidecar for one-click updates from Settings (requires `ARK_UPDATER_TOKEN`)
- `--profile tailscale` runs a userspace Tailscale sidecar for connectors when the host machine is not on your tailnet (set `TS_AUTHKEY` and `ARK_CONNECTOR_PROXY=http://tailscale:1055`)

See [`.env.example`](.env.example) for all environment variables. While container images are private on GHCR, run `docker login ghcr.io` on the host first.

## Cloudflare Tunnel and Tailscale

If `cloudflared` runs on a VPS and connects to this VM over Tailscale (`100.64.0.0/10`), public traffic arrives from a tailnet IP. List the tunnel host IP so public requests can never use the Tailscale auth fast-path:

```sh
ARK_BIND_ADDR="100.64.0.20"
ARK_TUNNEL_PROXIES="100.64.0.10"
ARK_WEB_TRUSTED_PROXIES="100.64.0.10"
```

Binding `ARK_BIND_ADDR` to this host's Tailscale IP keeps CGNAT neighbors out of the `100.64.0.0/10` range. Requests with Cloudflare headers or from `ARK_TUNNEL_PROXIES` are always treated as public internet traffic. If `cloudflared` or another proxy runs on the same host, also add the Docker gateway IP (`172.30.249.1` by default) to `ARK_WEB_TRUSTED_PROXIES` (and `ARK_TUNNEL_PROXIES` for `cloudflared`).

## Auth, mail, and recovery

Configure SMTP under Settings -> Mail (STARTTLS on 587, implicit TLS on 465, or plain on a trusted local network). Stored SMTP passwords and connector credentials are encrypted with AES-256-GCM derived from `ARK_SECRET_KEY`.

If you are locked out or SMTP is unreachable, use a recovery code or run the break-glass CLI on the host:

```sh
# Regenerate 10 recovery codes
docker compose -f deployments/docker-compose.yml --env-file .env --profile app \
  exec api /ark auth reset-2fa --email you@example.com

# Disable email 2FA until re-enabled in Settings
docker compose -f deployments/docker-compose.yml --env-file .env --profile app \
  exec api /ark auth reset-2fa --email you@example.com --disable

# Reset password and revoke active sessions
docker compose -f deployments/docker-compose.yml --env-file .env --profile app \
  exec -T api /ark auth reset-password --email you@example.com --password-stdin < password.txt
```

Settings -> Backup exports and imports non-secret configuration (mail host settings, bookmarks, widgets, connectors, embeds, alert rules and channels) as YAML. Passwords, API tokens, bot tokens, webhook and heartbeat addresses, sessions, and embed tokens are never exported.

## Connectors

Add and test connectors from their respective pages. Each kind of connector is a plugin: `internal/adapters/plugins/<id>` implements the interfaces of `internal/core/ports/plugin.go`, describes itself in a manifest, and is registered in `cmd/ark/serve.go`. The API, the settings forms, the navigation, widgets, embeds and badges go by that manifest (`GET /api/v1/plugins`), so a new plugin needs no other change. Raw telemetry snapshots are pruned after 7 days; hourly rollups are kept for 30 days, and daily uptime for good.

- Proxmox VE: create a `PVEAuditor` API token (`pveum user add ark@pve`, `pveum acl modify / --users ark@pve --roles PVEAuditor`, `pveum user token add ark@pve dashboard --privsep 0`). To enable VM/LXC power actions, opt in on the connector and grant `VM.PowerMgmt` on `/vms` (`pveum role add ArkPower --privs VM.PowerMgmt`, `pveum acl modify /vms --users ark@pve --roles PVEAuditor,ArkPower`). Roles on `/vms` replace those inherited from `/` rather than add to them, so in the Proxmox UI (Datacenter -> Permissions) add two entries for `/vms`, one with `ArkPower` and one with `PVEAuditor`: with `ArkPower` alone, the guests disappear from The Ark. Proxmox VE 9 also reports what a virtual machine takes up on its node, which is shown as `host` beside the guest's own memory; `host view` means that the guest reports none itself, for which it needs the ballooning device and its driver. Destructive `stop` and `shutdown` actions require typing the guest name and are logged to the audit log.
- Tailscale: create an OAuth client with `devices:core:read` (recommended, non-expiring) or a 90-day API key.
- Grafana: create a `Viewer` service account token. Supports firing/pending alerts, dashboard search in `Cmd+K`, and up to 12 Prometheus/Loki metric query cards rendered with `uPlot`.
- CLIProxyAPI: enable `remote-management` in [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)'s `config.yaml` and enter the base URL (without `/v1`) and management secret key. The page shows quotas and balances, models, accounts, plugins, runtime settings and redacted logs. To enable, disable, verify or reset accounts, renew tokens and change runtime settings, opt in with "Allow management actions" on the connector. Every action is logged to the audit log.

## Plugins

A plugin that does not come with The Ark is a program of its own, which the API starts and talks to over gRPC ([go-plugin](https://github.com/hashicorp/go-plugin)). Its connectors, pages, widgets, embeds, alert signals and channels work like those of the built-in ones.

Install a `.tar.gz` bundle under Settings -> Plugins, or put a directory into `ARK_PLUGINS_DIR` (the `plugins-data` volume in Compose), owned by the user that the API runs as (65532 in the image), and press "Scan directory". Review what it asks for, approve it, and enable it. A version that asks for more is off until that is approved too.

- The SHA-256 in `ark-plugin.json` is checked before every start. With `ARK_PLUGIN_TRUSTED_KEYS`, the program also needs a [minisign](https://jedisct1.github.io/minisign/) signature of one of these keys, in the manifest or in `<binary>.minisig`.
- A plugin inherits no environment variables, and gets the credentials of its own connectors and channels only with `secrets:read`.
- On Linux (amd64 and arm64, kernel 5.13+), [Landlock](https://landlock.io) limits it to its own directory, a scratch directory, and system libraries and certificates, and a seccomp filter keeps it from starting other programs and from touching other processes. Without a `network:` permission it cannot open network connections. The kernel cannot tell `network:outbound` from `network:private`, so either allows both, and before Landlock ABI 9 also Unix sockets that the API's user can open. Where any of this is missing, a plugin runs only with "Allow unsandboxed".
- `ARK_PLUGIN_MEMORY_MB` limits its memory. One that crashes is started again, until it has crashed 5 times within 5 minutes.

An installation that was updated from 0.2.0 needs the `docker-compose.yml` of this version for the volume. Before going back to 0.2.0 by hand, delete the widgets and embeds of external plugins, as its web app cannot show them.

To write one in Go, implement the interfaces of [`pkg/pluginsdk`](pkg/pluginsdk/plugin.go) and call `pluginsdk.Serve`; [`plugin.proto`](pkg/pluginsdk/plugin.proto) describes the protocol for other languages. [`examples/plugins/http-json`](examples/plugins/http-json/README.md) reads values out of any JSON API, and `make example-plugin` builds its bundle.

## Alerts

Rules look at every snapshot in the transaction that stores it. A problem has to last (2 minutes and 2 samples by default) before it fires, and is looked at again 10 seconds after the first failure. What fires within 20 seconds goes out in one message. Turn on the starter pack under Alerts -> Rules, or use the bell on a bookmark, widget or connector; "Preview last 7 days" shows what a rule would have done.

- Telegram: make a bot of its own with [@BotFather](https://t.me/BotFather), as only one program can read a bot's messages. Save its token and press "Link Telegram". The bot answers the linked private chat alone: `/status`, `/alerts`, `/mute 1h`, `/unmute`, and the mute buttons on alerts. It polls by default; webhook mode needs an `https://` `ARK_PUBLIC_URL`.
- Email: goes through the server under Settings -> Mail.
- Webhook: JSON with a stable `incident_id`. With a signing secret, `X-Ark-Signature-256` is `sha256=` and the hex HMAC-SHA256 of the body.

During quiet hours, warnings wait for one summary at the end, while critical alerts go out at once. The heartbeat calls an address of your choice, such as a check on healthchecks.io, for as long as the database answers and polling runs, so that something else can raise the alarm when The Ark goes silent.

HTTP probes of bookmarks can also check the status, body, a JSON value, a header and the latency. A channel is a plugin like a connector: `internal/adapters/plugins/alerts/<id>`.

## Embeds and badges

Create shareable embeds under Embeds or from any Overview widget card. Each embed gets a revocable 192-bit token:

```html
<iframe src="https://ark.example.com/embed/<token>?theme=dark&palette=stark" title="Proxmox" width="420" height="330"></iframe>
```

```markdown
![Proxmox](https://ark.example.com/badge/<token>.svg)
```

Internal IPs, hostnames, emails, URLs, PromQL expressions, API keys, and raw error strings are redacted by default via an allowlist sanitizer (`internal/core/services/embeds/sanitize.go`). Restrict framing per embed via `allowed_origins` (`Content-Security-Policy: frame-ancestors`).

Query parameters:

- `/embed/<token>`: `theme` (`light`, `dark`, `auto`), `palette` (`stark`, `soft`), `accent` (`0-360`, default `195`), `bg` (`transparent`)
- `/badge/<token>.svg`: `theme` (`light`, `dark`, `auto`), `style` (`stark`, `soft`), `label` (custom left label)

## Updates

The API checks GitHub Releases every 6 hours (or on demand in Settings -> Updates) and never applies updates automatically. To enable one-click updates from the UI, set `ARK_UPDATER_TOKEN` (`openssl rand -hex 32`) in `.env` and start Compose with `--profile app --profile updater`.

When triggered, `ark-updater` pre-pulls the target images, updates `ARK_VERSION` in `.env`, recreates `api`, `web`, and `proxy`, verifies container health, and automatically rolls back to the previously running version on failure before updating itself last. Database migrations are not rolled back automatically, so back up Postgres before major upgrades.

While this repository is private, set `ARK_GITHUB_TOKEN` (fine-grained PAT with `Contents: Read-only`) for release checks and mount `/root/.docker:/root/.docker:ro` onto `updater` via `deployments/docker-compose.override.yml` if pulling private GHCR images.

## Development

Requires Go 1.27, Node 22+, Docker, `sqlc`, and `golangci-lint`.

```sh
npm --prefix web ci
make db-up      # PostgreSQL on 127.0.0.1:5432
make run        # Go API on :8080
make web-dev    # React Router dev server on :5173
```

Key targets:

- `make check`: Go tests (`-race`), `golangci-lint`, `sqlc diff`, `go mod tidy -diff`, OpenAPI/TS schema check, `oxlint`, Prettier, Vitest, and production web build
- `make test-db`: storage, auth, and end-to-end tests (`cmd/ark/e2e_test.go`) against PostgreSQL 17
- `make sqlc`: regenerate `sqlc` query code
- `make gen-api`: regenerate `api/openapi.json` and `web/app/api/schema.d.ts`

Tagging `vX.Y.Z` on `main` triggers `.github/workflows/release.yml`, building `linux/amd64` and `linux/arm64` images for `api`, `web`, `proxy`, and `updater` and publishing a GitHub Release.
