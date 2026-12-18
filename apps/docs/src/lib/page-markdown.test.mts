import assert from "node:assert/strict";
import test from "node:test";
import { markdownPath, mdxToMarkdown, pageMarkdown } from "./page-markdown";

test("tabs become labelled sections and keep their code", () => {
  const md = mdxToMarkdown(
    [
      "<Tabs items={['CLI', 'curl']}>",
      '<Tab value="CLI">',
      "",
      "```bash",
      "evs sandbox create",
      "```",
      "",
      "</Tab>",
      '<Tab value="curl">',
      "```bash",
      "curl -X POST https://example/v1/sandbox",
      "```",
      "</Tab>",
      "</Tabs>",
    ].join("\n"),
  );
  assert.match(md, /\*\*CLI\*\*\n\n```bash\nevs sandbox create\n```/);
  assert.match(md, /\*\*curl\*\*/);
  assert.doesNotMatch(md, /<\/?Tabs?/);
});

test("cards become a link list, single and multi line", () => {
  const md = mdxToMarkdown(
    [
      "<Cards>",
      '<Card title="Lifecycle" href="/sandboxes/lifecycle">Stop and start.</Card>',
      '<Card title="Limits" href="/sandboxes/limits">',
      "  Every limit in one table.",
      "</Card>",
      '<Card title="Isolation" href="/sandboxes/isolation" description="The boundary." />',
      "</Cards>",
    ].join("\n"),
  );
  assert.equal(
    md,
    [
      "- [Lifecycle](/sandboxes/lifecycle): Stop and start.",
      "- [Limits](/sandboxes/limits): Every limit in one table.",
      "- [Isolation](/sandboxes/isolation): The boundary.",
    ].join("\n"),
  );
});

test("callouts become labelled blockquotes", () => {
  const md = mdxToMarkdown(
    ['<Callout type="warn">', "Stop keeps /workspace only.", "</Callout>"].join(
      "\n",
    ),
  );
  assert.equal(md, "> **Warning:**\n> Stop keeps /workspace only.");
  assert.equal(
    mdxToMarkdown('<Callout type="info">Inline note.</Callout>'),
    "> **Note:** Inline note.",
  );
});

test("JSX-looking text inside code fences is left alone", () => {
  const src = [
    "```tsx",
    "<Tabs items={['a']}>",
    "import x from 'y'",
    "```",
  ].join("\n");
  assert.equal(mdxToMarkdown(src), src);
});

test("a page carries its title and lead, and maps to a .md path", () => {
  const md = pageMarkdown({
    title: "Lifecycle",
    description: "Stop, start and delete.",
    body: "import { X } from 'y';\n\n## Stop",
  });
  assert.equal(md, "# Lifecycle\n\n> Stop, start and delete.\n\n## Stop\n");
  assert.equal(markdownPath("/"), "/index.md");
  assert.equal(markdownPath("/sandboxes/lifecycle"), "/sandboxes/lifecycle.md");
});
