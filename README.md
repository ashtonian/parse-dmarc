# Parse DMARC

[![CI](https://img.shields.io/github/actions/workflow/status/dmarcguardhq/parse-dmarc/ci.yml?branch=main&label=CI&style=flat-square)](https://github.com/dmarcguardhq/parse-dmarc/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/dmarcguardhq/parse-dmarc?style=flat-square)](https://github.com/dmarcguardhq/parse-dmarc/releases)
[![License](https://img.shields.io/github/license/dmarcguardhq/parse-dmarc?style=flat-square)](LICENSE)
[![Stars](https://img.shields.io/github/stars/dmarcguardhq/parse-dmarc?style=flat-square)](https://github.com/dmarcguardhq/parse-dmarc)
[![Docker pulls old](https://img.shields.io/docker/pulls/meysam81/parse-dmarc?style=flat-square&label=meysam81%2Fparse-dmarc%20%28old%29)](https://hub.docker.com/r/meysam81/parse-dmarc)
[![Docker pulls new](https://img.shields.io/docker/pulls/dmarcguard/parse-dmarc?style=flat-square&label=dmarcguard%2Fparse-dmarc%20%28NEW%29)](https://hub.docker.com/r/dmarcguard/parse-dmarc)
[![Image size](https://img.shields.io/docker/image-size/dmarcguard/parse-dmarc/latest?style=flat-square&label=image)](https://hub.docker.com/r/dmarcguard/parse-dmarc/tags)

<!-- START doctoc generated TOC please keep comment here to allow auto update -->
<!-- DON'T EDIT THIS SECTION, INSTEAD RE-RUN doctoc TO UPDATE -->

- [What it does](#what-it-does)
- [Run it](#run-it)
- [Get reports flowing](#get-reports-flowing)
- [Deploy anywhere](#deploy-anywhere)
  - [Platform as a Service (PaaS)](#platform-as-a-service-paas)
  - [Self-hosted PaaS](#self-hosted-paas)
  - [Infrastructure](#infrastructure)
- [Configuration](#configuration)
- [Metrics, Grafana and MCP](#metrics-grafana-and-mcp)
- [Parse DMARC or DMARCguard?](#parse-dmarc-or-dmarcguard)
- [Roadmap and contributing](#roadmap-and-contributing)
- [License](#license)

<!-- END doctoc -->

**Read your DMARC aggregate reports in one dashboard. One Go binary, SQLite, no Elasticsearch.**

Parse DMARC is built and maintained by the team behind [DMARCguard](https://dmarcguard.io/?utm_source=github&utm_medium=referral&utm_campaign=parse-dmarc-readme&utm_content=header), a hosted DMARC monitoring service. The two do not share code, and this repository stays Apache-2.0 in full.

![Parse DMARC dashboard showing pass rate, message volume and top sending sources](./assets/screenshots/hero.png)

## What it does

When your DMARC record carries a `rua=` address, mail receivers such as Google, Microsoft and Yahoo send you aggregate reports: gzip or zip XML attachments, usually once a day, listing every IP that sent mail as your domain and whether SPF and DKIM passed ([RFC 7489 section 7.2](https://www.rfc-editor.org/rfc/rfc7489#section-7.2), carried forward by [RFC 9990](https://www.rfc-editor.org/rfc/rfc9990)). Nobody reads those by hand. Parse DMARC does:

- Fetches reports over IMAP from any mailbox, or from a local Maildir when the mail server is on the same host (`MAILDIR_PATH`, see [Configuration](#configuration)). Reports that Exchange or Outlook forward as `message/rfc822` attachments are unwrapped too.
- Parses gzip, zip and raw XML, with a 16 MB decompression cap per report.
- Parses SMTP TLS Reporting reports too ([RFC 8460](https://www.rfc-editor.org/rfc/rfc8460)): the JSON reports mail receivers send to the `rua=` of a `_smtp._tls` record, telling which sessions to your MX hosts negotiated TLS under your MTA-STS or DANE policy and why the others failed. They can arrive in the same mailbox as the DMARC reports.
- Stores everything in one SQLite file. No database server, no JVM.
- Shows pass rate, message volume, unaligned and unauthenticated mail, the top sending sources with the sender each address is attributed to, and a TLS-RPT view of sessions and failure types per policy domain, and opens any report down to its raw records.
- Generates your `_dmarc` TXT record from a form.
- Exposes 38 Prometheus metrics, including consecutive clean report days, freshness and failure timestamps per domain, and ships a Grafana dashboard.
- Serves an MCP server, so an AI assistant can query your reports.
- Dark mode. One static binary in a minimal container image.

It reads aggregate reports only: DMARC (RUA) and TLS-RPT. Failure reports (RUF), alerting, login and multi-mailbox intake are not built; see [Roadmap and contributing](#roadmap-and-contributing).

## Run it

Docker, with a named volume for the database:

```bash
docker run -d --name parse-dmarc -p 8080:8080 \
  -e IMAP_HOST=imap.gmail.com \
  -e IMAP_PORT=993 \
  -e IMAP_USERNAME=dmarc@example.com \
  -e IMAP_PASSWORD='your-app-password' \
  -v parse-dmarc:/data \
  dmarcguard/parse-dmarc
```

Homebrew on macOS or Linux:

```bash
brew install dmarcguardhq/tap/parse-dmarc
parse-dmarc --gen-config          # writes a config.json template
parse-dmarc --config config.json
```

Nix, from our [NUR-style repo](https://github.com/dmarcguardhq/nur):

```bash
nix profile install github:dmarcguardhq/nur#parse-dmarc   # or: nix run github:dmarcguardhq/nur#parse-dmarc
```

Or download a release archive, `parse-dmarc_<os>_<arch>.tar.gz` (`.zip` on Windows), from the [releases page](https://github.com/dmarcguardhq/parse-dmarc/releases).

Open http://localhost:8080. Gmail needs an [App Password](https://support.google.com/accounts/answer/185833), not the account password. The same image is on Docker Hub as `meysam81/parse-dmarc`; both names track the same builds, and tags such as `v1` or `v1.6.0` pin a release.

## Get reports flowing

Receivers only send reports if your DMARC record asks for them. Publish this TXT record at `_dmarc.example.com`, with your own domain and mailbox:

```
v=DMARC1; p=none; rua=mailto:dmarc@example.com
```

- `p=none` asks receivers to deliver as usual and only report. Move to `p=quarantine`, then `p=reject`, once every legitimate sender in the reports passes ([RFC 9989 section 5.1](https://www.rfc-editor.org/rfc/rfc9989#section-5.1)).
- `rua=` is the mailbox Parse DMARC reads. It has to exist and accept mail before the first report arrives.
- Check the record with `dig +short TXT _dmarc.example.com`. Reports typically start within 24 to 48 hours.

Cloudflare, Route 53 and every other DNS host take the same three fields: name `_dmarc`, type `TXT`, value as above. SPF and DKIM do not have to be set up first; the reports are how you find out what they are doing.

## Deploy anywhere

One click on a platform, or a template for the self-hosted PaaS you already run. Every option needs the IMAP settings from [Configuration](#configuration).

### Platform as a Service (PaaS)

| Provider       | Deploy                                                                                                                                                                             | Notes                                                     |
| -------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------- |
| **Railway**    | [![Deploy on Railway](https://railway.com/button.svg)](https://railway.com/deploy/4kqQ_I?referralCode=meysam)                                                                      | Recommended for beginners                                 |
| **Render**     | [![Deploy to Render](https://render.com/images/deploy-to-render-button.svg)](https://render.com/deploy?repo=https://github.com/dmarcguardhq/parse-dmarc)                           | Free tier available                                       |
| **Koyeb**      | [![Deploy to Koyeb](https://www.koyeb.com/static/images/deploy/button.svg)][koyeb-1click]                                                                                          | Global edge deployment. Manually mount `/data` as volume. |
| **Zeabur**     | [![Deploy on Zeabur](https://zeabur.com/button.svg)](https://zeabur.com/templates/YB3TS7?referralCode=meysam)                                                                      | Asia-Pacific optimized                                    |
| **Northflank** | [![Deploy to Northflank](https://assets.northflank.com/deploy_to_northflank_smm_36700fb050.svg)](https://app.northflank.com/s/account/templates/new?data=693e394eb41e1e64db65187e) | Developer-focused                                         |

### Self-hosted PaaS

| Provider     | Deploy                                                                                                                                                | Notes                           |
| ------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------- |
| **CapRover** | [![Deploy to CapRover](https://img.shields.io/badge/Deploy-CapRover-0072CE?style=for-the-badge&logo=docker)](./deploy/captain-definition)             | Self-hosted PaaS                |
| **Coolify**  | [![Deploy to Coolify](https://img.shields.io/badge/Deploy-Coolify-6B46C1?style=for-the-badge&logo=docker)](./deploy/coolify.yaml)                     | Open-source Heroku alternative  |
| **Dokploy**  | [![Deploy to Dokploy](https://img.shields.io/badge/Deploy-Dokploy-00B4D8?style=for-the-badge&logo=docker)](./deploy/dokploy/)                         | Self-hosted deployment platform |
| **Docker**   | [![Docker](https://img.shields.io/badge/Docker-Pull%20Image-2496ED?style=for-the-badge&logo=docker)](https://hub.docker.com/r/dmarcguard/parse-dmarc) | Run anywhere                    |

### Infrastructure

| Provider                 | Deploy                                                                                                                                             | Notes                |
| ------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------- |
| **DigitalOcean Droplet** | [![Deploy to DigitalOcean](https://img.shields.io/badge/Deploy-DigitalOcean-0080FF?style=for-the-badge&logo=digitalocean)](./deploy/digitalocean/) | VM with Packer image |

### Kubernetes

The image runs as UID and GID 65532 and writes nothing outside `/data`, so it runs under the `restricted` Pod Security Standard with `readOnlyRootFilesystem: true`: give `/data` a persistent volume for SQLite with `fsGroup: 65532`, or set `DATABASE_URL` and mount nothing at all. Probe `/healthz` for liveness and `/readyz` for readiness, scrape `/metrics`, and set `LOG_FORMAT=json` for the log pipeline. On `SIGTERM` the fetch in progress is cancelled and in-flight requests get `SHUTDOWN_TIMEOUT_SECONDS` (default 10) to finish, well inside the default 30 second termination grace period. Run one replica per mailbox: two fetchers on one mailbox would read the same mail. A database from an image that ran as root needs its files handed to the new user once, for example `docker run --rm -v parse-dmarc:/data busybox chown -R 65532:65532 /data`.

## Configuration

Every setting in this table is an environment variable or a key in `config.json`. Environment is read first and the file overrides it. The command-line flags further down take an environment variable but no `config.json` key.

| Setting                                         | Environment variable                                           | Default                                                      |
| ----------------------------------------------- | -------------------------------------------------------------- | ------------------------------------------------------------ |
| IMAP host and port                              | `IMAP_HOST`, `IMAP_PORT`                                       | required, `993`                                              |
| IMAP username and password                      | `IMAP_USERNAME`, `IMAP_PASSWORD`                               | required                                                     |
| Mailbox to read                                 | `IMAP_MAILBOX`                                                 | `INBOX`                                                      |
| Implicit TLS                                    | `IMAP_USE_TLS`                                                 | `true`                                                       |
| STARTTLS on a plaintext port                    | `IMAP_STARTTLS`                                                | `false`                                                      |
| Internal CA bundle, PEM                         | `IMAP_TLS_CA_FILE`                                             | unset                                                        |
| Skip certificate verification                   | `IMAP_TLS_SKIP_VERIFY`                                         | `false`                                                      |
| Mark fetched mail as seen                       | `IMAP_MARK_AS_SEEN`                                            | `true`                                                       |
| Move processed mail to                          | `IMAP_PROCESSED_MAILBOX`                                       | unset                                                        |
| Never flag or move mail                         | `IMAP_READ_ONLY`                                               | `false`                                                      |
| IMAP connect and command timeout, seconds       | `IMAP_TIMEOUT_SECONDS`                                         | `60`                                                         |
| JMAP intake instead of IMAP                     | `JMAP_SESSION_URL`, `JMAP_TOKEN`                               | unset                                                        |
| JMAP folder to read                             | `JMAP_MAILBOX`                                                 | `INBOX`                                                      |
| Refuse a JMAP token that can write              | `JMAP_REQUIRE_READ_ONLY`                                       | `true`                                                       |
| JMAP request timeout, seconds                   | `JMAP_TIMEOUT_SECONDS`                                         | `60`                                                         |
| Maildir intake instead of IMAP                  | `MAILDIR_PATH`                                                 | unset                                                        |
| Maildir deadletter mailbox                      | `IMAP_DEADLETTER_BOX`                                          | `DEADLETTER`                                                 |
| Database file                                   | `DATABASE_PATH`                                                | `~/.parse-dmarc/db.sqlite`, `/data/parse-dmarc.db` in Docker |
| PostgreSQL instead of SQLite                    | `DATABASE_URL`                                                 | unset                                                        |
| PostgreSQL pool size                            | `DATABASE_MAX_OPEN_CONNS`                                      | `4`                                                          |
| PostgreSQL connection lifetime                  | `DATABASE_CONN_MAX_LIFETIME_SECONDS`                           | `1800`                                                       |
| PostgreSQL idle connection                      | `DATABASE_CONN_MAX_IDLE_SECONDS`                               | `300`                                                        |
| HTTP listen                                     | `SERVER_HOST`, `SERVER_PORT`                                   | `127.0.0.1`, `8080`, `0.0.0.0` in Docker                     |
| Origins that may call the API                   | `CORS_ALLOWED_ORIGINS`                                         | unset: no CORS headers                                       |
| Seconds between fetches                         | `FETCH_INTERVAL`                                               | `300`                                                        |
| Seconds one fetch may take                      | `FETCH_TIMEOUT_SECONDS`                                        | `600`                                                        |
| Days to keep reports                            | `RETENTION_DAYS`                                               | `0`: keep everything                                         |
| Seconds to drain on shutdown                    | `SHUTDOWN_TIMEOUT_SECONDS`                                     | `10`                                                         |
| S3 archive bucket                               | `S3_BUCKET`                                                    | unset: no archive                                            |
| S3 endpoint                                     | `S3_ENDPOINT`                                                  | AWS                                                          |
| S3 region                                       | `S3_REGION`                                                    | `us-east-1`                                                  |
| S3 credentials                                  | `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY`, `S3_SESSION_TOKEN` | environment or instance role                                 |
| S3 key prefix                                   | `S3_PREFIX`                                                    | unset                                                        |
| S3 bucket addressing: `auto`, `path`, `virtual` | `S3_PATH_STYLE`                                                | `auto`                                                       |
| S3 CA bundle, PEM                               | `S3_CA_FILE`                                                   | system roots                                                 |
| S3 request timeout, seconds                     | `S3_TIMEOUT_SECONDS`                                           | `30`                                                         |
| Reverse DNS of sending IPs                      | `ENRICH_REVERSE_DNS`                                           | `true`                                                       |
| DNS server for those lookups                    | `ENRICH_DNS_SERVER`                                            | system resolver                                              |
| DNS lookup timeout, seconds                     | `ENRICH_DNS_TIMEOUT_SECONDS`                                   | `2`                                                          |
| Sender map, CSV                                 | `ENRICH_SERVICE_MAP`                                           | unset                                                        |
| IP databases, MMDB, comma-separated             | `ENRICH_IP_DATABASES`                                          | unset                                                        |
| Days before a sender is looked up again         | `ENRICH_REFRESH_DAYS`                                          | `30`                                                         |
| Log level                                       | `LOG_LEVEL`                                                    | `info`                                                       |
| Log format: `console` or `json`                 | `LOG_FORMAT`                                                   | `console`                                                    |

On `SIGTERM` or `SIGINT` the fetch in progress is cancelled (mail it had not finished with is read again on the next start), the HTTP server stops accepting connections and gives in-flight requests `SHUTDOWN_TIMEOUT_SECONDS` to finish, and only then is the database closed. A fetch that runs longer than `FETCH_TIMEOUT_SECONDS` is cancelled the same way and resumes on the next cycle.

`RETENTION_DAYS` deletes, after each fetch, the DMARC and TLS-RPT reports whose period ended longer ago, with their records and the sender details no remaining record uses. Messages already processed stay recorded as such, so a pruned report is not read in again. Objects in the S3 archive are kept; expire them with a lifecycle rule on the bucket.

With `S3_BUCKET` set, every report is written to that bucket before it is stored: the attachment exactly as received under `<prefix>raw/<dmarc|tlsrpt>/year=YYYY/month=MM/day=DD/` and the parsed report as JSON under the same path below `<prefix>parsed/`, partitioned by the report's start date (UTC) so Athena, Trino or DuckDB can read it as a table. A report always maps to the same keys, so writing it again overwrites; a report the bucket refuses is not stored and its message is read again on the next fetch. Any S3-compatible store works: AWS S3, MinIO, SeaweedFS, Cloudflare R2. The bucket must exist; it is checked on start.

Each sending address of a new report is looked up once and cached in the `sources` table, then again after `ENRICH_REFRESH_DAYS`; addresses stored before are filled in after each fetch, 200 at a time. Its reverse DNS name counts only when it resolves back to the address (forward-confirmed), because whoever controls an address controls its PTR record. A confirmed name, or failing that the address's AS domain, is looked up in `ENRICH_SERVICE_MAP`, a CSV with the columns `base_reverse_dns,name,type` (parsedmarc's [`base_reverse_dns_map.csv`](https://github.com/domainaware/parsedmarc/tree/master/parsedmarc/resources/maps) has this format), to name the service; `ENRICH_IP_DATABASES` adds country and autonomous system from MMDB files such as IPinfo Lite, MaxMind GeoLite2 or DB-IP Lite. Both are files you download under their own licenses. `ENRICH_REVERSE_DNS=false` with neither file set turns enrichment off.

The dashboard listens on loopback unless `SERVER_HOST` says otherwise. Set `SERVER_HOST=0.0.0.0` to reach it from another host; the container images already do, since Docker forwards the port to the container's interface rather than its loopback. A `server.host` in the config file overrides `SERVER_HOST`, which is why the sample config leaves the key out.

Providers: Gmail is `imap.gmail.com` on 993 with an App Password. Microsoft 365 is `outlook.office365.com` on 993. Anything else is port 993 with TLS unless its documentation says otherwise.

Note: If using Gmail, to have processed messages moved to the trash, set the `IMAP_PROCESSED_MAILBOX` environment variable to `[Gmail]/Trash`.

Reports are kept in one SQLite file unless `DATABASE_URL` names a PostgreSQL database (`postgres://user:password@host:5432/dmarc?sslmode=verify-full`), which then takes precedence over `DATABASE_PATH`. Both get the same tables, and the schema is migrated on start: every change is a numbered migration recorded in `schema_migrations`, applied once and in one transaction, so a database from an older release is upgraded in place. A report is identified by its reporter, report ID and policy domain; a report already stored is skipped. With PostgreSQL several processes may share the database: migrations take an advisory lock. SQLite runs on one connection with the write-ahead log, so the dashboard reads while a fetch writes.

An IMAP server whose certificate comes from your own CA fails with `x509: certificate signed by unknown authority`. Mount the CA bundle and point `IMAP_TLS_CA_FILE` at it; verification stays on. `IMAP_TLS_SKIP_VERIFY=true` also connects and is the last resort, because the session can then be intercepted. `IMAP_STARTTLS=true` dials plaintext, usually port 143, and upgrades; it takes precedence over `IMAP_USE_TLS`. Turning TLS off entirely is plaintext IMAP, and most servers refuse `LOGIN` on it.

On a host that already receives the reports, point `MAILDIR_PATH` at the Maildir (for example `/var/mail/dmarc/Maildir`) and no IMAP settings are needed: every fetch reads `<MAILDIR_PATH>/new` and moves each message to `<MAILDIR_PATH>/cur` once it has been parsed. The messages are read as whole emails, exactly as Postfix or Courier deliver them. A message no report can be read from, or whose report does not parse, is moved to `<MAILDIR_PATH>/DEADLETTER` (`IMAP_DEADLETTER_BOX`) instead, so an operator sees what the parser dropped.

Over IMAP, each fetch reads the unseen messages of `IMAP_MAILBOX` by UID and without marking them seen. Once a message's reports are stored, or once it is clear none of its attachments is a report, it is marked seen (`IMAP_MARK_AS_SEEN`) and moved to `IMAP_PROCESSED_MAILBOX` when that is set. A message whose report could not be stored, because the database was unreachable for example, is left unseen where it was and read again on the next fetch; the same holds for a message in a Maildir's `new/`. A report stored before is recognised and skipped, so reading a message twice never stores it twice. Messages over 32 MiB are not read.

JMAP (RFC 8620, RFC 8621) replaces IMAP for providers that offer it with scoped API tokens. For Fastmail, create an API token under Settings, Privacy & Security, API tokens with read-only access to email, then set `JMAP_SESSION_URL=https://api.fastmail.com/jmap/session`, `JMAP_TOKEN` and `JMAP_MAILBOX` to the folder the reports are filed into, as a path from the top level (`Reports/DMARC`), `INBOX`, or `id:<mailbox id>`. The intake only ever calls `Mailbox/get`, `Email/query` and `Email/get` and downloads each message; it never changes the mailbox, and keeps its progress in the database (`processed_messages`) by mailbox ID, so renaming the folder loses nothing. With `JMAP_REQUIRE_READ_ONLY=true`, the default, a cycle refuses to read anything unless the server reports the account read-only for the token. A read-only token still reads every folder of the account: give it to Parse DMARC alone, or deliver the reports to an account that holds nothing else. `JMAP_SESSION_URL` cannot be combined with `IMAP_HOST` or `MAILDIR_PATH`.

`IMAP_READ_ONLY=true` is for a mailbox a person reads as well, or an account whose credential should not be able to change it: the mailbox is opened with `EXAMINE`, every message is read whether or not it is seen, and nothing is flagged or moved. The messages already done with are recorded in the database (`processed_messages`, by mailbox, UIDVALIDITY and UID) instead, so each is read once. It cannot be combined with `IMAP_PROCESSED_MAILBOX`. A new UIDVALIDITY makes the server's messages new again; their reports are then recognised as stored.

| Flag                        | What it does                                                                                  |
| --------------------------- | --------------------------------------------------------------------------------------------- |
| `--fetch-once`              | Fetch, parse, store, exit. For cron.                                                          |
| `--serve-only`              | Serve the dashboard without fetching.                                                         |
| `--fetch-interval 600`      | Seconds between fetch cycles.                                                                 |
| `--metrics=false`           | Turn off `/metrics`.                                                                          |
| `--gen-config`              | Write a `config.json` template and exit.                                                      |
| `--mcp`, `--mcp-http :8081` | Run the MCP server over stdio or HTTP instead of the fetcher. See [docs/MCP.md](docs/MCP.md). |

## Metrics, Grafana and MCP

`/metrics` is on by default: 38 metrics covering fetch cycles, IMAP connections, parse, store and archive errors, compliance rate overall and per domain, messages per domain by class, consecutive clean report days and the newest report, unaligned record and unauthenticated record per domain, TLS-RPT sessions and failure types, SPF and DKIM result counts, and HTTP latency. `grafana/dashboard.json` is a ready dashboard for them, and `grafana/dashboard-postgres.json` drills into the reports of a PostgreSQL database. The full list, a Prometheus Operator `ServiceMonitor`, alert rules and a compose stack with Prometheus and Grafana are in [docs/METRICS.md](docs/METRICS.md).

`parse-dmarc --mcp` exposes the same data to an AI assistant over the Model Context Protocol: thirteen tools, from `get_statistics` to `parse_tlsrpt_report`, over stdio or HTTP with optional OAuth2. Setup and the tool list are in [docs/MCP.md](docs/MCP.md).

The HTTP API behind the dashboard is eight `GET` routes: `/api/statistics`, `/api/reports`, `/api/reports/{id}`, `/api/top-sources`, `/api/version`, and for TLS-RPT `/api/tlsrpt/statistics`, `/api/tlsrpt/reports` and `/api/tlsrpt/reports/{id}`. None of them has authentication, so keep the port behind your reverse proxy or VPN. The API sends no CORS headers unless `CORS_ALLOWED_ORIGINS` lists the origins allowed to read it from another origin (comma-separated, or `*`): set it to the dashboard's origin when its settings point it at an API on another host. `/healthz` answers 200 while the process serves HTTP and `/readyz` 200 while the database answers too (503 otherwise), for liveness and readiness probes.

To serve the dashboard under a path such as `https://example.com/dmarc/`, have the proxy strip the prefix before forwarding, for example nginx's `location /dmarc/ { proxy_pass http://127.0.0.1:8080/; }` ([full example](contrib/nginx/default.conf)). The dashboard loads its assets and API relative to the page, so it needs no setting of its own.

## Parse DMARC or DMARCguard?

Two products, one maker, separate codebases. Parse DMARC is the whole of this repository: no enterprise directory, nothing to unlock. DMARCguard is a hosted, proprietary service that reads the reports for you and tells you what to change.

|                 | Parse DMARC                                     | DMARCguard                                                                                                                                                             |
| --------------- | ----------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Who runs it     | You: a binary or container, a mailbox, a volume | We do                                                                                                                                                                  |
| What it reads   | DMARC aggregate and TLS-RPT reports             | DMARC aggregate reports, TLS-RPT reports, failure reports on Pro, and DNS checks for 9 protocols: DMARC, SPF, DKIM, BIMI, MTA-STS, TLS-RPT, ARC, DANE, ARF (7 on Free) |
| Sending sources | IP addresses                                    | 170 named senders, Mailchimp or SendGrid rather than an IP, each with the DNS change that fixes it                                                                     |
| Alerts          | Prometheus rules you write                      | Email on Free; Slack, Teams, Discord and webhooks on Pro                                                                                                               |
| Retention       | Whatever your disk holds                        | 30 days on Free, 1 year on Pro                                                                                                                                         |
| Access control  | None; keep it behind your proxy                 | Accounts and 2FA; SAML SSO on Pro                                                                                                                                      |
| Support         | GitHub issues                                   | Email                                                                                                                                                                  |
| Price           | $0, Apache-2.0                                  | Free for 2 domains, no credit card. Pro is $29/month including 2 domains                                                                                               |

Run Parse DMARC when you want the data on your own disk and one mailbox to watch. Use DMARCguard when you want the reports read for you, or you have more domains than evenings.

> I built Parse DMARC first, in late 2025. DMARCguard came out of what people asked for next: a sender's name instead of its IP, and the exact record to change on every alert. Paying for DMARCguard is what funds the hours that go into this repository, and it stays Apache-2.0.
>
> Meysam

[Start free on 2 domains, no credit card](https://dmarcguard.io/pricing/?utm_source=github&utm_medium=referral&utm_campaign=parse-dmarc-readme&utm_content=which-one)

## Roadmap and contributing

The most-asked additions, in the order people ask: TLS-RPT reports ([#154](https://github.com/dmarcguardhq/parse-dmarc/issues/154)) and whois on sending sources ([#143](https://github.com/dmarcguardhq/parse-dmarc/issues/143)). Anything else: [open an issue](https://github.com/dmarcguardhq/parse-dmarc/issues/new). [CONTRIBUTING.md](CONTRIBUTING.md) covers the toolchain: `just build`, `just dev`, and `docker compose up` for a local Dovecot seeded with a sample report.

## License

Apache-2.0, for everything in this repository. There is no `ee/` directory and no feature that needs a key.

---

If Parse DMARC did the job, a star helps the next person find it. If you would rather have the reports read for you, [DMARCguard](https://dmarcguard.io/?utm_source=github&utm_medium=referral&utm_campaign=parse-dmarc-readme&utm_content=footer) is the hosted product from the same team.

[koyeb-1click]: https://app.koyeb.com/deploy?name=parse-dmarc&type=docker&image=docker.io%2Fdmarcguard%2Fparse-dmarc%3Alatest&regions=fra&env%5BDATABASE_PATH%5D=%2Fdata%2Fdb.sqlite&env%5BIMAP_HOST%5D=&env%5BIMAP_MAILBOX%5D=INBOX&env%5BIMAP_PASSWORD%5D=&env%5BIMAP_PORT%5D=993&env%5BIMAP_USERNAME%5D=&env%5BIMAP_USE_TLS%5D=true&env%5BSERVER_PORT%5D=8080&ports=8080%3Bhttp%3B%2F&hc_protocol%5B8080%5D=http&hc_grace_period%5B8080%5D=5&hc_interval%5B8080%5D=30&hc_restart_limit%5B8080%5D=3&hc_timeout%5B8080%5D=5&hc_path%5B8080%5D=%2Fapi%2Fstatistics&hc_method%5B8080%5D=get
