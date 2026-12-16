import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import test from "node:test";
import { docsPages } from "../../scripts/docs-pages";
import { docsImageMeta } from "./docs-image";

test("MCP guides and API references share the integrations card on X and Open Graph", () => {
  const image = "https://everstack.ai/og/compatibility--integrations.jpg";
  for (const slugs of [
    ["getting-started", "mcp", "agent-tools"],
    ["api-reference", "mcp", "call-tool"],
  ]) {
    const tags = Object.fromEntries(
      docsImageMeta(slugs).map((tag) => [
        tag.property ?? tag.name,
        tag.content,
      ]),
    );
    assert.equal(tags["og:image"], image);
    assert.equal(tags["twitter:image"], image);
    assert.equal(tags["og:image:type"], "image/jpeg");
    assert.equal(tags["og:image:width"], "1200");
    assert.equal(tags["og:image:height"], "630");
    assert.ok(tags["og:image:alt"]);
    assert.equal(tags["twitter:image:alt"], tags["og:image:alt"]);
  }
});

test("docs use the section card or fall back to the Everstack home card", () => {
  for (const [slugs, card] of [
    [["getting-started", "gateway", "caching"], "gateway"],
    [["api-reference", "gateway", "chat-completion"], "gateway"],
    [["api-reference", "agents", "wake-agent"], "agents"],
    [["getting-started", "studio", "overview"], "workflows"],
    [["api-reference", "sandbox"], "sandboxes"],
    [["sdks", "python"], "compatibility--sdks"],
    [["cli", "sandbox"], "cli"],
    [["getting-started", "installation"], "home"],
    [["future-section", "overview"], "home"],
    [[], "home"],
  ] as const) {
    const image = docsImageMeta(slugs).find(
      (tag) => tag.property === "og:image",
    );
    assert.equal(image?.content, `https://everstack.ai/og/${card}.jpg`);
  }
});

test("every documentation image exists in the landing card catalog and on disk", () => {
  const landing = new URL("../../../landing/", import.meta.url);
  const manifest = JSON.parse(
    readFileSync(new URL("src/lib/og-cards.json", landing), "utf8"),
  );
  const cards = new Set(Object.values(manifest));
  for (const { url } of docsPages()) {
    const tags = docsImageMeta(url.split("/").filter(Boolean));
    const image = tags.find((tag) => tag.property === "og:image")?.content;
    assert.ok(image, url);
    const { pathname } = new URL(image);
    assert.ok(cards.has(pathname), `Unlisted card for ${url}: ${pathname}`);
    assert.ok(existsSync(new URL(`public${pathname}`, landing)), pathname);
  }
});
