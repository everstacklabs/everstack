import { EverstackError, TimeoutError } from "./errors.js";

/** Read an environment variable on runtimes that have one (Node, Bun, Deno with --allow-env). */
function readEnv(name: string): string | undefined {
  try {
    const proc = (globalThis as { process?: { env?: Record<string, string | undefined> } }).process;
    const value = proc?.env?.[name];
    return value ? value : undefined;
  } catch {
    // Deno without env permission throws; treat as unset.
    return undefined;
  }
}

export const NO_BASE_URL_MESSAGE =
  "everstack: no base URL configured. Pass baseUrl or set EVERSTACK_BASE_URL to your gateway URL, e.g. https://<instance>.<region>.everstack.ai";

/**
 * Normalise a gateway URL to its root: trailing slashes go, and so does one
 * trailing `/openai/v1` or `/v1`, since the console shows the OpenAI-compatible
 * base URL and people paste that.
 */
export function gatewayRoot(url: string): string {
  const trimmed = url.trim().replace(/\/+$/, "");
  // Strip one suffix only, so ".../v1/openai/v1" keeps its "/v1" prefix. A gateway
  // served under a bare "/v1" path prefix is not supported.
  if (trimmed.endsWith("/openai/v1")) return trimmed.slice(0, -"/openai/v1".length);
  if (trimmed.endsWith("/v1")) return trimmed.slice(0, -"/v1".length);
  return trimmed;
}

/**
 * Resolve the gateway base URL: explicit option, then EVERSTACK_BASE_URL, then
 * EVERSTACK_GATEWAY_URL. There is deliberately no built-in default: the only
 * shared host is admin-only, and customers each have their own instance URL.
 */
export function resolveBaseUrl(explicit?: string): string {
  const raw = explicit || readEnv("EVERSTACK_BASE_URL") || readEnv("EVERSTACK_GATEWAY_URL");
  if (!raw) throw new EverstackError(NO_BASE_URL_MESSAGE);
  return gatewayRoot(raw);
}

/** Resolve the API key: explicit option, then EVERSTACK_API_KEY. */
export function resolveApiKey(explicit?: string): string {
  return explicit ?? readEnv("EVERSTACK_API_KEY") ?? "";
}

/** Options the REST (non-Connect) resources share with the client. */
export interface RestFetchOptions {
  /** Custom fetch implementation (the client's `fetch` option). */
  fetch?: typeof globalThis.fetch;
  /** Per-request timeout in milliseconds (the client's `timeout` option). */
  timeout?: number;
}

/**
 * fetch with the client's `fetch` override and `timeout` applied. The timeout
 * covers the request until the response headers arrive.
 */
export async function restFetch(
  opts: RestFetchOptions | undefined,
  url: string,
  init: RequestInit = {},
): Promise<Response> {
  const fetchImpl = opts?.fetch ?? globalThis.fetch;
  const timeout = opts?.timeout;
  if (!timeout || timeout <= 0) return fetchImpl(url, init);

  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, timeout);
  const outer = init.signal;
  const onAbort = () => controller.abort();
  if (outer) {
    if (outer.aborted) controller.abort();
    else outer.addEventListener("abort", onAbort, { once: true });
  }
  try {
    return await fetchImpl(url, { ...init, signal: controller.signal });
  } catch (err) {
    if (timedOut) throw new TimeoutError(`Request timed out after ${timeout}ms`);
    throw err;
  } finally {
    clearTimeout(timer);
    outer?.removeEventListener("abort", onAbort);
  }
}

/**
 * Like restFetch, for a request whose answer only comes once the server has
 * finished slow work (a synchronous sandbox exec): the timeout becomes at least
 * `deadlineMs` for this call. In Node without a custom fetch it goes through
 * node:http(s), because Node's built-in fetch abandons a response that takes
 * longer than 300 s however the timeout is set.
 */
export async function restFetchLong(
  opts: RestFetchOptions | undefined,
  url: string,
  init: RequestInit,
  deadlineMs: number,
): Promise<Response> {
  const timeout = Math.max(opts?.timeout ?? 0, deadlineMs);
  if (!opts?.fetch && isNode()) {
    const viaNode = await nodeRequest(url, init, timeout);
    if (viaNode) return viaNode;
  }
  return restFetch({ ...opts, timeout }, url, init);
}

function isNode(): boolean {
  const proc = (globalThis as { process?: { versions?: { node?: string } } }).process;
  return typeof proc?.versions?.node === "string";
}

type NodeHttp = {
  request: (
    url: string,
    opts: { method: string; headers: Record<string, string> },
    cb: (res: NodeIncomingMessage) => void,
  ) => NodeClientRequest;
};
type NodeIncomingMessage = {
  statusCode?: number;
  headers: Record<string, string | string[] | undefined>;
  on(event: "data", cb: (chunk: Uint8Array) => void): void;
  on(event: "end", cb: () => void): void;
  on(event: "error", cb: (err: Error) => void): void;
};
type NodeClientRequest = {
  setTimeout(ms: number, cb: () => void): void;
  destroy(err?: Error): void;
  on(event: "error", cb: (err: Error) => void): void;
  end(body?: string | Uint8Array): void;
};

/** Returns null when node:http(s) can't be loaded, so the caller falls back to fetch. */
async function nodeRequest(url: string, init: RequestInit, timeout: number): Promise<Response | null> {
  // A variable specifier keeps browser bundlers from trying to resolve Node builtins.
  const specifier = url.startsWith("https:") ? "node:https" : "node:http";
  const http = (await import(/* @vite-ignore */ specifier).catch(() => null)) as NodeHttp | null;
  if (!http?.request) return null;

  const headers: Record<string, string> = {};
  new Headers(init.headers).forEach((value, key) => {
    headers[key] = value;
  });
  const body = init.body as string | Uint8Array | undefined | null;
  if (body != null && headers["content-length"] === undefined) {
    headers["content-length"] = String(typeof body === "string" ? new TextEncoder().encode(body).length : body.byteLength);
  }

  return new Promise<Response>((resolve, reject) => {
    let timedOut = false;
    const req = http.request(url, { method: init.method ?? "GET", headers }, (res) => {
      const chunks: Uint8Array[] = [];
      res.on("data", (chunk) => chunks.push(chunk));
      res.on("error", reject);
      res.on("end", () => {
        const resHeaders = new Headers();
        for (const [key, value] of Object.entries(res.headers)) {
          if (value !== undefined) resHeaders.set(key, Array.isArray(value) ? value.join(", ") : value);
        }
        const status = res.statusCode ?? 0;
        const payload = status === 204 || status === 304 ? null : concat(chunks);
        resolve(new Response(payload as unknown as BodyInit | null, { status, headers: resHeaders }));
      });
    });
    req.setTimeout(timeout, () => {
      timedOut = true;
      req.destroy();
    });
    req.on("error", (err) => reject(timedOut ? new TimeoutError(`Request timed out after ${timeout}ms`) : err));
    const outer = init.signal;
    if (outer) {
      if (outer.aborted) req.destroy(new Error("aborted"));
      else outer.addEventListener("abort", () => req.destroy(new Error("aborted")), { once: true });
    }
    req.end(body ?? undefined);
  });
}

function concat(chunks: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(chunks.reduce((n, c) => n + c.byteLength, 0));
  let offset = 0;
  for (const c of chunks) {
    out.set(c, offset);
    offset += c.byteLength;
  }
  return out;
}
