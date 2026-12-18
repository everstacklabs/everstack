import { readdirSync } from "node:fs";
import { join, sep } from "node:path";
import { fileURLToPath } from "node:url";

export const CONTENT_DIR = fileURLToPath(
  new URL("../content/docs/", import.meta.url),
);

// Prerender the same pages we publish in the sitemap. Link crawling alone
// misses endpoints that are absent from a section's navigation.
export function docsPages() {
  return readdirSync(CONTENT_DIR, { encoding: "utf8", recursive: true })
    .filter((file) => file.endsWith(".mdx"))
    .sort()
    .map((file) => {
      const path = file
        .split(sep)
        .join("/")
        .replace(/\.mdx$/, "");
      const url = `/${path}`.replace(/\/index$/, "") || "/";
      return { file: join(CONTENT_DIR, file), url };
    });
}
