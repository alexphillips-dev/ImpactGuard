"""Validate emitted diagnostics using only the checkout's closed schemas."""

import argparse
import json
import sys
from pathlib import Path

from jsonschema import Draft202012Validator
from referencing import Registry, Resource


def schema_registry(root):
    sources = {}
    paths = [root / "support-bundle.schema.json", *sorted(root.glob("diagnostics*.schema.json"))]
    for path in paths:
        schema = json.loads(path.read_text(encoding="utf-8"))
        Draft202012Validator.check_schema(schema)
        sources[path.as_uri()] = Resource.from_contents(schema)
    return Registry().with_resources(sources.items())


def validate(document, root, registry):
    names = {
        "impactguard-diagnostics": "diagnostics.schema.json",
        "impactguard-support-bundle": "support-bundle.schema.json",
    }
    path = root / names[document["kind"]]
    Draft202012Validator({"$ref": path.as_uri()}, registry=registry).validate(document)
    if document["schema_version"] != "2.0":
        raise ValueError("The current output must use diagnostic format 2.0")
    if document["kind"] == "impactguard-diagnostics" and "inventory_detail" not in document:
        raise ValueError("The diagnostics response missed its inventory detail")
    print(f"{document['kind']} 2.0: schema valid")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--wire", action="store_true", help="Read the private worker's response framing from stdin")
    parser.add_argument("files", type=Path, nargs="*")
    args = parser.parse_args()
    if not (args.wire or args.files):
        parser.error("Supply --wire or a file")
    root = Path(__file__).resolve().parent.parent / "schemas"
    registry = schema_registry(root)
    if args.wire:
        if sys.stdin.readline() != "200\n" or sys.stdin.readline() != "\n":
            raise ValueError("Diagnostics worker returned an unexpected status or identity header")
        validate(json.load(sys.stdin), root, registry)
    for file in args.files:
        with file.open(encoding="utf-8") as source:
            validate(json.load(source), root, registry)


if __name__ == "__main__":
    main()
