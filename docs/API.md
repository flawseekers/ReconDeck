# API

The API speaks JSON under `/api/`. The examples assume these variables:

```sh
export RECONDECK=http://localhost:8080
export API_KEY=...    # from Profile Settings
```

- [Authentication](#authentication)
- [Conventions](#conventions)
- [Targets](#targets)
- [Gathered URLs](#gathered-urls)
- [Account](#account)

## Authentication

Send the API key from **Profile Settings** as a bearer token:

```sh
curl -H "Authorization: Bearer $API_KEY" "$RECONDECK/api/auth/me"
```

```json
{"username":"admin"}
```

The key has the same access as its user. It does not expire, and changing the password does
not revoke it; regenerating it does. An account created on the command line has no key
until you generate one.

The web UI uses a session cookie instead, which every endpoint accepts too. If a request has
a bearer token, only the token counts. Without a valid key or session, the API returns 401.

## Conventions

**Errors** have a message for people to read:

```json
{"error":"enter a valid hostname, e.g. app.example.com"}
```

| Status | Meaning |
| --- | --- |
| 400 | Malformed JSON, body too large, or invalid query parameter |
| 401 | No valid API key or session, or a failed login |
| 403 | Request from another website in a browser (plain text, not JSON) |
| 404 | Unknown path, or nothing there |
| 405 | Method not allowed |
| 409 | Already exists |
| 422 | The values cannot be accepted |
| 429 | Too many failed password attempts |
| 500 | Server or database error |
| 503 | A target search took longer than 5 seconds |

**Lists** return their entries as `items` and take these query parameters:

| Parameter | Meaning |
| --- | --- |
| `limit` | Entries per page: 100 (default), 500 or 1000 |
| `q` | Search, see [Search](../README.md#search) |
| `tz` | Timezone of the dates in `q`, such as `Asia/Jakarta`; UTC by default |

**Values** that are unknown are `null`. Times are in UTC.

**Raw responses** are plain text: the headers of each redirect, then the final response.
They support `Range` requests.

## Targets

| Endpoint | Purpose |
| --- | --- |
| `GET /api/targets` | List and search targets |
| `POST /api/targets` | Add a target |
| `DELETE /api/targets/{hostname}` | Remove a target |
| `GET /api/targets/{hostname}/response` | Raw response of its latest HTTP probe |

### List targets

```sh
curl -G -H "Authorization: Bearer $API_KEY" "$RECONDECK/api/targets" \
  --data-urlencode "q=tech:nginx status:2xx"
```

```json
{
  "items": [
    {
      "hostname": "app.example.com",
      "root_domain": "example.com",
      "created_at": "2026-12-28T13:26:00.123456Z",
      "dns_records": [{"type": "A", "value": "192.0.2.1"}],
      "technologies": [{"name": "Nginx", "version": "1.18.0", "category": "Web servers"}],
      "status_code": 200,
      "content_type": "text/html",
      "title": "Example",
      "response_size_bytes": 6947,
      "has_response": true
    }
  ],
  "next_cursor": "2026-12-28 13:26:00.123456|app.example.com"
}
```

The newest targets come first. `next_cursor` is only there if another page follows; pass it
back, URL-encoded, as `cursor`:

```sh
curl -G -H "Authorization: Bearer $API_KEY" "$RECONDECK/api/targets" \
  --data-urlencode "cursor=2026-12-28 13:26:00.123456|app.example.com"
```

A target that has not been probed yet has empty `dns_records` and `technologies`, and `null`
for the HTTP fields.

### Add a target

```sh
curl -X POST -H "Authorization: Bearer $API_KEY" "$RECONDECK/api/targets" \
  -d '{"hostname": "app.example.com"}'
```

Returns 201, and probes the target in the background:

```json
{"hostname":"app.example.com","root_domain":"example.com","created_at":"2026-12-28T13:26:00.123456Z"}
```

Returns 409 if the target exists, and 422 if the hostname is invalid. IP addresses, ports
and URLs are not hostnames.

### Remove a target

```sh
curl -X DELETE -H "Authorization: Bearer $API_KEY" "$RECONDECK/api/targets/app.example.com"
```

Returns 204. This also removes the target's DNS records, HTTP probes, technologies and saved
responses, but not its gathered URLs.

## Gathered URLs

| Endpoint | Purpose |
| --- | --- |
| `GET /api/urls` | List and search URLs |
| `POST /api/urls` | Check and save URLs |
| `DELETE /api/urls/{id}` | Remove a URL and its saved response |
| `GET /api/urls/{id}/response` | Raw response |
| `GET /api/urls/hostnames` | List the hostnames with gathered URLs |

### Submit URLs

The body is an array of 1 to 100 URLs:

```sh
curl -X POST -H "Authorization: Bearer $API_KEY" "$RECONDECK/api/urls" \
  -d '["https://app.example.com/login", "https://app.example.com/missing"]'
```

Returns 200 with one result per URL, in the same order:

```json
[
  {"url":"https://app.example.com/login","status":"stored"},
  {"url":"https://app.example.com/missing","status":"filtered"}
]
```

| Status | Meaning |
| --- | --- |
| `stored` | Saved |
| `duplicate` | Already saved before |
| `filtered` | Same response as a random path next to it |
| `failed` | Invalid URL, failed request or database error; see `error` |

The response comes once all URLs are processed, which takes up to 6 minutes if none of them
respond. Set the timeout of your client accordingly: disconnecting stops the URLs that are
still being processed, while those already stored stay.

The hostnames of stored URLs are added to the targets in the background.

To submit a file with one URL per line, in batches of 100:

```sh
split -l 100 urls.txt batch-
for batch in batch-*; do
  jq -Rn '[inputs | select(. != "")]' "$batch" |
    curl -X POST -H "Authorization: Bearer $API_KEY" "$RECONDECK/api/urls" -d @-
done
```

### List URLs

```sh
curl -G -H "Authorization: Bearer $API_KEY" "$RECONDECK/api/urls" \
  -d hostname=app.example.com -d sort=status_code -d order=asc
```

```json
{
  "items": [
    {
      "id": "6f1c9c4e-3f0b-4c58-9d0e-0c4f5a1b2c3d",
      "hostname": "app.example.com",
      "url": "https://app.example.com/login",
      "status_code": 200,
      "content_type": "text/html",
      "response_size_bytes": 6947,
      "created_at": "2026-12-28T13:26:00.123456Z",
      "raw_response_path": "/opt/recondeck/data/responses/urls/app.example.com/ABC.http"
    }
  ],
  "has_more": false
}
```

Besides those of all lists, it takes these parameters:

| Parameter | Meaning |
| --- | --- |
| `hostname` | Only URLs of exactly this hostname |
| `sort` | `hostname`, `url`, `status_code`, `content_type`, `response_size_bytes` or `created_at` (default) |
| `order` | `asc` or `desc` (default) |
| `page` | Page number, counted from 0; `has_more` says whether another one follows |

### List hostnames

`GET /api/urls/hostnames` takes `limit`, `page` and `q`, which here is just a part of the
hostname. The most recently scanned hostnames come first.

```json
{
  "items": [
    {
      "hostname": "app.example.com",
      "url_count": 12,
      "content_types": ["application/json", "text/html"],
      "status_codes": [200, 403],
      "last_scanned": "2026-12-28T13:26:00.123456Z"
    }
  ],
  "has_more": false
}
```

## Account

| Endpoint | Purpose |
| --- | --- |
| `GET /api/auth/me` | The `username` of the API key or session |
| `GET /api/auth/api-key` | The user's `api_key`, empty if there is none |
| `POST /api/auth/api-key` | Replace the API key and return the new `api_key` |
| `POST /api/auth/password` | Change the password |

The old key stops working as soon as it is replaced.

`POST /api/auth/password` takes `{"current_password": "...", "new_password": "..."}`. It
returns 204 with a new session cookie, and ends the user's other sessions. It returns 422 if
the current password is wrong or the new one does not have 12 to 72 characters.

### Used by the web UI

These need no authentication:

| Endpoint | Purpose |
| --- | --- |
| `GET /api/auth/setup` | Whether the first account is still `required` |
| `POST /api/auth/setup` | Create the first account and log in; 409 once there is one |
| `POST /api/auth/login` | Log in |
| `POST /api/auth/logout` | Delete the session cookie |

Setup and login take `{"username": "...", "password": "..."}`, set the session cookie and
return the `username`. After 10 failed attempts to log in or change a password, a client
gets 429 for up to 15 minutes.
