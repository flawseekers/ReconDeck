# ReconDeck

ReconDeck is a self-hosted reconnaissance platform. It keeps an inventory of the hosts you
are assessing, finds out what each one runs, and collects the URLs worth a closer look, in
one searchable place that you and your scripts can use.

Only add hosts and URLs that you are authorized to test: ReconDeck sends requests to them.

## Features

- **Targets:** add a hostname, and its DNS records, HTTP response, page title and
  technologies are gathered in the background.
- **Gathered URLs:** submit up to 100 URLs at a time. URLs that only return a catch-all page
  are filtered out, and the hostnames of the rest become targets automatically.
- **Raw responses:** the full HTTP response of each target and URL is saved, including the
  headers of every redirect.
- **Search:** find targets and URLs by any column, such as `tech:nginx status:4xx`.
- **Export:** save the rows you see as CSV, with the columns you choose.
- **API:** everything in the UI is available to scripts with an API key.

A **Scanned Services** page is in the menu, but still empty.

## Quick start

Requires Docker with Compose 2.20 or later.

```sh
cp .env.example .env
sed -i "s/^POSTGRES_PASSWORD=.*/POSTGRES_PASSWORD=$(openssl rand -hex 24)/" .env
docker compose up -d --wait
```

Open http://localhost:8080, create the first account, and add a target.

| Command | Purpose |
| --- | --- |
| `docker compose up -d` | Start |
| `docker compose stop` | Stop; the data stays |
| `docker compose ps` | Show whether the containers are healthy |
| `docker compose logs -f app` | Follow the server log |
| `docker compose up -d --build` | Rebuild and restart after the code changed |

The data is in two Docker volumes, which `docker compose down` keeps and
`docker compose down -v` **deletes**.

For HTTPS, accounts, updates and backups, see the [deployment guide](docs/DEPLOY.md).

## Documentation

| Document | Contents |
| --- | --- |
| [docs/API.md](docs/API.md) | Authentication, endpoints and examples |
| [docs/DEPLOY.md](docs/DEPLOY.md) | Setup on a server, accounts, updates and backups |

## How it works

### Probing

The server probes every target that has no DNS or HTTP result yet: right after it is added,
at startup, and in a scan every minute.

- **DNS:** A, AAAA, CNAME, MX, NS, TXT, SOA and CAA records.
- **HTTP:** `GET /` over HTTPS, falling back to HTTP. Up to 10 redirects are followed,
  including to other hosts, and the final response is recorded. If a redirect fails, the
  redirect itself is recorded. Bodies are saved up to 10 MB. Certificates are not verified.
- **Technologies:** the final response is matched against the Wappalyzer fingerprints in
  [wappalyzergo](https://github.com/projectdiscovery/wappalyzergo). This sends no extra
  requests and does not run JavaScript.

A target that does not resolve or respond is retried after an hour, or when the server
restarts. Once a probe has succeeded, it is not repeated.

### Gathered URLs

Each submitted URL is requested along with a random path next to it (`/page` and
`/page{random}`), following redirects. If both have the same status code, Content-Type and
body, the URL is not saved.

When a URL is saved, its hostname becomes a target if it is not one yet. IP addresses are
skipped. A removed target comes back only when another new URL of its hostname is saved.

### Search

Every word in a search must match one of the columns; raw responses are not searched. A
prefix limits a word to one column:

| Prefix | Targets | URLs | Examples |
| --- | :---: | :---: | --- |
| `host:` | ✓ | ✓ | `host:app.example.com` |
| `root:` | ✓ | | `root:example.com` |
| `url:` | | ✓ | `url:/admin` |
| `dns:` | ✓ | | `dns:MX`, `dns:192.0.2.1` |
| `status:` | ✓ | ✓ | `status:404`, `status:4xx` |
| `type:` | ✓ | ✓ | `type:json` |
| `title:` | ✓ | | `title:login` |
| `tech:` | ✓ | | `tech:nginx`, `tech:cms` |
| `size:` | ✓ | ✓ | `size:577`, `size:6.8KB` |
| `date:` | ✓ | ✓ | `date:2026`, `date:2026-12`, `date:2026-12-28` |

- Technology categories, such as `cms`, are only searched with `tech:`.
- For targets, words shorter than three characters only match the start of a value.
- A search can have up to 200 characters and 8 words.

### Export

**Export** saves the rows on the current page, in their current order. DNS records and
technologies are listed one per line. Text that a spreadsheet would run as a formula gets a
leading `'`. Raw responses are not exported.

## Development

| Path | Contents |
| --- | --- |
| `backend/` | Go server: API, prober, and the built UI |
| `frontend/` | React UI, built with Vite |
| `db/schema.sql` | PostgreSQL schema |
| `data/` | Session key and saved responses, created by a server that runs without a container |
| `Dockerfile`, `docker-compose.yml` | The app and database containers |

To work on the code, run only the database in Docker. This requires Go 1.21 or later, which
downloads the version in `backend/go.mod` by itself, and Node 22 or later. Set
`POSTGRES_PASSWORD=recondeck` in `.env` before the database is first created: it is the
password that `go run .` uses unless `DATABASE_URL` is set.

```sh
docker compose up -d --wait db
(cd frontend && npm ci && npm run build)          # builds the UI into frontend/dist
(cd backend && ADDR=127.0.0.1:8080 go run .)      # UI and API on http://localhost:8080
```

Without `ADDR`, the server listens on all network interfaces. While it runs, `npm run dev`
in `frontend/` serves the UI with live reload on http://localhost:5173. The app container
uses port 8080 too, so stop it first with `docker compose stop app`.

### Tests

```sh
cd backend && go test ./...
```

This skips the database tests unless `TEST_DATABASE_URL` names a PostgreSQL server, as a
user that may create databases. Each test creates its own database there and drops it
afterwards; the one in the URL is not changed.

```sh
docker run -d --rm --name recondeck-test -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=test postgres:16-alpine
TEST_DATABASE_URL=postgres://postgres:test@127.0.0.1:55432/postgres go test ./...
docker stop recondeck-test
```
