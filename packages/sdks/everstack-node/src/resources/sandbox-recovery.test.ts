import assert from "node:assert/strict";
import { test } from "node:test";
import { waitForRecovery } from "./sandbox-recovery.js";

test("protection waits for a durable point, not request acceptance", async () => {
  const initial = {
    operationId: "operation",
    state: "queued",
    checkpointId: "",
  };
  let calls = 0;
  const ready = await waitForRecovery(
    initial,
    async (id) => {
      assert.equal(id, initial.operationId);
      return {
        ...initial,
        state: ++calls === 1 ? "capturing" : "completed",
        checkpointId: calls === 1 ? "" : "point",
      };
    },
    { intervalMs: 1 },
  );
  assert.equal(calls, 2);
  assert.equal(ready.checkpointId, "point");
});

test("failure and cancellation never pass the protection gate", async () => {
  const initial = {
    operationId: "operation",
    state: "queued",
    checkpointId: "",
  };
  let action = false;
  await assert.rejects(async () => {
    await waitForRecovery(
      initial,
      async () => ({ ...initial, state: "failed" }),
      { intervalMs: 1 },
    );
    action = true;
  }, /failed/);
  assert.equal(action, false);
  const controller = new AbortController();
  const pending = waitForRecovery(
    initial,
    async () => {
      throw new Error("must not poll");
    },
    { signal: controller.signal },
  );
  controller.abort(new Error("caller canceled"));
  await assert.rejects(pending, /caller canceled/);
  assert.equal(action, false);
});
