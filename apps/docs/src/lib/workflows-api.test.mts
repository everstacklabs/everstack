import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const spec = JSON.parse(
  readFileSync(new URL("../openapi/workflows.json", import.meta.url), "utf8"),
);

test("the workflow index links directly to each operation", () => {
  const base = new URL("../../content/docs/api-reference/", import.meta.url);
  const index = readFileSync(new URL("workflows.mdx", base), "utf8");
  const meta = JSON.parse(
    readFileSync(new URL("workflows/meta.json", base), "utf8"),
  );
  for (const slug of meta.pages) {
    const href = `/api-reference/workflows/${slug}`;
    assert.ok(index.includes(`](${href})`), `Missing link to ${href}`);
  }
});

function exampleFor(page: string) {
  const mdx = readFileSync(
    new URL(
      `../../content/docs/api-reference/workflows/${page}.mdx`,
      import.meta.url,
    ),
    "utf8",
  );
  const body = mdx.match(/defaultBody=\{\x60([\s\S]*?)\x60\}/)?.[1];
  assert.ok(body, "the playground should have an explicit example");
  return { mdx, example: JSON.parse(body) };
}

test("workflow testing uses a saved draft and never opts into external calls by default", () => {
  const { mdx, example } = exampleFor(
    "test-a-workflow-with-isolated-state-and-optional-pinned-outputs",
  );
  assert.deepEqual(
    example,
    spec.components.schemas.WorkflowsServiceTestWorkflowBody.example,
  );
  assert.equal(example.allowExternalCalls, false);
  assert.equal(example.nodes, undefined);
  assert.equal(example.edges, undefined);
  assert.equal(example.stopAfterNodeId, undefined);
  assert.match(mdx, /"allowExternalCalls": False/);
  assert.doesNotMatch(mdx, /"allowExternalCalls":\s*true/i);
  assert.match(mdx, /response\.iter_lines\(\)/);
  assert.match(mdx, /TextDecoderStream/);
  assert.doesNotMatch(mdx, /response\.json\(\)/);
});

test("the draft example cannot replace the user's canvas", () => {
  const { example } = exampleFor(
    "save-workflow-draft-without-creating-a-version-event",
  );
  assert.deepEqual(
    example,
    spec.components.schemas.WorkflowsServiceSaveWorkflowDraftBody.example,
  );
  assert.equal(example.replaceGraph, false);
  assert.equal(example.nodes, undefined);
  assert.equal(example.edges, undefined);
  assert.equal(example.viewport, undefined);
});
