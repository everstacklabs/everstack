import docsCards from "./section-cards.json";

// Reuse the landing site's artwork for sections with a product page.
function productCard(section: string) {
  switch (section) {
    case "mcp":
    case "integrations":
      return [
        "compatibility--integrations",
        "Integrations for tools, channels and data",
      ];
    case "providers":
      return [
        "compatibility--model-providers",
        "Model providers, on your own keys",
      ];
    case "sdks":
      return ["compatibility--sdks", "SDKs for Python, TypeScript and Go"];
    case "cli":
      return ["cli", "Everstack from your terminal"];
    case "agents":
    case "openai-agents":
    case "openai-agents-rest":
      return ["agents", "A runtime for stateful agents"];
    case "sandbox":
    case "sandboxes":
    case "functions-vs-sandboxes":
      return ["sandboxes", "Isolated sandboxes for code your agents write"];
    case "studio":
    case "workflows":
      return ["workflows", "Workflows that chain agents, tools and models"];
    case "gateway":
      return ["gateway", "An AI gateway for every model you use"];
    case "guardrails":
      return ["guardrails", "Guardrails enforced at the gateway"];
    case "observability":
      return ["observability", "Traces for every request, agent and tool call"];
    case "evaluations":
      return [
        "evaluations",
        "Evaluations that catch a regression before release",
      ];
  }
}

function docsCard(section: string): keyof typeof docsCards {
  switch (section) {
    case "installation":
    case "quickstart":
      return "getting-started";
    case "authentication":
      return "auth";
    case "configuration":
      return "config";
    case "vault":
      return "api-keys";
    default:
      return Object.hasOwn(docsCards, section)
        ? (section as keyof typeof docsCards)
        : "docs";
  }
}

export function docsImageMeta([root = "docs", topic]: readonly string[]) {
  const section =
    root === "getting-started" || root === "api-reference"
      ? (topic ?? root)
      : root;
  const product = productCard(section);
  const card = docsCard(section);
  const url = product
    ? `https://everstack.ai/og/${product[0]}.jpg`
    : `https://docs.everstack.ai/og/${card}.jpg`;
  const caption = product?.[1] ?? docsCards[card].title;
  const alt = caption.startsWith("Everstack ")
    ? caption
    : `Everstack, ${caption}`;

  return [
    { property: "og:image", content: url },
    { property: "og:image:alt", content: alt },
    { property: "og:image:type", content: "image/jpeg" },
    { property: "og:image:width", content: "1200" },
    { property: "og:image:height", content: "630" },
    { name: "twitter:image", content: url },
    { name: "twitter:image:alt", content: alt },
  ];
}
