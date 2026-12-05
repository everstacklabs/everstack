import { strict as assert } from "node:assert";
import test from "node:test";

import { ScoreDataType, ScoreSource } from "@everstack/proto/everstack/scores/v1/service_pb.js";

import { AuthenticationError } from "../errors.js";
import { Scores } from "./scores.js";

test("scores.submit maps the legacy request to createScore", async () => {
  let received: unknown;
  const raw = {
    createScore: async (request: unknown) => {
      received = request;
      return { score: { id: "score-1" } };
    },
  } as unknown as ConstructorParameters<typeof Scores>[0];

  const scores = new Scores(raw);
  const result = await scores.submit({
    traceId: "trace-1",
    observationId: "span-1",
    name: "quality",
    dataType: ScoreDataType.NUMERIC,
    numericValue: 0.9,
    source: ScoreSource.API,
    comment: "probe",
  } as never);

  assert.deepEqual(received, {
    traceId: "trace-1",
    observationId: "span-1",
    name: "quality",
    dataType: "NUMERIC",
    numericValue: 0.9,
    stringValue: undefined,
    booleanValue: undefined,
    source: "API",
    comment: "probe",
  });
  assert.equal(result.scoreId, "score-1");
  assert.equal(result.success, true);
  assert.equal(result.error, "");
});

test("scores.submitBatch calls createScore sequentially and shapes results", async () => {
  const calls: Array<Record<string, unknown>> = [];
  let active = 0;
  const raw = {
    createScore: async (request: Record<string, unknown>) => {
      assert.equal(active, 0);
      active++;
      calls.push(request);
      await Promise.resolve();
      assert.equal(active, 1);
      active--;
      if (request.name === "failed") {
        throw new Error("rejected score");
      }
      return { score: { id: `score-${request.name}` } };
    },
  } as unknown as ConstructorParameters<typeof Scores>[0];

  const scores = new Scores(raw);
  const result = await scores.submitBatch({
    scores: [
      {
        traceId: "trace-1",
        name: "first",
        dataType: ScoreDataType.BOOLEAN,
        booleanValue: true,
        source: ScoreSource.ANNOTATION,
      },
      {
        traceId: "trace-1",
        name: "failed",
        dataType: ScoreDataType.CATEGORICAL,
        stringValue: "bad",
        source: ScoreSource.EVAL,
      },
    ],
  } as never);

  assert.deepEqual(calls, [
    {
      traceId: "trace-1",
      observationId: undefined,
      name: "first",
      dataType: "BOOLEAN",
      numericValue: undefined,
      stringValue: undefined,
      booleanValue: true,
      source: "ANNOTATION",
      comment: undefined,
    },
    {
      traceId: "trace-1",
      observationId: undefined,
      name: "failed",
      dataType: "CATEGORICAL",
      numericValue: undefined,
      stringValue: "bad",
      booleanValue: undefined,
      source: "EVAL",
      comment: undefined,
    },
  ]);
  assert.equal(result.successCount, 1);
  assert.equal(result.failureCount, 1);
  assert.equal(result.results[0]?.scoreId, "score-first");
  assert.equal(result.results[0]?.success, true);
  assert.equal(result.results[1]?.scoreId, "");
  assert.equal(result.results[1]?.success, false);
  assert.equal(result.results[1]?.error, "rejected score");
});

test("scores.getByTrace calls getTraceScores and maps the legacy response", async () => {
  let received: unknown;
  const raw = {
    getTraceScores: async (request: unknown) => {
      received = request;
      return {
        scores: [
          {
            id: "score-1",
            traceId: "trace-1",
            observationId: "span-1",
            name: "quality",
            source: "EVAL",
            dataType: "CATEGORICAL",
            stringValue: "good",
            comment: "probe",
            authorUserId: "user-1",
          },
        ],
      };
    },
  } as unknown as ConstructorParameters<typeof Scores>[0];

  const scores = new Scores(raw);
  const result = await scores.getByTrace({ traceId: "trace-1" } as never);

  assert.deepEqual(received, { traceId: "trace-1" });
  assert.equal(result.scores.length, 1);
  assert.equal(result.scores[0]?.id, "score-1");
  assert.equal(result.scores[0]?.source, ScoreSource.EVAL);
  assert.equal(result.scores[0]?.dataType, ScoreDataType.CATEGORICAL);
  assert.equal(result.scores[0]?.configId, "");
  assert.equal(result.scores[0]?.queueId, "");
  assert.equal(result.scores[0]?.environment, "");
});

test("scores.submit refuses fields TracesService cannot store", async () => {
  let called = false;
  const raw = {
    createScore: async () => {
      called = true;
      return { score: { id: "score-1" } };
    },
  } as unknown as ConstructorParameters<typeof Scores>[0];

  await assert.rejects(
    new Scores(raw).submit({
      traceId: "trace-1",
      name: "quality",
      dataType: ScoreDataType.NUMERIC,
      numericValue: 0.9,
      configId: "config-1",
      metadata: { team: "sdk" },
    } as never),
    /metadata, configId cannot be stored/,
  );
  assert.equal(called, false);
});

test("scores.submit stores an unset source as API", async () => {
  let received: Record<string, unknown> | undefined;
  const raw = {
    createScore: async (request: Record<string, unknown>) => {
      received = request;
      return { score: { id: "score-1" } };
    },
  } as unknown as ConstructorParameters<typeof Scores>[0];

  await new Scores(raw).submit({
    traceId: "trace-1",
    name: "quality",
    dataType: ScoreDataType.NUMERIC,
    numericValue: 1,
  } as never);
  assert.equal(received?.source, "API");
});

test("scores.submitBatch throws a call-wide failure instead of counting it", async () => {
  let calls = 0;
  const raw = {
    createScore: async () => {
      calls++;
      throw new AuthenticationError("invalid API key");
    },
  } as unknown as ConstructorParameters<typeof Scores>[0];

  await assert.rejects(
    new Scores(raw).submitBatch({
      scores: [
        { traceId: "t", name: "a", dataType: ScoreDataType.BOOLEAN, booleanValue: true },
        { traceId: "t", name: "b", dataType: ScoreDataType.BOOLEAN, booleanValue: false },
      ],
    } as never),
    AuthenticationError,
  );
  assert.equal(calls, 1);
});

test("scores.submitBatch checks every item before sending any", async () => {
  let calls = 0;
  const raw = {
    createScore: async () => {
      calls++;
      return { score: { id: "x" } };
    },
  } as unknown as ConstructorParameters<typeof Scores>[0];

  await assert.rejects(
    new Scores(raw).submitBatch({
      scores: [
        { traceId: "t", name: "ok", dataType: ScoreDataType.BOOLEAN, booleanValue: true },
        { traceId: "t", name: "bad", dataType: ScoreDataType.BOOLEAN, booleanValue: true, queueId: "q" },
      ],
    } as never),
    /queueId cannot be stored/,
  );
  assert.equal(calls, 0);
});
