# ReconDeck

Reconnaissance platform. Go API, React frontend, PostgreSQL.

## Run

Requires Docker, Go, and Node 22+. Go 1.21 or later downloads the version in `go.mod`
by itself.

```sh
docker compose up -d --wait                       # PostgreSQL; applies db/schema.sql on first start
(cd frontend && npm ci && npm run build)          # builds the UI into frontend/dist
(cd backend && go run .)                          # UI and API on http://localhost:8080
```

Run the server from `backend/`; it serves `../frontend/dist`. Rebuild the frontend
after changing it, or run `npm run dev` in `frontend/` for live reload on
http://localhost:5173 (it proxies `/api` to the server).

The server listens on all network interfaces. Set `ADDR=127.0.0.1:8080` to keep it
local. It speaks plain HTTP, so on a network you do not trust, put it behind a reverse
proxy with HTTPS that sets `X-Forwarded-Proto`.

Optional environment variables: `DATABASE_URL` (defaults to the Compose database)
and `ADDR` (defaults to `0.0.0.0:8080`).

## Login

While there are no users, the app shows a setup page that creates the first account, with a
generated API key in `users.api_key`. Anyone who can reach the server can complete it, so do
that before exposing the server.

Everything else needs an account. `go run . set-password <username>` creates another one,
or changes its password, which also ends that user's sessions. Passwords have 12 to 72
characters. To remove an account, delete its row from `users`.

A login lasts 7 days. The cookie is signed with `data/session.key`, created on first
start; delete the file and restart to log everyone out. After 10 failed logins a client
has to wait up to 15 minutes.

## Search

Every word in a search must match one of the displayed columns; raw responses are not
searched. Words of three or more characters match anywhere in a value, shorter ones
from its start. Prefixes limit a word to one column: `host:`, `root:`, `dns:`,
`status:` (`404`, `4xx`), `type:`, `title:`, `tech:`, `size:` (`577`, `6.8KB`) and `date:`
(`2026`, `2026-12`, `2026-12-28`). Limits: 200 characters, 8 words, 5 seconds.

`tech:` matches the name, version or category of a technology (`tech:nginx`, `tech:cms`).
Categories are only searched with the prefix.

Gathered URLs are searched the same way, with the prefixes `host:`, `url:`, `status:`,
`type:`, `size:` and `date:`, but short words also match anywhere.

The indexes behind the target search are at the end of `db/schema.sql`.

## Export

**Export** on the Targets and Gathered URLs pages saves the rows shown, in their current order, as CSV with
the columns you select. DNS Data and Technologies hold all entries, one per line. Text that a spreadsheet
would run as a formula gets a leading `'`. Raw responses are not exported.

## Background probing

The server probes every target that has no rows in `dns_records` or `http_probes`:
right after it is added, at startup, and in a scan every minute.

- **DNS:** A, AAAA, CNAME, MX, NS, TXT, SOA and CAA, one row per value.
- **HTTP:** `GET /` over HTTPS, falling back to HTTP. Up to 10 redirects are
  followed, including to other hosts, and the final response is recorded. If a
  redirect fails, the redirect itself is recorded. The page title is stored for HTML
  responses. The headers of each redirect and the final response (body up to 10 MB)
  are saved in `data/responses/`.
- **Technologies:** after a successful HTTP probe, the final response is matched against
  the Wappalyzer fingerprints in
  [wappalyzergo](https://github.com/projectdiscovery/wappalyzergo) and saved in
  `technologies`. This sends no extra requests and does not run JavaScript.

The HTTP result and its technologies are saved together or not at all. Up to 10 DNS and
10 HTTP probes run at once. HTTPS is tried a second time before falling back to HTTP,
unless the first attempt timed out (15 seconds).

A target that does not resolve or respond gets no row and is retried after an hour,
or when the server restarts. Failures are written to the server log.

## Pages

| Path | Page |
| --- | --- |
| `/` | Home |
| `/targets` | Targets |
| `/urls` | Gathered URLs |
| `/services` | Scanned Services (empty so far) |
| `/profile` | Profile Settings: API key and password |

The frontend picks the page (`App.jsx`); the server answers every path that is neither
a file nor under `/api/` with `index.html`.

## API

| Endpoint | Purpose |
| --- | --- |
| `GET /api/auth/setup` | Whether the setup is `required` |
| `POST /api/auth/setup` | Create the first account and log in |
| `POST /api/auth/login` | Log in |
| `POST /api/auth/logout` | Log out |
| `GET /api/auth/me` | The logged-in `username` |
| `GET /api/auth/api-key` | The user's `api_key`, empty if there is none |
| `POST /api/auth/api-key` | Replace the API key and return the new one |
| `POST /api/auth/password` | Change the password |
| `GET /api/targets` | List and search targets |
| `POST /api/targets` | Add a target |
| `DELETE /api/targets/{hostname}` | Remove a target |
| `GET /api/targets/{hostname}/response` | Saved raw response |
| `GET /api/urls` | List and search gathered URLs |
| `POST /api/urls` | Check and save URLs |
| `DELETE /api/urls/{id}` | Remove a URL |
| `GET /api/urls/{id}/response` | Saved raw response |
| `GET /api/urls/hostnames` | List the hostnames with gathered URLs |

Conventions:

- Paths name a resource in the plural, then one item of it, then what belongs to it. Names
  in JSON and query parameters are `snake_case`.
- Every endpoint except setup, login and logout needs the session cookie from login or an
  API key, and returns 401 without one.
- Lists return their entries as `items`. Their searches take `q` and `tz`, the timezone of
  the dates in `q` (e.g. `Asia/Jakarta`, default UTC).
- `limit` is the number of entries per page: 100 (default), 500 or 1000.
- Removing returns 204, or 404 if there is nothing to remove. Raw responses are plain text.
- Errors are returned as `{"error": "message"}`, with 400 for malformed JSON or query
  parameters, 422 for values that cannot be saved, 404 and 405 for unknown paths and methods, and 500 for database errors.

### Authentication

Scripts can use the API key from Profile Settings instead of logging in. It has the same
access as its user, and stays valid until it is regenerated, also when the password changes:

```sh
curl -H "Authorization: Bearer $API_KEY" http://localhost:8080/api/targets
```

`POST /api/auth/login` takes `{"username": "...", "password": "..."}`, sets the session
cookie and returns the `username`.

`POST /api/auth/setup` takes and does the same for the first account, and returns 201. Once
there is a user, it returns 409.

`POST /api/auth/password` takes `{"current_password": "...", "new_password": "..."}` and
returns 204 with a new session cookie; the user's other sessions end. It returns 422 if the
current password is wrong or the new one is invalid. Attempts are limited like logins.

### Targets

`GET /api/targets` returns targets with their DNS records, technologies and latest HTTP
probe, the newest first; the table sorts the rows of a page in the browser. If
there is a next page, pass `next_cursor` back as `cursor`.

`POST /api/targets` takes `{"hostname": "app.example.com"}` and returns 201 with
`hostname`, `root_domain` and `created_at`, 409 if the target exists, or 422 if the
hostname is invalid.

Removing a target also removes its DNS records, HTTP probes, technologies and saved
responses.

### Gathered URLs

`GET /api/urls` returns one `page` of URLs (counted from 0), and `has_more` if another
page follows. `hostname` limits them to one hostname. `sort` is `hostname`, `url`,
`status_code`, `content_type`, `response_size_bytes` or `created_at` (default), and
`order` is `asc` or `desc` (default).

`GET /api/urls/hostnames` is paged the same way. It returns each hostname with its URL
count, distinct content types and status codes, and latest scan, which also sets the
order. `q` limits them to hostnames containing it.

`POST /api/urls` takes 1 to 100 URLs, as in
`["https://example.com/page-1", "https://example.org/page-2"]`. It returns 200 with one
`{"url", "status", "error"}` per URL, in the same order, once all are processed.

Each submitted URL is requested along with a random path next to it (`/page` and
`/page{random}`), following redirects. If the final responses have the same status code,
Content-Type and body, the URL is not saved. Raw responses are saved in
`data/responses/urls/`.

When a URL is stored, its hostname is added to the targets in the background if it is not
one yet, and probed like any other. IP addresses are skipped. A removed target comes back
only when another new URL of its hostname is stored.

| URL status | Meaning |
| --- | --- |
| `stored` | Saved |
| `duplicate` | Already saved before |
| `filtered` | Same response as the random path |
| `failed` | Invalid URL, failed request or database error; see `error` |

## Test

```sh
cd backend && go test ./...
```

The database tests are skipped unless `TEST_DATABASE_URL` names a PostgreSQL server, as a
user that may create databases. Each test creates its own database there and drops it
afterwards; the one in the URL is not changed.

```sh
docker run -d --rm --name recondeck-test -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=test postgres:16-alpine
TEST_DATABASE_URL=postgres://postgres:test@127.0.0.1:55432/postgres go test ./...
docker stop recondeck-test
```
