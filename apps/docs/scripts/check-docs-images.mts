import assert from "node:assert/strict";
import { readFile, stat } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

// Link unfurlers read the deployed HTML without running our JavaScript. Check
// the sitemap, not just the files on disk, so a skipped page also fails CI.
const output = fileURLToPath(new URL("../dist/client", import.meta.url));
const sitemap = await readFile(join(output, "sitemap.xml"), "utf8");
const paths = new Set(
  Array.from(
    sitemap.matchAll(/<loc>([^<]+)<\/loc>/g),
    ([, url]) => new URL(url).pathname,
  ),
);
assert.ok(paths.size, "Empty documentation sitemap");

const images = new Set<string>();
for (const url of paths) {
  const file = join(output, url, "index.html");
  const html = await readFile(file, "utf8");
  const [head] = html.split("</head>", 1);
  const meta = head.match(/<meta\b[^>]*>/g) ?? [];

  function content(attribute: "name" | "property", key: string) {
    const matches = meta.filter((tag) => tag.includes(`${attribute}="${key}"`));
    assert.equal(matches.length, 1, `${url} needs exactly one ${key}`);
    const value = matches[0].match(/\bcontent="([^"]+)"/)?.[1];
    assert.ok(value, `${url} has empty ${key}`);
    return value;
  }

  assert.equal(new URL(content("property", "og:url")).pathname, url);
  const image = content("property", "og:image");
  assert.match(image, /^https:\/\/everstack\.ai\/og\/[\w-]+\.jpg$/, url);
  assert.equal(content("property", "og:image:type"), "image/jpeg", url);
  assert.equal(content("property", "og:image:width"), "1200", url);
  assert.equal(content("property", "og:image:height"), "630", url);
  assert.equal(content("name", "twitter:image"), image, url);
  assert.equal(content("name", "twitter:card"), "summary_large_image", url);
  assert.equal(
    content("name", "twitter:image:alt"),
    content("property", "og:image:alt"),
    url,
  );
  images.add(image);

  // A copied link has to lead to a page with a card or a real download.
  for (const [, href] of html.matchAll(/<a\b[^>]*?\bhref="(\/(?!\/)[^"]*)"/g)) {
    const path = href.split(/[?#]/, 1)[0];
    if (paths.has(path.endsWith("/") ? path : `${path}/`)) continue;
    const asset = await stat(join(output, path)).catch(() => undefined);
    assert.ok(asset?.isFile(), `${url} links to missing ${href}`);
  }
}
console.log(
  `Checked social images on ${paths.size} docs pages (${images.size} cards)`,
);
