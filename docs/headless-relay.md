# Headless Sign-In & Scoped Relay Guide (ChatGPT Dots, Claude Duet, VPS, Cloudflare)

## Why a Scoped Relay instead of `xteink login --device-code`?

XT-Cloud (`api-prod.xteink.cc` / `api-prod.xteink.cn`) does **not** officially support OAuth 2.0 Device Authorization (RFC 8628) or third-party CLI client registration:
- `/.well-known/oauth-authorization-server` and `/.well-known/openid-configuration` return `404` on both regions.
- XT-Cloud only supports first-party `/auth/login` (email/phone + password) and first-party web Google/Apple sign-in bound to `https://xtcloud.xteink.com`.

To let a cloud AI assistant (**ChatGPT Dots**, **Claude Duet**, **OpenClaw**, **Hermes**) send EPUBs or URLs to your X4 Pro from your phone while your Mac is asleep — **without ever exposing your XT-Cloud password or JWT to the assistant** — `xteink-cli` provides a **strictly scoped headless relay** in two interchangeable deployment flavors:

1. **Serverless Cloudflare Worker** ([deploy/cloudflare-worker/](../deploy/cloudflare-worker/)) — zero VPS to maintain, free tier, encrypted Cloudflare Workers Secrets.
2. **Self-hosted Go Relay (`xteink relay serve`)** — runs on any VPS, Raspberry Pi, or Docker box behind **Cloudflare Tunnel (`cloudflared`)** or Caddy, keeping your XT-Cloud JWT strictly on your own hardware.

Both expose the **exact same least-privilege surface**:
- **Pinned to ONE reader** (`ALLOWED_DEVICE_ID` / `--device`).
- **Allowlisted actions only:**
  - `POST /v1/send/file` (allowlisted extensions `.epub,.txt,.xtcz`, size-capped)
  - `POST /v1/send/url` (public `http`/`https` URLs only; loopback/private/link-local SSRF blocked)
  - `GET /v1/tasks` & `GET /v1/tasks/{task_id}` (delivery status only, internal OSS URLs stripped)
  - `POST /mcp` (Streamable HTTP Remote MCP exposing **only** `send_url`, `send_book`, and `list_tasks` — **no `login`, `whoami`, `list_devices`, `get_bookmarks`, or `cancel_task`**)

---

## Fail-Closed Credential Storage

`xteink-cli` refuses to fall back to plaintext credential files when no secure store is available. Supported secure stores:

1. **OS Keyring** (macOS Keychain, Linux Secret Service / `libsecret`, Windows Credential Manager)
2. **Managed secret directory** (`systemd` `CREDENTIALS_DIRECTORY` via `LoadCredentialEncrypted=`, or `XTEINK_SECRET_DIR` mounted on `tmpfs` / Vault Agent / Kubernetes Secrets)
3. **Ephemeral secret injection** (`XTEINK_TOKEN` for XT-Cloud, `XTEINK_RELAY_TOKEN` for relay clients)

If none of these is configured or accessible, `xteink login` and `xteink relay login` exit with code `4` (`secure_storage_unavailable`) and write nothing to disk.

---

## Option A: Serverless Cloudflare Worker (No VPS Needed)

See [deploy/cloudflare-worker/README.md](../deploy/cloudflare-worker/README.md) for the full walk-through. Summary:

1. **Mint a scoped relay token & hash on your laptop:**
   ```bash
   xteink relay token create --name duet --device <YOUR_DEVICE_ID> --ttl 720h --show-hash
   ```
   Save the raw `xtr_...` token into your AI assistant’s secret store (never paste into chat).
2. **Deploy the Worker & set encrypted Cloudflare Secrets:**
   ```bash
   cd deploy/cloudflare-worker
   npx wrangler deploy
   npx wrangler secret put ALLOWED_DEVICE_ID
   npx wrangler secret put RELAY_TOKEN_HASH
   npx wrangler secret put XT_TOKEN
   ```
3. **Optional edge hardening:** Place a **Cloudflare Access** policy requiring a Service Token (`CF-Access-Client-Id` / `CF-Access-Client-Secret`) in front of your custom route.

---

## Option B: Self-Hosted VPS (`xteink relay serve` + Cloudflare Tunnel)

1. **SSH privately into your VPS** and store your XT-Cloud session using `systemd-creds` (or OS keyring):
   - See [deploy/systemd/xteink-relay.service](../deploy/systemd/xteink-relay.service) for a hardened unit with `LoadCredentialEncrypted=`.
2. **Mint a scoped relay token on the VPS:**
   ```bash
   xteink relay token create --name dots --device <YOUR_DEVICE_ID> --ttl 720h
   ```
   Only the SHA-256 hash is stored in `relay-tokens.json`; the raw `xtr_...` token is shown once.
3. **Start the localhost relay:**
   ```bash
   xteink relay serve --listen 127.0.0.1:18766 --device <YOUR_DEVICE_ID> --allow-ext epub,txt,xtcz --max-mb 50 --rpm 20
   ```
4. **Expose via Cloudflare Tunnel (`cloudflared`)** with zero open inbound ports:
   ```yaml
   # ~/.cloudflared/config.yml (on your VPS)
   ingress:
     - hostname: xteink.your-domain.example
       service: http://127.0.0.1:18766
     - service: http_status:404
   ```

---

## Connecting Your Cloud Assistant

### Remote MCP (ChatGPT Dots / Claude Duet / MCP HTTP clients)

Point the connector at:
- **URL:** `https://xteink.your-domain.example/mcp`
- **Header:** `Authorization: Bearer <xtr_...>` *(plus `CF-Access-Client-Id` / `CF-Access-Client-Secret` if Cloudflare Access is enabled)*

### Cloud CLI Client (`--relay`)

```bash
# Store the scoped relay token in the host's secure store (never in flags/chat):
xteink relay login --url https://xteink.your-domain.example --token -

# Send EPUB or URL and check delivery status:
xteink send ./essay.epub --relay https://xteink.your-domain.example --json
xteink send --url 'https://example.com/essay' --relay https://xteink.your-domain.example --json
xteink tasks --relay https://xteink.your-domain.example --json
```

If Cloudflare Access is enabled, set `XTEINK_CF_ACCESS_CLIENT_ID` and `XTEINK_CF_ACCESS_CLIENT_SECRET` via your assistant’s secret manager.

---

## Revocation & Session Expiry

| Scenario | Action |
| --- | --- |
| **Revoke one assistant immediately (VPS)** | `xteink relay token revoke <token-id-or-name>` (takes effect on the very next request; XT-Cloud session untouched) |
| **Revoke assistant immediately (Cloudflare Worker)** | `npx wrangler secret delete RELAY_TOKEN_HASH` (or rotate with a new hash) |
| **Revoke XT-Cloud access completely** | Run `xteink logout` on the VPS (and `npx wrangler secret delete XT_TOKEN` if using Worker), or reset your XT-Cloud password |
| **Upstream XT-Cloud JWT expires (~14 days)** | Relay returns `401 upstream_auth_expired` (exit code `4`) without leaking secrets; SSH in and run `xteink login` (or update `XT_TOKEN` in Worker Secrets) |
| **Remove relay token from an assistant host** | `xteink relay logout` |
