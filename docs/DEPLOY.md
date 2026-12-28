# Deployment

ReconDeck runs as two containers on one server: `app`, which serves the UI and the API, and
`db`, a PostgreSQL database. A reverse proxy in front adds HTTPS.

- [Requirements](#requirements)
- [Install](#install)
- [Start and stop](#start-and-stop)
- [Accounts](#accounts)
- [Update](#update)
- [Data and backups](#data-and-backups)
- [Configuration](#configuration)
- [Security](#security)
- [Logs and troubleshooting](#logs-and-troubleshooting)

## Requirements

- Docker with Compose 2.20 or later, started at boot (`sudo systemctl enable docker`)
- A domain name that points to the server, for HTTPS

Nothing else is needed: Go and Node are only used inside the image build.

## Install

### 1. Get the code

```sh
git clone <repository URL> recondeck
cd recondeck
```

All further commands run in this folder. Keep its name: Compose names the containers and
volumes after it.

### 2. Configure

This creates `.env` with a random database password. Git ignores the file.

```sh
(umask 077; cp .env.example .env)
sed -i "s/^POSTGRES_PASSWORD=.*/POSTGRES_PASSWORD=$(openssl rand -hex 24)/" .env
```

See [Configuration](#configuration) for the other settings.

### 3. Start

```sh
docker compose up -d --wait
curl http://127.0.0.1:8080/api/auth/setup      # {"required":true}
```

The first start builds the image and creates the database tables.

### 4. Create the first account

Do this before the server can be reached from outside: until there is an account, anyone who
opens the app can create it. From your own computer, open a tunnel, then go to
http://localhost:8080:

```sh
ssh -L 8080:127.0.0.1:8080 your-server
```

Or create it on the server, see [Accounts](#accounts).

### 5. Add HTTPS

The app speaks plain HTTP, so put a reverse proxy in front of it. It has to keep the `Host`
header, set `X-Forwarded-Proto`, and allow requests of up to 6 minutes, which large URL
submissions can take.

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

## Start and stop

| Command | Purpose |
| --- | --- |
| `docker compose up -d` | Start, and apply changes to `.env` |
| `docker compose stop` | Stop until the next `up` |
| `docker compose restart app` | Restart the app |
| `docker compose down` | Stop and remove the containers; the data stays |

The containers start again by themselves after a crash and when the server reboots, unless
you stopped them.

## Accounts

This creates an account, or changes the password of an existing one, which also ends its
sessions:

```sh
docker compose exec app ./recondeck set-password <username>
```

Such an account has no API key until its user generates one in **Profile Settings**.

To remove an account:

```sh
docker compose exec db psql -U recondeck -c "DELETE FROM users WHERE username = '<username>'"
```

Removing the last account brings back the public setup page.

To log everyone out, delete the session key. API keys keep working.

```sh
docker compose exec app rm /app/data/session.key
docker compose restart app
```

## Update

[Back up](#data-and-backups) first, then see whether the schema changes:

```sh
git fetch
git diff HEAD origin/main -- db/schema.sql
```

Changes to `db/schema.sql` are **not** applied to an existing database. If there are any,
apply the matching `ALTER` or `CREATE` statements yourself, in
`docker compose exec db psql -U recondeck`. Then rebuild:

```sh
git rev-parse --short HEAD       # note it, in case you want to go back
git merge --ff-only origin/main
docker compose up -d --build --wait
```

The old container keeps running while the new image is built. To go back, run
`git switch --detach <commit>` and the last command again. Return with `git switch main`.

To also get security updates of the base images:

```sh
docker compose pull db
docker compose build --pull app
docker compose up -d --wait
docker image prune               # removes old, unused images
```

PostgreSQL stays on version 16. A newer major version cannot read the existing volume; it
needs a backup from the old version, restored into a new volume.

## Data and backups

| Volume | Contents |
| --- | --- |
| `db-data` | The database |
| `app-data` | Saved responses and the session key |

Both survive updates, reboots and `docker compose down`. `docker compose down -v`
**deletes them**.

Back up both, along with `.env`. The backups are sensitive, so keep them private, and copy
them to another machine.

```sh
umask 077
mkdir -p ~/recondeck-backups
docker compose exec -T db pg_dump -U recondeck -Fc recondeck > ~/recondeck-backups/db-$(date +%F).dump
docker compose exec -T app tar -czf - -C /app data > ~/recondeck-backups/data-$(date +%F).tar.gz
```

To restore, also on a new server after `docker compose up -d --wait`. This replaces what is
in the database:

```sh
docker compose stop app
docker compose exec -T db pg_restore -U recondeck -d recondeck --clean --if-exists < ~/recondeck-backups/db-<date>.dump
docker compose run --rm -T --no-deps app tar -xzf - -C /app < ~/recondeck-backups/data-<date>.tar.gz
docker compose up -d --wait
```

## Configuration

These go in `.env`. Run `docker compose up -d` after changing them.

| Variable | Default | Meaning |
| --- | --- | --- |
| `POSTGRES_PASSWORD` | Required | Database password |
| `ADDR` | `127.0.0.1:8080` | Address and port of the app on the server |
| `DB_PORT` | `5432` | Port of the database, only reachable from the server itself |

PostgreSQL only reads `POSTGRES_PASSWORD` when it creates the database. To change it later,
run `docker compose exec db psql -U recondeck -c '\password'`, then set the same one in `.env`
and run `docker compose up -d`.

## Security

- **Keep `ADDR` on `127.0.0.1`**, so that the app is only reachable through the proxy. On
  plain HTTP, passwords, cookies and API keys can be read on the way. Docker also opens
  published ports past firewalls such as ufw.
- **Only give accounts to people you trust.** All accounts see and change the same data. The
  server also requests any URL they submit, including addresses in its own network.
- **Behind a proxy, everyone shares one login limit**, because all requests come from the
  same address. After 10 failed logins, nobody can log in for up to 15 minutes; existing
  sessions and API keys keep working. Limit access or requests in the proxy if that is a
  concern.
- **If an API key leaks, regenerate it** in Profile Settings. Changing the password does not
  revoke it.

## Logs and troubleshooting

```sh
docker compose ps                # both containers should be healthy
docker compose logs -f app       # server log, including failed probes
docker compose logs db           # database log
```

| Problem | Cause |
| --- | --- |
| `set it` error about `POSTGRES_PASSWORD` | `.env` is missing, or the password in it is empty |
| `port is already allocated` or `address already in use` | Another program uses the port; change `ADDR` or `DB_PORT` |
| `password authentication failed` | The password in `.env` is not the one the database was created with, see [Configuration](#configuration) |
| `relation "users" does not exist` | The first start was interrupted while it created the tables. If there is no data yet, run `docker compose down -v` and start again |
| `session.key is damaged` | Delete the file as in [Accounts](#accounts); everyone has to log in again |
| Submitting many URLs fails after a minute or two | A time limit in the proxy, see [Add HTTPS](#5-add-https) |
| A target stays without data | It did not resolve or respond; it is retried after an hour, or when the app restarts |
