# Deployment

This guide sets up ReconDeck on one Linux server, with systemd and a reverse proxy for HTTPS.
To try it on your own computer, the [quick start](../README.md#quick-start) is enough.

- [Requirements](#requirements)
- [Install](#install)
- [Accounts](#accounts)
- [Update](#update)
- [Back up and restore](#back-up-and-restore)
- [Configuration](#configuration)
- [Security](#security)
- [Troubleshooting](#troubleshooting)

## Requirements

- Docker with Compose, for PostgreSQL 16
- Go 1.21 or later, which downloads the version in `backend/go.mod` by itself
- Node 22 or later, only to build the UI
- A domain name that points to the server, for HTTPS

The commands run as the user who owns the installation and may use Docker. The guide calls
this user `recondeck` and installs to `/opt/recondeck`. Choose the folder for good: the
database stores absolute paths to the saved responses.

## Install

### 1. Get the code

```sh
sudo install -d -o "$USER" /opt/recondeck
git clone <repository URL> /opt/recondeck
cd /opt/recondeck
```

### 2. Configure

This creates `.env` with a random database password. Git ignores the file.

```sh
password=$(openssl rand -hex 24)
(umask 077; cat > .env <<END
POSTGRES_PASSWORD=$password
DATABASE_URL=postgres://recondeck:$password@127.0.0.1:5432/recondeck
ADDR=127.0.0.1:8080
END
)
```

The Compose file has a fixed password for development. Override it with the one in `.env`,
and let the database start with the server:

```sh
cat > docker-compose.override.yml <<'END'
services:
  db:
    restart: unless-stopped
    environment:
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:?set in .env}
END
```

Do this before the first start: PostgreSQL only reads the password when it creates the
database.

### 3. Start the database and build

```sh
docker compose up -d --wait      # applies db/schema.sql on the first start
(cd frontend && npm ci && npm run build)
(cd backend && CGO_ENABLED=0 go build -o recondeck .)
```

### 4. Run it as a service

Create `/etc/systemd/system/recondeck.service`, with your own user name:

```ini
[Unit]
Description=ReconDeck
After=network-online.target docker.service
Wants=network-online.target

[Service]
User=recondeck
WorkingDirectory=/opt/recondeck/backend
EnvironmentFile=/opt/recondeck/.env
ExecStart=/opt/recondeck/backend/recondeck
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
```

`WorkingDirectory` matters: the server finds `../frontend/dist` and `../data` from there.

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now recondeck
curl http://127.0.0.1:8080/api/auth/setup      # {"required":true}
```

### 5. Create the first account

Do this before the server can be reached from outside: until there is an account, anyone who
opens the app can create it. From your own computer, open a tunnel, then go to
http://localhost:8080:

```sh
ssh -L 8080:127.0.0.1:8080 your-server
```

Or create it on the server, see [Accounts](#accounts).

### 6. Add HTTPS

The server speaks plain HTTP, so put a reverse proxy in front of it. It has to keep the
`Host` header, set `X-Forwarded-Proto`, and allow requests of up to 6 minutes, which large
URL submissions can take.

[Caddy](https://caddyserver.com) does this by default, and gets a certificate by itself:

```caddyfile
recondeck.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

For nginx, inside a `server` block that has a certificate:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_read_timeout 370s;
}
```

A CDN or tunnel in front can have a shorter time limit of its own. If large submissions fail
there, submit fewer URLs at a time.

## Accounts

This creates an account, or changes the password of an existing one, which also ends its
sessions:

```sh
cd /opt/recondeck
(set -a; . ./.env; cd backend; ./recondeck set-password <username>)
```

Such an account has no API key until its user generates one in **Profile Settings**.

To remove an account:

```sh
docker compose exec db psql -U recondeck -c "DELETE FROM users WHERE username = '<username>'"
```

Removing the last account brings back the public setup page.

To log everyone out, delete `data/session.key` and restart the server. API keys keep working.

## Update

[Back up](#back-up-and-restore) first, then see whether the schema changes:

```sh
cd /opt/recondeck
git fetch
git diff HEAD origin/main -- db/schema.sql
```

Changes to `db/schema.sql` are **not** applied to an existing database. If there are any,
apply the matching `ALTER` or `CREATE` statements yourself, in
`docker compose exec db psql -U recondeck`. Then:

```sh
git rev-parse --short HEAD       # note it, in case you want to go back
git merge --ff-only origin/main
(cd frontend && npm ci && npm run build)
(cd backend && CGO_ENABLED=0 go build -o recondeck .)
sudo systemctl restart recondeck
```

To go back, run `git switch --detach <commit>`, then build and restart the same way. Return
with `git switch main`.

## Back up and restore

There are two things to back up: the database, and `data/` with the saved responses and the
session key. Both are sensitive, so keep them private.

```sh
cd /opt/recondeck
umask 077
mkdir -p ~/recondeck-backups
docker compose exec -T db pg_dump -U recondeck -Fc recondeck > ~/recondeck-backups/db-$(date +%F).dump
tar -czf ~/recondeck-backups/data-$(date +%F).tar.gz data
```

Restoring replaces what is in the database:

```sh
sudo systemctl stop recondeck
docker compose exec -T db pg_restore -U recondeck -d recondeck --clean --if-exists < ~/recondeck-backups/db-<date>.dump
tar -xzf ~/recondeck-backups/data-<date>.tar.gz
sudo systemctl start recondeck
```

## Configuration

| Variable | Default | Meaning |
| --- | --- | --- |
| `ADDR` | `0.0.0.0:8080` | Address and port to listen on |
| `DATABASE_URL` | The development database in `docker-compose.yml` | PostgreSQL connection |

DNS lookups use the first nameserver in `/etc/resolv.conf`.

## Security

- **Keep `ADDR` on `127.0.0.1`**, so that the server is only reachable through the proxy. On
  plain HTTP, passwords, cookies and API keys can be read on the way.
- **Only give accounts to people you trust.** All accounts see and change the same data. The
  server also requests any URL they submit, including addresses in its own network.
- **Behind a proxy, everyone shares one login limit**, because all requests come from the
  proxy's address. After 10 failed logins, nobody can log in for up to 15 minutes; existing
  sessions and API keys keep working. Limit access or requests in the proxy if that is a
  concern.
- **If an API key leaks, regenerate it** in Profile Settings. Changing the password does not
  revoke it.

## Troubleshooting

```sh
journalctl -u recondeck -f       # server log, including failed probes
docker compose logs db           # database log
```

| Problem | Cause |
| --- | --- |
| `frontend build not found` | The UI is not built, or the server does not run in `backend/` |
| `database connection` error | The database is not running, or its password is not the one in `DATABASE_URL` |
| `data/session.key is damaged` | Delete the file and restart; everyone has to log in again |
| Submitting many URLs fails after a minute or two | A time limit in the proxy, see [Add HTTPS](#6-add-https) |
| A target stays without data | It did not resolve or respond; it is retried after an hour, or when the server restarts |
