/**
 * Scoped XT-Cloud Headless Relay for Cloudflare Workers
 * with built-in stateless OAuth 2.1 + PKCE (RFC 9728 / RFC 8414 / RFC 7591 / RFC 7636)
 * for ChatGPT Dots, Claude Duet, and any Remote MCP client.
 *
 * Exposes ONLY:
 *   - GET  /healthz
 *   - GET  /.well-known/oauth-protected-resource (and /mcp suffix)
 *   - GET  /.well-known/oauth-authorization-server (and openid-configuration)
 *   - POST /oauth/register
 *   - GET/POST /oauth/authorize
 *   - POST /oauth/token
 *   - POST /v1/send/file   (allowlisted e-book extensions, pinned device)
 *   - POST /v1/send/url    (public http/https URL, pinned device)
 *   - GET  /v1/tasks       & GET /v1/tasks/:id (delivery status for pinned device)
 *   - POST /mcp            (Streamable HTTP MCP: send_url, send_book, list_tasks ONLY)
 *
 * Secrets (configured via `wrangler secret put`, never in code or git):
 *   - XT_TOKEN                 (XT-Cloud Bearer JWT)
 *   - RELAY_TOKEN_HASH         (lowercase hex SHA-256 of your scoped relay token; also derives OAuth HMAC signing key,
 *                               so deleting or rotating RELAY_TOKEN_HASH immediately revokes ALL OAuth tokens too)
 *   - ALLOWED_DEVICE_ID        (pinned hardware device_id, e.g. 13800308_...)
 *   - ALLOWED_DEVICE_TYPE      (optional, default ESP32S3_X4_TL)
 *   - RELAY_TOKEN_EXPIRES_AT   (optional RFC3339 UTC expiry timestamp)
 *   - XT_REGION                (optional: "cc" or "cn", default "cc")
 */

const VERSION = "0.2.0";
const SUPPORTED_MCP_VERSIONS = new Set(["2024-11-05", "2025-03-26", "2025-06-18"]);

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    const origin = url.origin;

    if (request.method === "OPTIONS") {
      return new Response(null, { status: 204, headers: corsHeaders() });
    }

    if (url.pathname === "/healthz" && request.method === "GET") {
      return jsonResponse({ ok: true, data: { healthy: true, version: VERSION } }, 200);
    }

    // --- OAuth 2.1 Discovery & Authorization Endpoints (RFC 9728 / 8414 / 7591 / 7636) ---
    if (
      (url.pathname === "/.well-known/oauth-protected-resource" ||
        url.pathname === "/.well-known/oauth-protected-resource/mcp") &&
      request.method === "GET"
    ) {
      return jsonResponse(
        {
          resource: `${origin}/mcp`,
          authorization_servers: [origin],
          scopes_supported: ["send", "tasks:read"],
          bearer_methods_supported: ["header"],
        },
        200
      );
    }

    if (
      (url.pathname === "/.well-known/oauth-authorization-server" ||
        url.pathname === "/.well-known/openid-configuration") &&
      request.method === "GET"
    ) {
      return jsonResponse(
        {
          issuer: origin,
          authorization_endpoint: `${origin}/oauth/authorize`,
          token_endpoint: `${origin}/oauth/token`,
          registration_endpoint: `${origin}/oauth/register`,
          scopes_supported: ["send", "tasks:read"],
          response_types_supported: ["code"],
          response_modes_supported: ["query"],
          grant_types_supported: ["authorization_code", "refresh_token"],
          token_endpoint_auth_methods_supported: ["none", "client_secret_post"],
          code_challenge_methods_supported: ["S256"],
        },
        200
      );
    }

    if (url.pathname === "/oauth/register" && request.method === "POST") {
      return handleOAuthRegister(request, env);
    }
    if (url.pathname === "/oauth/authorize" && request.method === "GET") {
      return handleOAuthAuthorizeGet(url, env);
    }
    if (url.pathname === "/oauth/authorize" && request.method === "POST") {
      return handleOAuthAuthorizePost(request, env);
    }
    if (url.pathname === "/oauth/token" && request.method === "POST") {
      return handleOAuthToken(request, env);
    }

    // Streamable HTTP MCP session termination (stateless).
    if (url.pathname === "/mcp" && request.method === "DELETE") {
      return new Response(null, { status: 204, headers: corsHeaders() });
    }

    const allowedRoutes =
      (url.pathname === "/v1/send/file" && request.method === "POST") ||
      (url.pathname === "/v1/send/url" && request.method === "POST") ||
      (url.pathname === "/v1/tasks" && request.method === "GET") ||
      (url.pathname.startsWith("/v1/tasks/") && request.method === "GET") ||
      (url.pathname === "/mcp" && request.method === "POST");

    if (!allowedRoutes) {
      return errorResponse(404, "not_found", "endpoint not allowed on scoped relay");
    }

    const authErr = await verifyRelayAuth(request, env, origin);
    if (authErr) return authErr;

    if (!env.XT_TOKEN || !env.ALLOWED_DEVICE_ID) {
      return errorResponse(503, "relay_misconfigured", "relay secrets XT_TOKEN and ALLOWED_DEVICE_ID must be configured");
    }

    try {
      if (url.pathname === "/v1/send/file") return await handleSendFile(request, env);
      if (url.pathname === "/v1/send/url") return await handleSendURL(request, env);
      if (url.pathname === "/v1/tasks") return await handleListTasks(url, env);
      if (url.pathname.startsWith("/v1/tasks/")) {
        const taskId = decodeURIComponent(url.pathname.slice("/v1/tasks/".length));
        return await handleGetTask(taskId, env);
      }
      if (url.pathname === "/mcp") return await handleRemoteMCP(request, env);
      return errorResponse(404, "not_found", "endpoint not allowed on scoped relay");
    } catch (err) {
      if (err && err.code === "upstream_auth_expired") {
        return errorResponse(
          401,
          "upstream_auth_expired",
          "XT-Cloud session on relay expired; owner must update XT_TOKEN secret"
        );
      }
      return errorResponse(502, "upstream_error", err?.safeMessage || "upstream XT-Cloud request failed");
    }
  },
};

// ============================================================================
// Stateless OAuth 2.1 + PKCE Implementation (HMAC-SHA256 backed by RELAY_TOKEN_HASH)
// ============================================================================

async function handleOAuthRegister(request, env) {
  if (!env.RELAY_TOKEN_HASH) {
    return errorResponse(503, "relay_misconfigured", "RELAY_TOKEN_HASH secret is not configured");
  }
  const body = await request.json().catch(() => ({}));
  const rawUris = Array.isArray(body.redirect_uris) ? body.redirect_uris : [];
  const validUris = rawUris.filter(isAllowedRedirectURI);
  if (validUris.length === 0) {
    return jsonResponse({ error: "invalid_redirect_uri", error_description: "At least one valid HTTPS redirect_uri is required" }, 400);
  }
  const clientName = String(body.client_name || "MCP Client").slice(0, 80);
  const clientPayload = {
    t: "cli",
    n: clientName,
    u: validUris.slice(0, 8),
    iat: Math.floor(Date.now() / 1000),
  };
  const clientId = "xtc_" + (await signToken(env, clientPayload));
  return jsonResponse(
    {
      client_id: clientId,
      client_name: clientName,
      redirect_uris: validUris.slice(0, 8),
      grant_types: ["authorization_code", "refresh_token"],
      response_types: ["code"],
      token_endpoint_auth_method: "none",
    },
    201
  );
}

async function handleOAuthAuthorizeGet(url, env) {
  const params = url.searchParams;
  const check = await validateAuthorizeParams(params, env);
  if (check.error) {
    return htmlResponse(renderErrorPage(check.error), 400);
  }
  return htmlResponse(renderConsentPage(check, env, ""), 200);
}

async function handleOAuthAuthorizePost(request, env) {
  const form = await request.formData().catch(() => null);
  if (!form) {
    return htmlResponse(renderErrorPage("Invalid form submission"), 400);
  }
  const params = new URLSearchParams();
  for (const key of ["response_type", "client_id", "redirect_uri", "scope", "state", "code_challenge", "code_challenge_method", "resource"]) {
    const v = form.get(key);
    if (v != null) params.set(key, String(v));
  }
  const check = await validateAuthorizeParams(params, env);
  if (check.error) {
    return htmlResponse(renderErrorPage(check.error), 400);
  }

  const decision = String(form.get("decision") || "");
  if (decision !== "approve") {
    const redir = new URL(check.redirectUri);
    redir.searchParams.set("error", "access_denied");
    if (check.state) redir.searchParams.set("state", check.state);
    return Response.redirect(redir.toString(), 302);
  }

  const passphrase = String(form.get("passphrase") || "").trim();
  const ok = await verifyRawRelayToken(passphrase, env);
  if (!ok) {
    return htmlResponse(renderConsentPage(check, env, "Invalid or expired relay token. Copy your xtr_... token from Keychain and try again."), 401);
  }

  const nowSec = Math.floor(Date.now() / 1000);
  const codePayload = {
    t: "code",
    cid: check.clientId,
    uri: check.redirectUri,
    cc: check.codeChallenge,
    scp: check.scope,
    iat: nowSec,
    exp: nowSec + 300, // 5-minute single-purpose authorization code
  };
  const code = "xta_" + (await signToken(env, codePayload));

  const redir = new URL(check.redirectUri);
  redir.searchParams.set("code", code);
  if (check.state) redir.searchParams.set("state", check.state);
  return Response.redirect(redir.toString(), 302);
}

async function handleOAuthToken(request, env) {
  if (!env.RELAY_TOKEN_HASH) {
    return jsonResponse({ error: "server_error", error_description: "RELAY_TOKEN_HASH not configured" }, 503);
  }
  if (isRelayExpired(env)) {
    return jsonResponse({ error: "invalid_grant", error_description: "relay token has expired" }, 400);
  }

  const ct = (request.headers.get("Content-Type") || "").toLowerCase();
  let params;
  if (ct.includes("application/json")) {
    const j = await request.json().catch(() => ({}));
    params = new URLSearchParams();
    for (const [k, v] of Object.entries(j || {})) {
      if (v != null) params.set(k, String(v));
    }
  } else {
    const text = await request.text();
    params = new URLSearchParams(text);
  }

  const grantType = params.get("grant_type") || "";
  const nowSec = Math.floor(Date.now() / 1000);

  if (grantType === "authorization_code") {
    const code = (params.get("code") || "").trim();
    const redirectUri = (params.get("redirect_uri") || "").trim();
    const clientId = (params.get("client_id") || "").trim();
    const codeVerifier = (params.get("code_verifier") || "").trim();

    if (!code.startsWith("xta_")) {
      return jsonResponse({ error: "invalid_grant", error_description: "invalid authorization code" }, 400);
    }
    const payload = await verifySignedToken(env, code.slice(4));
    if (!payload || payload.t !== "code" || nowSec > payload.exp) {
      return jsonResponse({ error: "invalid_grant", error_description: "authorization code invalid or expired" }, 400);
    }
    if (clientId && payload.cid && clientId !== payload.cid) {
      return jsonResponse({ error: "invalid_grant", error_description: "client_id mismatch" }, 400);
    }
    if (redirectUri && payload.uri && redirectUri !== payload.uri) {
      return jsonResponse({ error: "invalid_grant", error_description: "redirect_uri mismatch" }, 400);
    }
    if (payload.cc) {
      if (!codeVerifier) {
        return jsonResponse({ error: "invalid_grant", error_description: "code_verifier required" }, 400);
      }
      const computed = await pkceS256(codeVerifier);
      if (!constantTimeEqual(computed, payload.cc)) {
        return jsonResponse({ error: "invalid_grant", error_description: "PKCE verification failed" }, 400);
      }
    }

    return issueOAuthTokenPair(env, payload.cid, payload.scp || "send tasks:read", nowSec);
  }

  if (grantType === "refresh_token") {
    const rt = (params.get("refresh_token") || "").trim();
    if (!rt.startsWith("xtrf_")) {
      return jsonResponse({ error: "invalid_grant", error_description: "invalid refresh_token" }, 400);
    }
    const payload = await verifySignedToken(env, rt.slice(5));
    if (!payload || payload.t !== "refresh" || nowSec > payload.exp) {
      return jsonResponse({ error: "invalid_grant", error_description: "refresh_token invalid or expired" }, 400);
    }
    return issueOAuthTokenPair(env, payload.cid, payload.scp || "send tasks:read", nowSec);
  }

  return jsonResponse({ error: "unsupported_grant_type", error_description: "use authorization_code or refresh_token" }, 400);
}

async function issueOAuthTokenPair(env, clientId, scope, nowSec) {
  const accessTTL = 30 * 24 * 3600; // 30 days (instantly revoked if RELAY_TOKEN_HASH rotates/deletes)
  const refreshTTL = 90 * 24 * 3600;
  const accessToken =
    "xto_" +
    (await signToken(env, {
      t: "access",
      cid: clientId || "",
      dev: env.ALLOWED_DEVICE_ID || "",
      scp: scope,
      iat: nowSec,
      exp: nowSec + accessTTL,
    }));
  const refreshToken =
    "xtrf_" +
    (await signToken(env, {
      t: "refresh",
      cid: clientId || "",
      scp: scope,
      iat: nowSec,
      exp: nowSec + refreshTTL,
    }));
  return jsonResponse(
    {
      access_token: accessToken,
      token_type: "Bearer",
      expires_in: accessTTL,
      refresh_token: refreshToken,
      scope,
    },
    200
  );
}

async function validateAuthorizeParams(params, env) {
  if (!env.RELAY_TOKEN_HASH) {
    return { error: "RELAY_TOKEN_HASH secret is not configured on this Worker." };
  }
  const responseType = params.get("response_type") || "";
  const clientId = (params.get("client_id") || "").trim();
  const redirectUri = (params.get("redirect_uri") || "").trim();
  const state = params.get("state") || "";
  const scope = params.get("scope") || "send tasks:read";
  const codeChallenge = (params.get("code_challenge") || "").trim();
  const codeChallengeMethod = (params.get("code_challenge_method") || "S256").trim();
  const resource = params.get("resource") || "";

  if (responseType !== "code") {
    return { error: "Unsupported response_type (expected 'code')." };
  }
  if (!isAllowedRedirectURI(redirectUri)) {
    return { error: "Invalid or disallowed redirect_uri." };
  }
  if (codeChallenge && codeChallengeMethod !== "S256") {
    return { error: "Only PKCE S256 code_challenge_method is supported." };
  }

  let clientName = new URL(redirectUri).hostname;
  if (clientId.startsWith("xtc_")) {
    const cli = await verifySignedToken(env, clientId.slice(4));
    if (!cli || cli.t !== "cli" || !Array.isArray(cli.u) || !cli.u.includes(redirectUri)) {
      return { error: "redirect_uri does not match registered client_id." };
    }
    if (cli.n) clientName = cli.n;
  }

  return {
    responseType,
    clientId,
    clientName,
    redirectUri,
    state,
    scope,
    codeChallenge,
    codeChallengeMethod,
    resource,
  };
}

function isAllowedRedirectURI(raw) {
  let u;
  try {
    u = new URL(String(raw || "").trim());
  } catch {
    return false;
  }
  if (u.protocol === "https:") return Boolean(u.hostname);
  if (u.protocol === "http:" && (u.hostname === "localhost" || u.hostname === "127.0.0.1")) return true;
  return false;
}

function renderConsentPage(p, env, errMsg) {
  const host = escapeHTML(new URL(p.redirectUri).hostname);
  const dev = escapeHTML(env.ALLOWED_DEVICE_ID || "pinned reader");
  const errBlock = errMsg ? `<p class="err">${escapeHTML(errMsg)}</p>` : "";
  return `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>Authorize xteink-relay</title>
  <style>
    body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: #12171e; color: #f6f2e8; display: grid; place-items: center; min-height: 100vh; margin: 0; padding: 16px; }
    .card { background: #1b222c; border: 1px solid #303741; border-radius: 14px; max-width: 440px; width: 100%; padding: 24px; box-sizing: border-box; }
    h1 { margin: 0 0 8px; font-size: 20px; }
    .dot { color: #e85d2a; }
    p { color: #b7c0cc; font-size: 14px; line-height: 1.5; }
    ul { color: #d9dfe7; font-size: 14px; padding-left: 18px; }
    label { display: block; font-size: 13px; color: #b7c0cc; margin: 14px 0 6px; }
    input[type=password] { width: 100%; padding: 10px 12px; border-radius: 8px; border: 1px solid #3d4754; background: #0f141a; color: #f6f2e8; font-size: 14px; box-sizing: border-box; }
    .row { display: flex; gap: 10px; margin-top: 18px; }
    button { flex: 1; padding: 10px 14px; border-radius: 8px; border: none; font-size: 14px; font-weight: 600; cursor: pointer; }
    .approve { background: #e85d2a; color: #fff; }
    .deny { background: #2c3542; color: #d9dfe7; }
    .err { background: #3b1c1c; border: 1px solid #7f2929; color: #ffb3b3; padding: 10px; border-radius: 8px; }
    code { background: #0f141a; padding: 2px 6px; border-radius: 4px; font-size: 12px; }
  </style>
</head>
<body>
  <div class="card">
    <h1>xte<span class="dot">i</span>nk-relay</h1>
    <p><strong>${escapeHTML(p.clientName)}</strong> (<code>${host}</code>) is requesting scoped access to your XTEINK reader <code>${dev}</code>.</p>
    <ul>
      <li>Send EPUB/TXT/XTCZ files and public web URLs to this reader only</li>
      <li>Check cloud delivery task status</li>
      <li><strong>Cannot</strong> access your XT-Cloud password, JWT, library, or other devices</li>
    </ul>
    ${errBlock}
    <form method="POST" action="/oauth/authorize">
      <input type="hidden" name="response_type" value="${escapeHTML(p.responseType)}" />
      <input type="hidden" name="client_id" value="${escapeHTML(p.clientId)}" />
      <input type="hidden" name="redirect_uri" value="${escapeHTML(p.redirectUri)}" />
      <input type="hidden" name="scope" value="${escapeHTML(p.scope)}" />
      <input type="hidden" name="state" value="${escapeHTML(p.state)}" />
      <input type="hidden" name="code_challenge" value="${escapeHTML(p.codeChallenge)}" />
      <input type="hidden" name="code_challenge_method" value="${escapeHTML(p.codeChallengeMethod)}" />
      <input type="hidden" name="resource" value="${escapeHTML(p.resource)}" />
      <label for="passphrase">Your private relay token (<code>xtr_...</code>)</label>
      <input id="passphrase" name="passphrase" type="password" autocomplete="off" placeholder="Paste xtr_... token to approve" required />
      <div class="row">
        <button class="deny" type="submit" name="decision" value="deny" formnovalidate>Deny</button>
        <button class="approve" type="submit" name="decision" value="approve">Approve</button>
      </div>
    </form>
  </div>
</body>
</html>`;
}

function renderErrorPage(msg) {
  return `<!doctype html><html><body style="font-family:sans-serif;background:#12171e;color:#f6f2e8;padding:32px"><h2>OAuth Error</h2><p>${escapeHTML(msg)}</p></body></html>`;
}

// ============================================================================
// Bearer Auth (accepts either raw xtr_... relay token OR signed OAuth xto_... token)
// ============================================================================

async function verifyRelayAuth(request, env, origin) {
  if (!env.RELAY_TOKEN_HASH) {
    return errorResponse(503, "relay_misconfigured", "RELAY_TOKEN_HASH secret is not configured");
  }
  const wwwAuth = `Bearer realm="xteink-relay", resource_metadata="${origin}/.well-known/oauth-protected-resource"`;
  const hdr = (request.headers.get("Authorization") || "").trim();
  if (!hdr.startsWith("Bearer ")) {
    return errorResponse(401, "relay_token_missing", "missing Bearer relay token", { "WWW-Authenticate": wwwAuth });
  }
  const raw = hdr.slice("Bearer ".length).trim();
  if (!raw) {
    return errorResponse(401, "relay_token_invalid", "invalid relay token", { "WWW-Authenticate": wwwAuth });
  }

  if (isRelayExpired(env)) {
    return errorResponse(401, "relay_token_expired", "relay token has expired", { "WWW-Authenticate": wwwAuth });
  }

  // Case 1: OAuth 2.1 signed access token (`xto_...`).
  if (raw.startsWith("xto_")) {
    const payload = await verifySignedToken(env, raw.slice(4));
    const nowSec = Math.floor(Date.now() / 1000);
    if (!payload || payload.t !== "access") {
      return errorResponse(401, "relay_token_invalid", "invalid OAuth access token", { "WWW-Authenticate": wwwAuth });
    }
    if (nowSec > payload.exp) {
      return errorResponse(401, "relay_token_expired", "OAuth access token has expired", { "WWW-Authenticate": wwwAuth });
    }
    if (payload.dev && env.ALLOWED_DEVICE_ID && payload.dev !== env.ALLOWED_DEVICE_ID) {
      return errorResponse(403, "device_mismatch", "token device does not match pinned device");
    }
    return null;
  }

  // Case 2: Direct scoped relay token (`xtr_...`).
  const matched = await verifyRawRelayToken(raw, env);
  if (!matched) {
    return errorResponse(401, "relay_token_invalid", "invalid relay token", { "WWW-Authenticate": wwwAuth });
  }
  return null;
}

async function verifyRawRelayToken(raw, env) {
  if (!raw || !env.RELAY_TOKEN_HASH || isRelayExpired(env)) return false;
  const presentedHash = await sha256Hex(raw);
  const expectedHashes = String(env.RELAY_TOKEN_HASH)
    .split(",")
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);
  for (const expected of expectedHashes) {
    if (constantTimeEqual(presentedHash, expected)) return true;
  }
  return false;
}

function isRelayExpired(env) {
  if (!env.RELAY_TOKEN_EXPIRES_AT) return false;
  const exp = Date.parse(env.RELAY_TOKEN_EXPIRES_AT);
  return !Number.isNaN(exp) && Date.now() > exp;
}

// ============================================================================
// Scoped REST & Remote MCP Handlers
// ============================================================================

async function handleSendFile(request, env) {
  const form = await request.formData();
  const reqDev = String(form.get("device_id") || "").trim();
  if (reqDev && reqDev !== env.ALLOWED_DEVICE_ID) {
    return errorResponse(403, "device_mismatch", "target device is pinned on this relay");
  }
  const file = form.get("file");
  if (!file || typeof file.arrayBuffer !== "function") {
    return errorResponse(400, "missing_file", "multipart field 'file' is required");
  }
  const filename = sanitizeFilename(file.name || "book.epub");
  const extErr = checkAllowedExtension(filename, env);
  if (extErr) return errorResponse(403, "disallowed_extension", extErr);

  const maxBytes = (Number(env.MAX_UPLOAD_MB) || 50) * 1024 * 1024;
  const buf = new Uint8Array(await file.arrayBuffer());
  if (buf.byteLength > maxBytes) {
    return errorResponse(413, "file_too_large", `file exceeds maximum size (${maxBytes} bytes)`);
  }

  const saveTo = String(form.get("to") || "").trim();
  const res = await pushBytesToXTCloud(env, filename, buf, saveTo);
  return jsonResponse({ ok: true, data: res }, 200);
}

async function handleSendURL(request, env) {
  const body = await request.json().catch(() => null);
  if (!body || typeof body !== "object") {
    return errorResponse(400, "invalid_json", "invalid JSON request body");
  }
  if (body.device_id && body.device_id !== env.ALLOWED_DEVICE_ID) {
    return errorResponse(403, "device_mismatch", "target device is pinned on this relay");
  }
  const urlErr = validatePublicHttpUrl(body.url);
  if (urlErr) return errorResponse(400, "invalid_url", urlErr);

  const clean = body.clean !== false;
  const summary = Boolean(body.summary);
  const res = await pushURLToXTCloud(env, String(body.url).trim(), String(body.to || "").trim(), clean, summary);
  return jsonResponse({ ok: true, data: res }, 200);
}

async function handleListTasks(url, env) {
  const reqDev = (url.searchParams.get("device_id") || "").trim();
  if (reqDev && reqDev !== env.ALLOWED_DEVICE_ID) {
    return errorResponse(403, "device_mismatch", "target device is pinned on this relay");
  }
  const status = (url.searchParams.get("status") || "").trim();
  const taskType = (url.searchParams.get("task_type") || "").trim();
  const data = await listTasksFromXTCloud(env, status, taskType);
  return jsonResponse({ ok: true, data }, 200);
}

async function handleGetTask(taskId, env) {
  if (!taskId || taskId.includes("/")) {
    return errorResponse(400, "invalid_task_id", "invalid task_id");
  }
  const data = await listTasksFromXTCloud(env, "", "");
  const found = (data.tasks || []).find((t) => t.task_id === taskId);
  if (!found) return errorResponse(404, "task_not_found", `task "${taskId}" not found`);
  return jsonResponse({ ok: true, data: found }, 200);
}

async function handleRemoteMCP(request, env) {
  const rpc = await request.json().catch(() => null);
  if (!rpc || typeof rpc !== "object") {
    return jsonResponse({ jsonrpc: "2.0", error: { code: -32700, message: "parse error" } }, 400);
  }
  const reply = (result) => jsonResponse({ jsonrpc: "2.0", id: rpc.id ?? null, result }, 200);
  const replyErr = (code, message) => jsonResponse({ jsonrpc: "2.0", id: rpc.id ?? null, error: { code, message } }, 200);

  if (rpc.method === "initialize") {
    const reqVer = rpc.params?.protocolVersion;
    const negotiated = SUPPORTED_MCP_VERSIONS.has(reqVer) ? reqVer : "2025-03-26";
    return reply({
      protocolVersion: negotiated,
      capabilities: { tools: {} },
      serverInfo: { name: "xteink-relay-worker", version: VERSION },
    });
  }
  if (rpc.method === "notifications/initialized" || rpc.method === "initialized") {
    return new Response(null, { status: 202, headers: corsHeaders() });
  }
  if (rpc.method === "ping") return reply({});
  if (rpc.method === "tools/list") {
    return reply({
      tools: [
        {
          name: "send_url",
          description: "Extract a public web article and queue it to the owner's pinned XTEINK e-reader.",
          inputSchema: {
            type: "object",
            properties: {
              url: { type: "string", description: "Public http(s) URL to send." },
              to: { type: "string", description: "Optional save path on reader." },
              clean: { type: "boolean", description: "Enable reader cleaning (default true)." },
              summary: { type: "boolean", description: "Include AI summary (default false)." },
            },
            required: ["url"],
          },
        },
        {
          name: "send_book",
          description: "Upload a base64-encoded e-book file (allowlisted extensions only: epub, txt, xtcz) to the owner's pinned XTEINK e-reader.",
          inputSchema: {
            type: "object",
            properties: {
              filename: { type: "string", description: "Filename with extension (e.g. essay.epub)." },
              content_base64: { type: "string", description: "Base64-encoded file bytes." },
              to: { type: "string", description: "Optional save directory on reader." },
            },
            required: ["filename", "content_base64"],
          },
        },
        {
          name: "list_tasks",
          description: "Check delivery status for tasks queued to the owner's pinned XTEINK e-reader.",
          inputSchema: {
            type: "object",
            properties: {
              task_id: { type: "string", description: "Optional specific task_id." },
              status: { type: "string", description: "Optional status filter." },
            },
          },
        },
      ],
    });
  }
  if (rpc.method === "tools/call") {
    const name = rpc.params?.name;
    const args = rpc.params?.arguments || {};
    const mcpErr = (text) => reply({ isError: true, content: [{ type: "text", text }] });
    const mcpOK = (obj) => reply({ content: [{ type: "text", text: JSON.stringify(obj, null, 2) }] });

    if (name === "send_url") {
      const urlErr = validatePublicHttpUrl(args.url);
      if (urlErr) return mcpErr(urlErr);
      const res = await pushURLToXTCloud(env, String(args.url).trim(), String(args.to || "").trim(), args.clean !== false, Boolean(args.summary));
      return mcpOK(res);
    }
    if (name === "send_book") {
      const filename = sanitizeFilename(args.filename || "");
      const extErr = checkAllowedExtension(filename, env);
      if (extErr) return mcpErr(extErr);
      const bytes = decodeBase64(String(args.content_base64 || ""));
      if (!bytes) return mcpErr("invalid base64 content");
      const maxBytes = (Number(env.MAX_UPLOAD_MB) || 50) * 1024 * 1024;
      if (bytes.byteLength > maxBytes) return mcpErr(`file exceeds maximum size (${maxBytes} bytes)`);
      const res = await pushBytesToXTCloud(env, filename, bytes, String(args.to || "").trim());
      return mcpOK(res);
    }
    if (name === "list_tasks") {
      const data = await listTasksFromXTCloud(env, String(args.status || "").trim(), "");
      if (args.task_id) {
        const found = (data.tasks || []).find((t) => t.task_id === args.task_id);
        if (!found) return mcpErr(`task "${args.task_id}" not found`);
        return mcpOK(found);
      }
      return mcpOK(data);
    }
    return mcpErr(`tool "${name}" is not permitted on scoped relay`);
  }
  return replyErr(-32601, `method not found: ${rpc.method}`);
}

// ============================================================================
// XT-Cloud Upstream Helpers
// ============================================================================

function xtBaseURL(env) {
  return (env.XT_REGION || "cc").toLowerCase() === "cn"
    ? "https://api-prod.xteink.cn"
    : "https://api-prod.xteink.cc";
}

function xtHeaders(env, extra = {}) {
  return {
    Accept: "application/json",
    Authorization: `Bearer ${env.XT_TOKEN}`,
    "Request-Source": "web",
    "Device-Id": env.ALLOWED_DEVICE_ID,
    "Device-Type": env.ALLOWED_DEVICE_TYPE || "ESP32S3_X4_TL",
    ...extra,
  };
}

async function xtJSON(env, method, path, body) {
  const resp = await fetch(xtBaseURL(env) + path, {
    method,
    headers: xtHeaders(env, body ? { "Content-Type": "application/json" } : {}),
    body: body ? JSON.stringify(body) : undefined,
  });
  if (resp.status === 401) {
    const err = new Error("upstream_auth_expired");
    err.code = "upstream_auth_expired";
    throw err;
  }
  const text = await resp.text();
  let parsed = null;
  try {
    parsed = JSON.parse(text);
  } catch {}
  if (!resp.ok) {
    const err = new Error(`upstream HTTP ${resp.status}`);
    err.safeMessage = parsed?.error || parsed?.message || `upstream HTTP ${resp.status}`;
    throw err;
  }
  return parsed;
}

async function pushBytesToXTCloud(env, filename, bytes, saveTo) {
  const contentType = filename.toLowerCase().endsWith(".epub")
    ? "application/epub+zip"
    : filename.toLowerCase().endsWith(".txt")
    ? "text/plain"
    : "application/octet-stream";
  const savePath = resolveSavePath(filename, saveTo);
  const fileMD5 = await md5Hex(bytes);

  const sig = await xtJSON(env, "POST", "/api/v1/upload/signature", {
    filename,
    content_type: contentType,
    file_md5: fileMD5,
    file_size: bytes.byteLength,
    prefix: "uploads/book",
  });
  if (!sig?.success) {
    const err = new Error("sign_failed");
    err.safeMessage = sig?.error || "upload signature request failed";
    throw err;
  }

  let downloadURL = sig.download_url;
  if (!sig.instant_upload) {
    const fd = new FormData();
    fd.append("key", sig.key || "");
    fd.append("policy", sig.policy || "");
    fd.append("OSSAccessKeyId", sig.access_key_id || "");
    fd.append("signature", sig.signature || "");
    fd.append("Content-Type", sig.content_type || contentType);
    fd.append("file", new Blob([bytes], { type: sig.content_type || contentType }), filename);

    const ossResp = await fetch(sig.host, { method: "POST", body: fd });
    const ossText = await ossResp.text();
    if (!ossResp.ok || ossText.toLowerCase().includes("<error>")) {
      const err = new Error("upload_failed");
      err.safeMessage = `OSS upload failed (HTTP ${ossResp.status})`;
      throw err;
    }

    try {
      const cb = await xtJSON(env, "POST", "/api/v1/upload/callback", {
        oss_key: sig.key || "",
        filename,
        file_size: bytes.byteLength,
        file_md5: fileMD5,
        content_type: sig.content_type || contentType,
      });
      if (cb?.download_url) downloadURL = cb.download_url;
    } catch {
      // Non-fatal matching XT-Cloud frontend behavior.
    }
  }

  const taskResp = await xtJSON(env, "POST", "/api/v1/device/tasks", {
    device_id: env.ALLOWED_DEVICE_ID,
    file_url: downloadURL,
    save_path: savePath,
  });
  const task = taskResp?.task || taskResp?.data?.task || taskResp?.data || taskResp || {};
  return {
    kind: "file",
    device_id: env.ALLOWED_DEVICE_ID,
    filename,
    save_path: task.save_path || savePath,
    status: task.status || "pending",
    task_id: task.task_id || task.id || "",
  };
}

async function pushURLToXTCloud(env, targetURL, saveTo, clean, summary) {
  const today = new Date().toISOString().slice(0, 10);
  const savePath = saveTo || `/Pushed Books/Web_${today}`;
  const resp = await xtJSON(env, "POST", "/api/v1/ai/url_plain_text_and_submit", {
    url: targetURL,
    device_id: env.ALLOWED_DEVICE_ID,
    device_save_path: savePath,
    enable_clean: clean,
    enable_summary: summary,
  });
  const task = resp?.task || resp?.data?.task || resp?.data || resp || {};
  return {
    kind: "url",
    device_id: env.ALLOWED_DEVICE_ID,
    save_path: task.save_path || savePath,
    status: task.status || "pending",
    task_id: task.task_id || task.id || "",
  };
}

async function listTasksFromXTCloud(env, status, taskType) {
  const params = new URLSearchParams({
    device_id: env.ALLOWED_DEVICE_ID,
    page: "1",
    page_size: "30",
  });
  if (status) params.set("status", status);
  if (taskType) params.set("task_type", taskType);
  const resp = await xtJSON(env, "GET", `/api/v1/device/tasks?${params.toString()}`);
  const tasks = (resp?.tasks || []).map((t) => ({
    task_id: t.task_id || t.id || "",
    status: t.status || "",
    task_type: t.task_type || "",
    save_path: t.save_path || "",
    device_id: t.device_id || env.ALLOWED_DEVICE_ID,
    error_message: t.error_message || "",
    created_at: t.created_at || "",
  }));
  return {
    device_id: env.ALLOWED_DEVICE_ID,
    total: resp?.total ?? tasks.length,
    total_pending: resp?.total_pending ?? 0,
    total_processing: resp?.total_processing ?? 0,
    total_done: resp?.total_done ?? 0,
    tasks,
  };
}

// ============================================================================
// Crypto, Validation & Encoding Helpers
// ============================================================================

async function getSigningKey(env) {
  const material = `xteink-oauth-v1:${env.RELAY_TOKEN_HASH}:${env.ALLOWED_DEVICE_ID || ""}`;
  return crypto.subtle.importKey(
    "raw",
    new TextEncoder().encode(material),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign", "verify"]
  );
}

async function signToken(env, obj) {
  const payload = b64urlEncode(new TextEncoder().encode(JSON.stringify(obj)));
  const key = await getSigningKey(env);
  const sig = new Uint8Array(await crypto.subtle.sign("HMAC", key, new TextEncoder().encode(payload)));
  return `${payload}.${b64urlEncode(sig)}`;
}

async function verifySignedToken(env, compact) {
  const parts = String(compact || "").split(".");
  if (parts.length !== 2) return null;
  const [payloadB64, sigB64] = parts;
  try {
    const key = await getSigningKey(env);
    const sigBytes = b64urlDecode(sigB64);
    if (!sigBytes) return null;
    const valid = await crypto.subtle.verify("HMAC", key, sigBytes, new TextEncoder().encode(payloadB64));
    if (!valid) return null;
    const raw = b64urlDecode(payloadB64);
    if (!raw) return null;
    return JSON.parse(new TextDecoder().decode(raw));
  } catch {
    return null;
  }
}

async function pkceS256(verifier) {
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier)));
  return b64urlEncode(digest);
}

function b64urlEncode(bytes) {
  let bin = "";
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}

function b64urlDecode(str) {
  try {
    const norm = str.replace(/-/g, "+").replace(/_/g, "/");
    const pad = norm.length % 4 === 0 ? "" : "=".repeat(4 - (norm.length % 4));
    const bin = atob(norm + pad);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  } catch {
    return null;
  }
}

function checkAllowedExtension(filename, env) {
  const allowed = new Set(
    String(env.ALLOWED_EXTENSIONS || "epub,txt,xtcz")
      .split(",")
      .map((s) => s.trim().toLowerCase().replace(/^\./, ""))
      .filter(Boolean)
  );
  const idx = filename.lastIndexOf(".");
  const ext = idx > 0 ? filename.slice(idx + 1).toLowerCase() : "";
  if (!ext || !allowed.has(ext)) {
    return `file extension .${ext} is not allowed on this relay`;
  }
  return null;
}

function sanitizeFilename(name) {
  const base = String(name || "").split(/[\\/]/).pop() || "";
  return base.replace(/[\\/:*?"<>|]/g, "_").trim() || "book.epub";
}

function resolveSavePath(filename, saveTo) {
  if (!saveTo) return `/Pushed Books/${filename}`;
  const clean = saveTo.startsWith("/") ? saveTo : `/${saveTo}`;
  if (clean.endsWith("/") || !clean.split("/").pop().includes(".")) {
    return `${clean.replace(/\/+$/, "")}/${filename}`;
  }
  return clean;
}

function validatePublicHttpUrl(raw) {
  let u;
  try {
    u = new URL(String(raw || "").trim());
  } catch {
    return "url must be a valid http(s) URL";
  }
  if (u.protocol !== "http:" && u.protocol !== "https:") {
    return "url must use http or https";
  }
  const h = u.hostname.toLowerCase();
  if (
    !h ||
    h === "localhost" ||
    h.endsWith(".localhost") ||
    h.endsWith(".local") ||
    h.endsWith(".internal") ||
    /^127\./.test(h) ||
    /^10\./.test(h) ||
    /^192\.168\./.test(h) ||
    /^169\.254\./.test(h) ||
    /^172\.(1[6-9]|2\d|3[01])\./.test(h) ||
    h === "::1" ||
    h === "[::1]"
  ) {
    return "private or local hostnames/IPs are not allowed";
  }
  return null;
}

async function sha256Hex(str) {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(str));
  return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, "0")).join("");
}

async function md5Hex(bytes) {
  const digest = await crypto.subtle.digest("MD5", bytes);
  return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, "0")).join("");
}

function constantTimeEqual(a, b) {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) {
    diff |= a.charCodeAt(i) ^ b.charCodeAt(i);
  }
  return diff === 0;
}

function decodeBase64(b64) {
  try {
    const bin = atob(b64.replace(/\s+/g, ""));
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  } catch {
    return null;
  }
}

function escapeHTML(s) {
  return String(s || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function corsHeaders() {
  return {
    "Access-Control-Allow-Origin": "*",
    "Access-Control-Allow-Methods": "GET, POST, DELETE, OPTIONS",
    "Access-Control-Allow-Headers": "Authorization, Content-Type, MCP-Protocol-Version",
  };
}

function jsonResponse(obj, status, extraHeaders = {}) {
  return new Response(JSON.stringify(obj), {
    status,
    headers: {
      "Content-Type": "application/json",
      "Cache-Control": "no-store",
      ...corsHeaders(),
      ...extraHeaders,
    },
  });
}

function htmlResponse(html, status) {
  return new Response(html, {
    status,
    headers: {
      "Content-Type": "text/html; charset=utf-8",
      "Cache-Control": "no-store",
      "X-Frame-Options": "DENY",
    },
  });
}

function errorResponse(status, code, message, extraHeaders = {}) {
  return jsonResponse({ ok: false, error: { code, message } }, status, extraHeaders);
}
