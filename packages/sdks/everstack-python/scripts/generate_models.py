#!/usr/bin/env python3
"""Model Type Generator for the Python SDK.

Reads the model catalog from data/catalog/models.yaml and generates
Python type aliases for type-safe model autocomplete.

Usage: python scripts/generate_models.py
"""

from __future__ import annotations

import sys
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Dict, List

try:
    import yaml
except ImportError:
    print("PyYAML required: pip install pyyaml", file=sys.stderr)
    sys.exit(1)

SCRIPT_DIR = Path(__file__).resolve().parent
CATALOG_PATH = SCRIPT_DIR.parent.parent.parent.parent / "data" / "catalog" / "models.yaml"
OUTPUT_PATH = SCRIPT_DIR.parent / "src" / "everstack" / "generated" / "models.py"


def to_title_case(s: str) -> str:
    return "".join(w.capitalize() for w in s.replace("-", "_").split("_"))


def generate(catalog: Dict[str, Any]) -> str:
    lines: List[str] = [
        "# AUTO-GENERATED FILE - DO NOT EDIT DIRECTLY",
        "# Generated from data/catalog/models.yaml",
        f"# Last generated: {datetime.now(timezone.utc).isoformat()}",
        "",
        "from __future__ import annotations",
        "",
        "from typing import List, Literal, NamedTuple, Optional, Sequence, Tuple, Union",
        "",
        "",
        "Capability = Literal[",
        '    "chat", "embeddings", "function_calling", "vision",',
        '    "extended_thinking", "computer_use", "reasoning", "rerank", "completions",',
        '    "audio",',
        "]",
        "",
        'Status = Literal["stable", "experimental", "preview"]',
        "",
        "",
    ]

    provider_type_names: List[str] = []
    all_model_ids: List[str] = []
    metadata_entries: List[Dict[str, Any]] = []

    providers = catalog.get("providers", {})
    for provider_id in sorted(providers):
        provider = providers[provider_id]
        models = provider.get("models") or []
        active = [m for m in models if m.get("status") != "deprecated"]
        active.sort(key=lambda m: m["name"])

        if not active:
            continue

        type_name = f"{to_title_case(provider_id)}Model"
        provider_type_names.append(type_name)

        literals = [f'    "@{provider_id}/{m["name"]}"' for m in active]
        lines.append(f"{type_name} = Literal[")
        lines.append(",\n".join(literals) + ",")
        lines.append("]")
        lines.append("")

        for m in active:
            full_id = f"@{provider_id}/{m['name']}"
            all_model_ids.append(full_id)
            metadata_entries.append(
                {
                    "id": full_id,
                    "provider": provider_id,
                    "model": m["name"],
                    "display_name": m.get("display_name", m["name"]),
                    "capabilities": m.get("capabilities", []),
                    "max_tokens": m.get("max_tokens", 0),
                    "status": m.get("status", "stable"),
                }
            )

    # AllModels union
    if provider_type_names:
        lines.append("AllModels = Union[")
        lines.append("    " + ", ".join(provider_type_names) + ",")
        lines.append("]")
    else:
        lines.append("AllModels = str")
    lines.append("")

    # Provider literal
    provider_ids = sorted(p for p in providers if providers[p].get("models"))
    lines.append("Provider = Literal[")
    lines.append("    " + ", ".join(f'"{p}"' for p in provider_ids) + ",")
    lines.append("]")
    lines.append("")

    # All models list
    all_model_ids.sort()
    lines.append("")
    lines.append("ALL_MODELS: Tuple[str, ...] = (")
    for mid in all_model_ids:
        lines.append(f'    "{mid}",')
    lines.append(")")
    lines.append("")

    # Metadata NamedTuple
    lines.append("")
    lines.append("class ModelMetadata(NamedTuple):")
    lines.append("    id: str")
    lines.append("    provider: str")
    lines.append("    model: str")
    lines.append("    display_name: str")
    lines.append("    capabilities: Sequence[Capability]")
    lines.append("    max_tokens: int")
    lines.append("    status: Status")
    lines.append("")

    # Metadata list
    metadata_entries.sort(key=lambda m: m["id"])
    lines.append("")
    lines.append("MODEL_METADATA: Tuple[ModelMetadata, ...] = (")
    for m in metadata_entries:
        caps = ", ".join(f'"{c}"' for c in m["capabilities"])
        lines.append("    ModelMetadata(")
        lines.append(f'        id="{m["id"]}",')
        lines.append(f'        provider="{m["provider"]}",')
        lines.append(f'        model="{m["model"]}",')
        lines.append(f'        display_name="{m["display_name"]}",')
        lines.append(f"        capabilities=({caps},),")
        lines.append(f'        max_tokens={m["max_tokens"]},')
        lines.append(f'        status="{m["status"]}",')
        lines.append("    ),")
    lines.append(")")
    lines.append("")

    # Helper functions
    lines.append("")
    lines.append("def get_model_metadata(model_id: str) -> Optional[ModelMetadata]:")
    lines.append('    """Get metadata for a specific model."""')
    lines.append("    for m in MODEL_METADATA:")
    lines.append("        if m.id == model_id:")
    lines.append("            return m")
    lines.append("    return None")
    lines.append("")
    lines.append("")
    lines.append("def get_models_by_provider(provider: str) -> List[ModelMetadata]:")
    lines.append('    """Get all models for a specific provider."""')
    lines.append("    return [m for m in MODEL_METADATA if m.provider == provider]")
    lines.append("")
    lines.append("")
    lines.append("def is_valid_model(model_id: str) -> bool:")
    lines.append('    """Check if a string is a valid model identifier."""')
    lines.append("    return model_id in ALL_MODELS")
    lines.append("")

    return "\n".join(lines)


def main() -> None:
    print(f"Reading catalog from: {CATALOG_PATH}")

    if not CATALOG_PATH.exists():
        print(f"Catalog file not found: {CATALOG_PATH}", file=sys.stderr)
        sys.exit(1)

    catalog = yaml.safe_load(CATALOG_PATH.read_text())

    providers = catalog.get("providers", {})
    print(f"Found providers: {', '.join(sorted(providers))}")

    output = generate(catalog)

    OUTPUT_PATH.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT_PATH.write_text(output)
    print(f"Generated: {OUTPUT_PATH}")

    total = sum(
        len([m for m in p.get("models", []) if m.get("status") != "deprecated"])
        for p in providers.values()
    )
    print(f"Total models: {total}")


if __name__ == "__main__":
    main()
