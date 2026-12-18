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
const ids = new Map<string, Set<string>>();
const anchors = new Map<string, string>();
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
  assert.match(
    image,
    /^https:\/\/(?:docs\.)?everstack\.ai\/og\/[\w-]+\.jpg$/,
    url,
  );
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
  if (image.startsWith("https://docs.everstack.ai/") && !images.has(image)) {
    assert.ok(
      (await stat(join(output, new URL(image).pathname))).isFile(),
      image,
    );
  }
  images.add(image);

  // Cross-page anchors can point to pages we have not read yet. Check those
  // destinations after collecting the IDs from every published page.
  ids.set(
    url,
    new Set(Array.from(html.matchAll(/\sid="([^"]+)"/g), (m) => m[1])),
  );
  for (const [, href] of html.matchAll(
    /<a\b[^>]*?\bhref="((?:\/(?!\/)|#)[^"]*)"/g,
  )) {
    const target = new URL(href, `https://docs.everstack.ai${url}`);
    const path = target.pathname;
    const page = path.endsWith("/") ? path : `${path}/`;
    if (paths.has(page)) {
      assert.equal(path, page, `${url} links through a redirect to ${href}`);
      const id = target.hash
        ? decodeURIComponent(target.hash.slice(1))
        : target.searchParams.get("id");
      if (id) anchors.set(`${page}#${id}`, url);
      continue;
    }
    const asset = await stat(join(output, path)).catch(() => undefined);
    assert.ok(asset?.isFile(), `${url} links to missing ${href}`);
  }
}
for (const [target, from] of anchors) {
  const [path, id] = target.split("#");
  assert.ok(ids.get(path)?.has(id), `${from} links to missing ${target}`);
}
console.log(
  `Checked social images on ${paths.size} docs pages (${images.size} cards, ${anchors.size} anchors)`,
);
