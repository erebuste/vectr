# Cutover checklist: Zipline → Vectr

Each step lists its commands. The README has the details. `<…>` marks a value you fill in.

## 0. Before you start (on the test server, port 8200)

- [ ] ShareX: two uploaders, each with its own config, upload. Then send a file over the size limit and expect a 413.
- [ ] Upload a WebP and a HEIC with "convert to PNG" turned on, and check that each comes out as PNG.
- [ ] Upload with "use file name" on, then download a file that keeps its original name.
- [ ] Run a background export, then restore it through Exports → Import.
- [ ] Zipline import dry run against a copy of the real Zipline. The report should match what you expect.

## 1. Get the code and the image onto the server

The stack lives in `/opt/stacks/vectr` (Dockge's layout). The checkout supplies `compose.yml` and the scripts; the
program itself comes as an image that GitHub builds from `main` (`ghcr.io/erebuste/vectr`).

Read-only deploy key for the repo, as the user who runs Docker:

```bash
ssh-keygen -t ed25519 -N "" -C "vectr-deploy@$(hostname)" -f ~/.ssh/vectr_deploy
cat ~/.ssh/vectr_deploy.pub   # GitHub → erebuste/vectr → Settings → Deploy keys → Add (leave write access off)
cat >> ~/.ssh/config <<'EOF'
Host github-vectr
  HostName github.com
  User git
  IdentityFile ~/.ssh/vectr_deploy
  IdentitiesOnly yes
EOF
chmod 600 ~/.ssh/config ~/.ssh/vectr_deploy
ssh -T github-vectr           # accept GitHub's fingerprint; "does not provide shell access" is fine
```

Clone into the stack folder:

```bash
sudo mkdir -p /opt/stacks/vectr && sudo chown "$USER": /opt/stacks/vectr
git clone git@github-vectr:erebuste/vectr.git /opt/stacks/vectr
```

Sign in to the image registry once. Create a classic personal access token with only `read:packages`
(GitHub → Settings → Developer settings → Personal access tokens → Tokens (classic)):

```bash
echo <token> | docker login ghcr.io -u erebuste --password-stdin
```

## 2. Configure

```bash
cd /opt/stacks/vectr
cp .env.example .env
# POSTGRES_PASSWORD: long, letters and digits only    (openssl rand -hex 24)
# VECTR_ADMIN_USER / VECTR_ADMIN_PASSWORD: your real login
# VECTR_IMAGE=ghcr.io/erebuste/vectr:latest   # already set in .env.example
# VECTR_PORT=8201   # so it runs alongside Zipline during the move
chmod 600 .env
```

Keep this server's changes out of `compose.yml`, so `git pull` never conflicts: put them in `compose.override.yml`
next to it. Compose (and Dockge, which runs Compose) merges it automatically; git ignores it because it isn't in the repo.

Restrict access to Vectr's port. Docker-published ports skip `ufw`, so a firewall rule alone won't keep it private.
If Nginx Proxy Manager runs on the host network, publish it on loopback only:

```yaml
# /opt/stacks/vectr/compose.override.yml
services:
  vectr:
    ports: !override
      - "127.0.0.1:${VECTR_PORT:-8200}:8200"
    volumes:
      - <zipline uploads folder>:/import/zipline:ro   # only for the panel's Admin → Imports; the script mounts it itself
```

If Nginx Proxy Manager runs in Docker on a bridge network instead, drop `ports` (`ports: !reset []`), join its network
in the same file, and forward to `vectr:8200`. Check the merged result with `docker compose config`.

Then narrow `VECTR_TRUSTED_PROXIES` in `.env` to the proxy's address. Otherwise any machine on your LAN can fake
`X-Forwarded-For` and dodge the sign-in throttle.

## 3. Start and check

```bash
docker compose pull && docker compose up -d
curl http://localhost:8201/healthz
```

From now on, update with Dockge's Update button (or the same two commands). Don't edit the stack in Dockge's editor;
that rewrites `compose.yml`. Pull `compose.yml` and script changes with `git pull` when the README says so.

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
