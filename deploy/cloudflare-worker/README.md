# Serverless Cloudflare Worker Relay (No VPS Required)

Deploy your own private, scoped XT-Cloud relay on Cloudflare Workers’ free tier so cloud AI assistants (**ChatGPT Dots**, **Claude Duet**, etc.) can push EPUBs and URLs to your XTEINK reader while your Mac is asleep — without ever seeing your XT-Cloud password or JWT.

## 1. Mint a scoped relay token & hash locally

```bash
# Generates a random xtr_... token and prints its SHA-256 hash:
xteink relay token create --name duet --device <YOUR_DEVICE_ID> --ttl 720h --show-hash
```

Copy the raw `xtr_...` token into your AI assistant’s secret manager (never into chat), and keep the **SHA-256 hash** for step 3.

## 2. Deploy the Worker

```bash
cd deploy/cloudflare-worker
npx wrangler deploy
```

## 3. Store secrets in Cloudflare Workers Secrets (encrypted managed store)

```bash
npx wrangler secret put ALLOWED_DEVICE_ID        # e.g. 13800308_... (from `xteink devices`)
npx wrangler secret put RELAY_TOKEN_HASH         # SHA-256 hex from step 1 (comma-separated for multiple tokens)
npx wrangler secret put XT_TOKEN                 # Your XT-Cloud JWT (never committed to git)
# Optional:
npx wrangler secret put RELAY_TOKEN_EXPIRES_AT   # e.g. 2027-02-01T00:00:00Z
npx wrangler secret put XT_REGION                # cc (overseas) or cn (China)
```

## 4. Connect your assistant

- **ChatGPT Dots / Claude Duet (Remote MCP with built-in OAuth 2.1 + PKCE):**
  - Open **Plugins → Add → Add custom MCP server**
  - **Server URL:** `https://xteink-relay.<your-subdomain>.workers.dev/mcp`
  - **Authentication:** `OAuth` (no manual client ID needed; supports RFC 9728 / RFC 8414 / Dynamic Client Registration / PKCE S256)
  - When redirected to the Worker's approval page in your browser, paste your `xtr_...` token once and click **Approve**.
  - Exposed tools: `send_url`, `send_book`, `list_tasks` only.
- **CLI client mode:**
  ```bash
  xteink relay login --url https://xteink-relay.<your-subdomain>.workers.dev --token -
  xteink send ./book.epub --relay https://xteink-relay.<your-subdomain>.workers.dev
  xteink send --url 'https://example.com/essay' --relay https://xteink-relay.<your-subdomain>.workers.dev
  xteink tasks --relay https://xteink-relay.<your-subdomain>.workers.dev
  ```

## 5. Refresh or Revoke

- **Revoke the assistant immediately (revokes both direct AND OAuth tokens):** rotate `RELAY_TOKEN_HASH` (or `npx wrangler secret delete RELAY_TOKEN_HASH`).
- **Revoke XT-Cloud access:** `npx wrangler secret delete XT_TOKEN` and run `xteink logout`.
- **Refresh expired XT-Cloud JWT (~14 days):** sign in locally on your Mac (`xteink login`), then update `npx wrangler secret put XT_TOKEN`.
