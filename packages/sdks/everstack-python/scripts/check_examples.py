"""Check example syntax, imports, client construction, and resource chains offline."""

import ast
import asyncio
import inspect
import os
import runpy
from pathlib import Path

from everstack import AsyncEverstack, Everstack


async def main():
    os.environ["EVERSTACK_BASE_URL"] = "https://example.test"
    os.environ["EVERSTACK_API_KEY"] = "example-key"
    paths = sorted((Path(__file__).resolve().parent.parent / "examples").glob("*.py"))
    chain_count = 0
    for path in paths:
        tree = ast.parse(path.read_text(), filename=str(path), feature_version=(3, 9))
        namespace = runpy.run_path(str(path))
        client_type = AsyncEverstack if "AsyncEverstack" in namespace else Everstack
        client = client_type()
        try:
            assert client._transport._base_url == "https://example.test"
            assert client._api_key == "example-key"
            for node in ast.walk(tree):
                if not isinstance(node, ast.Attribute):
                    continue
                attrs = []
                root = node
                while isinstance(root, ast.Attribute):
                    attrs.append(root.attr)
                    root = root.value
                if isinstance(root, ast.Name) and root.id == "client":
                    value = client
                    for attr in reversed(attrs):
                        value = getattr(value, attr)
                    chain_count += 1
        finally:
            result = client.close()
            if inspect.isawaitable(result):
                await result
            # The pytest example also constructs its own module-level client.
            if "client" in namespace:
                namespace["client"].close()
    print(
        f"Checked {len(paths)} examples: syntax, imports, construction, {chain_count} client attribute chains"
    )


if __name__ == "__main__":
    asyncio.run(main())
