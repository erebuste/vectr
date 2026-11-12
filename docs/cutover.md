# Cutover checklist: Zipline → Vectr

Each step lists its commands. The README has the details. `<…>` marks a value you fill in.

## 0. Before you start (on the test server, port 8200)

- [ ] ShareX: two uploaders, each with its own config, upload. Then send a file over the size limit and expect a 413.
- [ ] Upload a WebP and a HEIC with "convert to PNG" turned on, and check that each comes out as PNG.
- [ ] Upload with "use file name" on, then download a file that keeps its original name.
- [ ] Run a background export, then restore it through Exports → Import.
- [ ] Zipline import dry run against a copy of the real Zipline. The report should match what you expect.

## 1. Get the code onto the server

The repo has no remote. Pick one:

```bash
# a) Add a private remote, then push and clone it
git remote add origin <git url> && git push -u origin main
ssh <server> 'git clone <git url> vectr'

# b) Or copy the checkout across
git bundle create vectr.bundle main && scp vectr.bundle <server>:
ssh <server> 'git clone vectr.bundle vectr'
```

## 2. Configure

```bash
cd vectr
cp .env.example .env
# POSTGRES_PASSWORD: long, letters and digits only    (openssl rand -hex 24)
# VECTR_ADMIN_USER / VECTR_ADMIN_PASSWORD: your real login
# VECTR_PORT=8201   # so it runs alongside Zipline during the move
chmod 600 .env
```

In `compose.yml`, mount Zipline's uploads read-only under `/import`:

```yaml
    volumes:
      - ./data:/data
      - <zipline uploads folder>:/import/zipline:ro
```

Restrict access to Vectr's port. Docker-published ports skip `ufw`, so a firewall rule alone won't keep it private. Do one of these:
- publish it as `"127.0.0.1:${VECTR_PORT:-8200}:8200"` if Nginx Proxy Manager runs on the host network; or
- put Vectr on Nginx Proxy Manager's Docker network and forward to `vectr:8200`.

Then narrow `VECTR_TRUSTED_PROXIES` to the proxy's address. Otherwise any machine on your LAN can fake `X-Forwarded-For` and dodge the sign-in throttle.

## 3. Start and check

```bash
docker compose up -d --build
curl http://localhost:8201/healthz
```

To sign in before the proxy is pointed at Vectr: `ssh -L 8201:localhost:8201 <server>`, then open `http://localhost:8201`.

## 4. Import Zipline

```bash
bash scripts/zipline-import.sh <zipline db container> <zipline uploads folder> <your username> --dry-run
bash scripts/zipline-import.sh <zipline db container> <zipline uploads folder> <your username>
curl -I http://localhost:8201/i/<an old name>        # check about five old links
```

Then stop uploading to Zipline and run the import once more to pick up anything new.

## 5. Proxy (Nginx Proxy Manager)

- [ ] Point the proxy host for `share.tagged.icu` and `i.tagged.icu` at Vectr. Add this to its Advanced tab:
  ```nginx
  client_max_body_size 10g;
  proxy_request_buffering off;
  proxy_read_timeout 300s;
  proxy_send_timeout 300s;
  ```
- [ ] Turn on SSL, Force SSL and HSTS.
- [ ] Open an old link on `https://i.tagged.icu`, sign in on `https://share.tagged.icu`, and upload from ShareX with the new config.

## 6. After

- [ ] Check Admin → Domains: the primary should be `https://i.tagged.icu`.
- [ ] Admin → Invites: delete any invites you don't need.
- [ ] Set up a nightly backup. It stops Vectr for a few seconds while it runs.
  ```cron
  30 4 * * * cd /path/to/vectr && mkdir -p backups && bash scripts/export.sh backups/vectr-$(date +\%F).tar.gz && find backups -name 'vectr-*.tar.gz' -mtime +14 -delete
  ```
  Copy the backups off the machine as well.
- [ ] Leave Zipline stopped but not removed for a couple of weeks. To roll back, point the proxy at Zipline again.
