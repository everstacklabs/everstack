import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import test from "node:test";
import { CONTENT_DIR, docsPages } from "../../scripts/docs-pages";
import { docsImageMeta } from "./docs-image";
import docsCards from "./section-cards.json";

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

test("nested pages use the corresponding product artwork", () => {
  for (const [slugs, card] of [
    [["getting-started", "gateway", "caching"], "gateway"],
    [["api-reference", "gateway", "chat-completion"], "gateway"],
    [["api-reference", "agents", "wake-agent"], "agents"],
    [["getting-started", "studio", "overview"], "workflows"],
    [["api-reference", "sandbox"], "sandboxes"],
    [["sdks", "python"], "compatibility--sdks"],
    [["cli", "sandbox"], "cli"],
    [
      ["getting-started", "observability", "coding-agents", "codex"],
      "observability",
    ],
  ] as const) {
    const image = docsImageMeta(slugs).find(
      (tag) => tag.property === "og:image",
    );
    assert.equal(image?.content, `https://everstack.ai/og/${card}.jpg`);
  }
});

test("sections without product pages use matching documentation cards", () => {
  for (const [slugs, card] of [
    [[], "docs"],
    [["future-section", "overview"], "docs"],
    [["getting-started", "installation"], "getting-started"],
    [["getting-started", "authentication"], "auth"],
    [["getting-started", "vault", "provider-keys"], "api-keys"],
    [["api-reference", "api-keys", "get-api-key"], "api-keys"],
    [
      [
        "api-reference",
        "config",
        "validate-yaml-validates-a-yaml-configuration-string",
      ],
      "config",
    ],
    [["api-reference", "memory", "query-collection"], "memory"],
    [["getting-started", "functions", "execution-modes"], "functions"],
    [["getting-started", "storage", "backends"], "storage"],
    [["getting-started", "voice", "speech-to-text"], "voice"],
    [["deployment", "docker"], "deployment"],
  ] as const) {
    const tags = docsImageMeta(slugs);
    const url = `https://docs.everstack.ai/og/${card}.jpg`;
    assert.equal(tags.find((tag) => tag.property === "og:image")?.content, url);
    assert.equal(
      tags.find((tag) => tag.name === "twitter:image")?.content,
      url,
    );
  }
});

test("each page has an existing card and only the docs root uses the default", () => {
  const landing = new URL("../../../landing/", import.meta.url);
  // The public Community Edition includes docs without the marketing site.
  const cards = existsSync(landing)
    ? new Set(
        Object.values(
          JSON.parse(
            readFileSync(new URL("src/lib/og-cards.json", landing), "utf8"),
          ),
        ),
      )
    : undefined;
  for (const { url } of docsPages()) {
    const tags = docsImageMeta(url.split("/").filter(Boolean));
    const image = tags.find((tag) => tag.property === "og:image")?.content;
    assert.ok(image, url);
    const { origin, pathname } = new URL(image);
    if (origin === "https://docs.everstack.ai") {
      const card = pathname.match(/^\/og\/([\w-]+)\.jpg$/)?.[1];
      assert.ok(card && Object.hasOwn(docsCards, card), image);
      assert.equal(card === "docs", url === "/", url);
      assert.ok(
        existsSync(new URL(`../../public${pathname}`, import.meta.url)),
        image,
      );
    } else {
      assert.equal(origin, "https://everstack.ai");
      assert.notEqual(pathname, "/og/home.jpg", url);
      assert.match(pathname, /^\/og\/[\w-]+\.jpg$/);
      if (cards) {
        assert.ok(cards.has(pathname), `Unlisted card for ${url}: ${pathname}`);
        assert.ok(existsSync(new URL(`public${pathname}`, landing)), pathname);
      }
    }
  }
});

test("both forms of each section URL lead to its first published guide", () => {
  const rules = readFileSync(
    new URL("../../public/_redirects", import.meta.url),
    "utf8",
  );
  const redirects = new Map(
    rules
      .split("\n")
      .filter((line) => line.startsWith("/"))
      .map((line) => {
        const [from, to] = line.split(/\s+/);
        return [from, to] as const;
      }),
  );
  const pages = new Set(docsPages().map(({ url }) => url));
  const parents = new Set(
    Array.from(pages, (url) => url.slice(0, url.lastIndexOf("/"))),
  );
  for (const folder of parents) {
    if (!folder || pages.has(folder)) continue;
    const {
      pages: [first],
    } = JSON.parse(
      readFileSync(join(CONTENT_DIR, folder, "meta.json"), "utf8"),
    );
    const guide = `${folder}/${first}`;
    assert.ok(pages.has(guide), guide);
    assert.equal(redirects.get(folder), `${guide}/`, folder);
    assert.equal(redirects.get(`${folder}/`), `${guide}/`, folder);
  }
});
