/**
 * Scoped XT-Cloud Headless Relay for Cloudflare Workers.
 *
 * Exposes ONLY:
 *   - GET  /healthz
 *   - POST /v1/send/file   (allowlisted e-book extensions, pinned device)
 *   - POST /v1/send/url    (public http/https URL, pinned device)
 *   - GET  /v1/tasks       & GET /v1/tasks/:id (delivery status for pinned device)
 *   - POST /mcp            (Streamable HTTP MCP: send_url, send_book, list_tasks ONLY)
 *
 * Secrets (configured via `wrangler secret put`, never in code or git):
 *   - XT_TOKEN                 (XT-Cloud Bearer JWT)
 *   - RELAY_TOKEN_HASH         (lowercase hex SHA-256 of the scoped relay token)
 *   - ALLOWED_DEVICE_ID        (pinned hardware device_id, e.g. 13800308_...)
 *   - ALLOWED_DEVICE_TYPE      (optional, default ESP32S3_X4_TL)
 *   - RELAY_TOKEN_EXPIRES_AT   (optional RFC3339 UTC expiry timestamp)
 *   - XT_REGION                (optional: "cc" or "cn", default "cc")
 */

const VERSION = "0.1.0";

export default {
  async fetch(request, env) {
    const url = new URL(request.url);

    if (url.pathname === "/healthz" && request.method === "GET") {
      return jsonResponse({ ok: true, data: { healthy: true } }, 200);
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

    const authErr = await verifyRelayAuth(request, env);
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

async function verifyRelayAuth(request, env) {
  if (!env.RELAY_TOKEN_HASH) {
    return errorResponse(503, "relay_misconfigured", "RELAY_TOKEN_HASH secret is not configured");
  }
  const hdr = (request.headers.get("Authorization") || "").trim();
  if (!hdr.startsWith("Bearer ")) {
    return errorResponse(401, "relay_token_missing", "missing Bearer relay token");
  }
  const raw = hdr.slice("Bearer ".length).trim();
  if (!raw) {
    return errorResponse(401, "relay_token_invalid", "invalid relay token");
  }

  const presentedHash = await sha256Hex(raw);
  const expectedHashes = String(env.RELAY_TOKEN_HASH)
    .split(",")
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);

  let matched = false;
  for (const expected of expectedHashes) {
    if (constantTimeEqual(presentedHash, expected)) {
      matched = true;
      break;
    }
  }
  if (!matched) {
    return errorResponse(401, "relay_token_invalid", "invalid relay token");
  }

  if (env.RELAY_TOKEN_EXPIRES_AT) {
    const exp = Date.parse(env.RELAY_TOKEN_EXPIRES_AT);
    if (!Number.isNaN(exp) && Date.now() > exp) {
      return errorResponse(401, "relay_token_expired", "relay token has expired");
    }
  }
  return null;
}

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
    return reply({
      protocolVersion: "2024-11-05",
      capabilities: { tools: {} },
      serverInfo: { name: "xteink-relay-worker", version: VERSION },
    });
  }
  if (rpc.method === "notifications/initialized" || rpc.method === "initialized") {
    return new Response(null, { status: 202 });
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
          description: "Upload a base64-encoded e-book file (allowlisted extensions only) to the owner's pinned XTEINK e-reader.",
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
  // Cloudflare Workers supports SubtleCrypto MD5 natively.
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

function jsonResponse(obj, status) {
  return new Response(JSON.stringify(obj), {
    status,
    headers: {
      "Content-Type": "application/json",
      "Cache-Control": "no-store",
    },
  });
}

function errorResponse(status, code, message) {
  return jsonResponse({ ok: false, error: { code, message } }, status);
}
