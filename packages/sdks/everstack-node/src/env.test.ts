import { strict as assert } from "node:assert";
import test from "node:test";

import { Everstack } from "./client.js";
import { createOpenAIConfig } from "./compat.js";
import { NO_BASE_URL_MESSAGE, gatewayRoot, resolveBaseUrl, restFetch } from "./env.js";
import { TimeoutError } from "./errors.js";

const ENV_KEYS = ["EVERSTACK_BASE_URL", "EVERSTACK_GATEWAY_URL", "EVERSTACK_API_KEY"] as const;

function withEnv(env: Partial<Record<(typeof ENV_KEYS)[number], string>>, fn: () => void) {
  const saved = Object.fromEntries(ENV_KEYS.map((k) => [k, process.env[k]]));
  for (const k of ENV_KEYS) delete process.env[k];
  Object.assign(process.env, env);
  try {
    fn();
  } finally {
    for (const k of ENV_KEYS) {
      if (saved[k] === undefined) delete process.env[k];
      else process.env[k] = saved[k];
    }
  }
}

test("a missing base URL fails at construction with the instance URL pattern", () => {
  withEnv({}, () => {
    assert.throws(() => new Everstack({ apiKey: "k" }), { message: NO_BASE_URL_MESSAGE });
  });
});

test("base URL resolves option, then EVERSTACK_BASE_URL, then EVERSTACK_GATEWAY_URL", () => {
  withEnv({ EVERSTACK_BASE_URL: "https://a.example", EVERSTACK_GATEWAY_URL: "https://b.example" }, () => {
    assert.equal(resolveBaseUrl("https://opt.example"), "https://opt.example");
    assert.equal(resolveBaseUrl(), "https://a.example");
  });
  withEnv({ EVERSTACK_GATEWAY_URL: "https://b.example" }, () => {
    assert.equal(resolveBaseUrl(), "https://b.example");
  });
});

test("the OpenAI-style baseURL spelling and env API key are honoured", () => {
  withEnv({ EVERSTACK_API_KEY: "evs_live_abcdefghijkl" }, () => {
    const client = new Everstack({ baseURL: "https://inst.eu-gra-1.everstack.ai/" });
    assert.equal(client.baseURL, "https://inst.eu-gra-1.everstack.ai");
    assert.equal(client.apiKey, "evs_...ijkl");
  });
});

test("a pasted OpenAI-compatible base URL is reduced to the gateway root", () => {
  assert.equal(gatewayRoot("https://x.example/openai/v1/"), "https://x.example");
  assert.equal(gatewayRoot("https://x.example/v1"), "https://x.example");
  assert.equal(gatewayRoot("http://localhost:8089"), "http://localhost:8089");
  // Only one suffix goes: a gateway proxied under /v1 keeps its prefix.
  assert.equal(gatewayRoot("https://x.example/v1/openai/v1"), "https://x.example/v1");
});

test("createOpenAIConfig points the OpenAI SDK at the OpenAI-compatible surface", () => {
  withEnv({ EVERSTACK_BASE_URL: "https://inst.example" }, () => {
    const cfg = createOpenAIConfig({ apiKey: "k" });
    assert.equal(cfg.baseURL, "https://inst.example/openai/v1");
    assert.equal(cfg.defaultHeaders["x-evs-api-key"], "k");
  });
});

test("restFetch uses the client's fetch and turns a timeout into TimeoutError", async () => {
  const calls: string[] = [];
  const ok: typeof fetch = async (url) => {
    calls.push(String(url));
    return new Response("{}");
  };
  await restFetch({ fetch: ok }, "https://x.example/a");
  assert.deepEqual(calls, ["https://x.example/a"]);

  const hang: typeof fetch = (_url, init) =>
    new Promise((_resolve, reject) => {
      init?.signal?.addEventListener("abort", () => reject(new Error("aborted")));
    });
  await assert.rejects(restFetch({ fetch: hang, timeout: 20 }, "https://x.example/b"), TimeoutError);
});

test("memory calls keep the typed TimeoutError", async () => {
  const { Memory } = await import("./resources/memory.js");
  const hang: typeof fetch = (_url, init) =>
    new Promise((_resolve, reject) => {
      init?.signal?.addEventListener("abort", () => reject(new Error("aborted")));
    });
  const memory = new Memory({ baseUrl: "https://x.example", apiKey: "k", fetch: hang, timeout: 20 });
  await assert.rejects(memory.collections.list(), TimeoutError);
});
