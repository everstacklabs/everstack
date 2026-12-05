import { strict as assert } from "node:assert";
import test from "node:test";
import { createClient, createRouterTransport } from "@connectrpc/connect";
import { TracesService } from "@everstack/proto/everstack/traces/v1/traces_service_pb.js";
import { MAX_STACKTRACE_BYTES, stacktraceOf, Traces } from "./traces.js";

function tracesRecording() {
  const sent: Array<{ level: string | undefined; metadata: Record<string, string> }> = [];
  const transport = createRouterTransport((router) => {
    router.service(TracesService, {
      createCustomObservation(request) {
        sent.push({ level: request.level, metadata: { ...request.metadata } });
        return { observation: { id: request.id, traceId: request.traceId } };
      },
    });
  });
  return { traces: new Traces(createClient(TracesService, transport)), sent };
}

function charge(): never {
  throw new TypeError("card declined");
}

test("captureException sends the type and error.stack", async () => {
  const { traces, sent } = tracesRecording();
  try {
    charge();
  } catch (err) {
    await traces.captureException(err, { provider: "openai", context: { order: "42" } });
  }
  const md = sent[0]!.metadata;
  assert.equal(md["error.type"], "TypeError");
  assert.equal(md["exception.type"], "TypeError");
  assert.ok(md["exception.stacktrace"]!.startsWith("TypeError: card declined\n"));
  assert.match(md["exception.stacktrace"]!, /at charge /);
  assert.equal(md["llm.provider"], "openai");
  assert.equal(md.order, "42");
});

test("captureException of a non-Error sends no stack trace", async () => {
  const { traces, sent } = tracesRecording();
  await traces.captureException("just a string");
  assert.equal(sent[0]!.metadata["exception.stacktrace"], undefined);
  assert.equal(sent[0]!.metadata["exception.type"], undefined);
});

test("captureMessage sends no stack trace", async () => {
  const { traces, sent } = tracesRecording();
  await traces.captureMessage("plain failure");
  assert.equal(sent[0]!.metadata["exception.stacktrace"], undefined);
});

test("withSpan records the stack on failure without changing the caller's metadata", async () => {
  const { traces, sent } = tracesRecording();
  const metadata = { route: "/pay" };
  await assert.rejects(
    traces.withSpan({ traceId: "tr", name: "charge", metadata }, () => charge()),
    TypeError,
  );
  assert.equal(sent[0]!.level, "ERROR");
  assert.equal(sent[0]!.metadata.route, "/pay");
  assert.ok(sent[0]!.metadata["exception.stacktrace"]!.startsWith("TypeError: card declined"));
  assert.deepEqual(metadata, { route: "/pay" });

  await traces.withSpan({ traceId: "tr", name: "ok" }, () => 1);
  assert.equal(sent[1]!.metadata["exception.stacktrace"], undefined);
});

test("stack traces are cut to 16 KB at a line, keeping the start", () => {
  const err = new Error("boom");
  err.stack = "Error: boom\n" + Array.from({ length: 2000 }, (_, i) => `    at frame${i} (/srv/app.js:${i}:1) é`).join("\n");
  const st = stacktraceOf(err)!;
  assert.ok(new TextEncoder().encode(st).length <= MAX_STACKTRACE_BYTES);
  assert.ok(st.startsWith("Error: boom\n    at frame0 "));
  assert.ok(st.endsWith("\n... (truncated)"));
  assert.ok(!st.includes("�"));
  const lines = st.split("\n");
  assert.match(lines[lines.length - 2]!, /^ {4}at frame\d+ \(\/srv\/app\.js:\d+:1\) é$/);
  // Short stacks pass through untouched.
  const small = new Error("x");
  assert.equal(stacktraceOf(small), small.stack);
});

test("one huge line keeps the budget instead of being dropped", () => {
  const err = new Error("z".repeat(30000));
  const st = stacktraceOf(err)!;
  const n = new TextEncoder().encode(st).length;
  assert.ok(n <= MAX_STACKTRACE_BYTES && n >= MAX_STACKTRACE_BYTES - 64, String(n));
  assert.ok(st.startsWith("Error: zzz"));
});
