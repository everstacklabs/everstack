import { strict as assert } from "node:assert";
import test from "node:test";

import { NotFoundError } from "../errors.js";
import { Agents } from "./agents.js";

test("agents.definitions.create forwards to createAgent", async () => {
  const calls: string[] = [];
  const response = { ok: true };

  const raw = {
    createAgent: async (request: unknown) => {
      calls.push("createAgent");
      return { ...response, request };
    },
  } as unknown as ConstructorParameters<typeof Agents>[0];

  const agents = new Agents(raw);
  const request = { name: "agent-1" } as never;
  const result = await agents.definitions.create(request);

  assert.deepEqual(calls, ["createAgent"]);
  assert.deepEqual(result, { ok: true, request });
});

test("agents.sessions.runTurn forwards to runTurn", async () => {
  const expected = { sessionStatus: 0 } as const;
  const raw = {
    runTurn: async () => expected,
  } as unknown as ConstructorParameters<typeof Agents>[0];

  const agents = new Agents(raw);
  const result = await agents.sessions.runTurn({} as never);

  assert.deepEqual(result, expected);
});

test("agents maps connect not found to NotFoundError", async () => {
  const raw = {
    getAgent: async () => {
      throw { code: 5, message: "missing" };
    },
  } as unknown as ConstructorParameters<typeof Agents>[0];

  const agents = new Agents(raw);

  await assert.rejects(async () => {
    await agents.definitions.get({} as never);
  }, NotFoundError);
});
