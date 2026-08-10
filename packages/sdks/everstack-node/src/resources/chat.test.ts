import { strict as assert } from "node:assert";
import test from "node:test";

import { Completions } from "./chat.js";

test("chat completions forwards tool schemas", async () => {
  let captured: any;
  const raw = {
    async *chatCompletion(request: unknown) {
      captured = request;
      yield {
        id: "completion-1",
        model: "gpt-5.6",
        choices: [],
        usage: { promptTokens: 1, completionTokens: 1, totalTokens: 2 },
      };
    },
  } as unknown as ConstructorParameters<typeof Completions>[0];

  const completions = new Completions<string>(raw);
  await completions.create({
    model: "gpt-5.6",
    messages: [{ role: "user", content: "Calculate 6 * 7" }],
    tools: [
      {
        type: "function",
        function: {
          name: "calculate",
          parameters: {
            type: "object",
            properties: { expression: { type: "string" } },
            required: ["expression"],
          },
        },
      },
    ],
  });

  assert.deepEqual(captured.tools[0].function.parameters, {
    type: "object",
    properties: { expression: { type: "string" } },
    required: ["expression"],
  });
});
