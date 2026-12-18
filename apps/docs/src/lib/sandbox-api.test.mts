import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

function readPage(name: string) {
  return readFileSync(
    new URL(
      `../../content/docs/api-reference/agents/${name}.mdx`,
      import.meta.url,
    ),
    "utf8",
  );
}

test("sandbox examples distinguish unavailable compute from a measured zero", () => {
  assert.match(readPage("get-sandbox-overview"), /"computeUnavailable": true/);
  assert.match(
    readPage("get-sandbox-instance"),
    /"currentComputeUnavailable": true/,
  );
  const list = readPage("list-sandbox-instances");
  assert.match(list, /"currentComputeUnavailable": true/);
  // A raw object in the table is parsed as an MDX expression.
  const filter = list
    .split("\n")
    .find((line) => line.startsWith("| `labelFilter`"));
  assert.ok(
    filter?.includes(String.raw`\{"agent_id":"agt_123","env":"prod"\}`),
  );
});

test("volume size does not imply a hard limit or a storage charge", () => {
  const page = readPage("create-sandbox-volume");
  assert.match(page, /samples stored bytes/);
  assert.doesNotMatch(page, /usage-billed|capacity quota/);
});
