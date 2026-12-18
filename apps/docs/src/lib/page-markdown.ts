/**
 * Turn a docs page's MDX body into plain Markdown for `/<slug>.md`.
 *
 * Agents and `llms.txt` readers fetch these files instead of the rendered
 * HTML. The transform is line based and only understands the components our
 * pages use; anything it does not know is passed through unchanged, so a new
 * component degrades to visible JSX rather than lost content.
 */

const CALLOUT_LABEL: Record<string, string> = {
  warn: "Warning",
  warning: "Warning",
  error: "Warning",
  info: "Note",
  tip: "Tip",
};

function attr(tag: string, name: string): string | undefined {
  const m = tag.match(
    new RegExp(`${name}=(?:"([^"]*)"|'([^']*)'|\\{['"]([^'"]*)['"]\\})`),
  );
  return m ? (m[1] ?? m[2] ?? m[3]) : undefined;
}

export function mdxToMarkdown(body: string): string {
  const out: string[] = [];
  let inFence = false;
  let inCallout = false;
  let card: { title: string; href: string; text: string[] } | null = null;

  for (const line of body.split("\n")) {
    const trimmed = line.trim();

    if (/^(```|~~~)/.test(trimmed)) inFence = !inFence;
    if (inFence || /^(```|~~~)/.test(trimmed)) {
      out.push(inCallout ? `> ${line}` : line);
      continue;
    }

    if (/^(import|export)\s/.test(trimmed)) continue;

    if (card) {
      const end = trimmed.indexOf("</Card>");
      if (end === -1) {
        if (trimmed) card.text.push(trimmed);
        continue;
      }
      const tail = trimmed.slice(0, end).trim();
      if (tail) card.text.push(tail);
      const text = card.text.join(" ");
      out.push(`- [${card.title}](${card.href})${text ? `: ${text}` : ""}`);
      card = null;
      continue;
    }

    const cardOpen = trimmed.match(/^<Card\b[^>]*?(\/?)>(.*)$/);
    if (cardOpen) {
      const title = attr(trimmed, "title") ?? "";
      const href = attr(trimmed, "href") ?? "";
      if (cardOpen[1] === "/") {
        const desc = attr(trimmed, "description");
        out.push(`- [${title}](${href})${desc ? `: ${desc}` : ""}`);
        continue;
      }
      card = { title, href, text: [] };
      const rest = cardOpen[2];
      const end = rest.indexOf("</Card>");
      if (end !== -1) {
        const text = rest.slice(0, end).trim();
        out.push(`- [${title}](${href})${text ? `: ${text}` : ""}`);
        card = null;
      } else if (rest.trim()) {
        card.text.push(rest.trim());
      }
      continue;
    }

    const calloutOpen = trimmed.match(/^<Callout\b([^>]*)>(.*)$/);
    if (calloutOpen) {
      const label = CALLOUT_LABEL[attr(trimmed, "type") ?? "info"] ?? "Note";
      const title = attr(trimmed, "title");
      let rest = calloutOpen[2];
      const closes = rest.includes("</Callout>");
      rest = rest.replace("</Callout>", "").trim();
      out.push(`> **${title ?? label}:**${rest ? ` ${rest}` : ""}`);
      inCallout = !closes;
      continue;
    }
    if (inCallout) {
      if (trimmed.startsWith("</Callout>")) {
        inCallout = false;
        out.push("");
        continue;
      }
      out.push(trimmed ? `> ${trimmed}` : ">");
      continue;
    }

    const tab = trimmed.match(/^<Tab\b[^>]*>$/);
    if (tab) {
      const value = attr(trimmed, "value") ?? attr(trimmed, "title");
      if (value) out.push(`**${value}**`, "");
      continue;
    }
    const step = trimmed.match(/^<Step\b[^>]*>$/);
    if (step) continue;
    const accordion = trimmed.match(/^<Accordion\b[^>]*>$/);
    if (accordion) {
      const title = attr(trimmed, "title");
      if (title) out.push(`### ${title}`, "");
      continue;
    }

    if (
      /^<\/?(Tabs|Tab|Cards|Steps|Step|Accordions|Accordion)\b[^>]*>$/.test(
        trimmed,
      )
    ) {
      continue;
    }

    out.push(line);
  }

  return out
    .join("\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

/** The full `.md` document for one page: title, lead, body. */
export function pageMarkdown(page: {
  title: string;
  description: string;
  body: string;
}): string {
  const lead = page.description ? `\n\n> ${page.description}` : "";
  return `# ${page.title}${lead}\n\n${mdxToMarkdown(page.body)}\n`;
}

/** Where a page's Markdown copy is served, relative to the site root. */
export function markdownPath(pageUrl: string): string {
  return pageUrl === "/" ? "/index.md" : `${pageUrl}.md`;
}
