"""Validate synthetic ImpactGuard graphs against the published JSON Schema."""

import argparse
import json
import sys
from pathlib import Path

from jsonschema import Draft202012Validator, FormatChecker, ValidationError, validators


ROOT = Path(__file__).resolve().parents[1]


def read_json(path):
    with path.open(encoding="utf-8") as source:
        return json.load(source)


def check_utf8_bytes(validator, limit, value, schema):
    if not validator.is_type(value, "string"):
        return
    try:
        size = len(value.encode("utf-8"))
    except UnicodeEncodeError:
        yield ValidationError("invalid Unicode component ID")
        return
    if size > limit:
        yield ValidationError(f"component ID exceeds {limit} UTF-8 bytes")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("graphs", type=Path, nargs="*", help="default: bundled graph fixtures")
    graphs = parser.parse_args().graphs
    if not graphs:
        fixtures = ROOT / "fixtures"
        graphs = [fixtures / "homelab.json"]
        graphs.extend(
            path for path in sorted((fixtures / "cases").glob("*.json"))
            if path.name != "expected-cases.json"
        )

    schema = read_json(ROOT / "schemas" / "graph.schema.json")
    Draft202012Validator.check_schema(schema)
    graph_validator = validators.extend(Draft202012Validator, {"x-maxUtf8Bytes": check_utf8_bytes})
    # Selecting date-time explicitly fails if its optional checker is unavailable.
    validator = graph_validator(schema, format_checker=FormatChecker(formats=["date-time"]))

    passed = True
    for path in graphs:
        try:
            graph = read_json(path)
        except (OSError, ValueError) as error:
            print(f"{path}: cannot read graph JSON ({type(error).__name__})", file=sys.stderr)
            passed = False
            continue

        failures = list(validator.iter_errors(graph))
        if failures:
            for error in failures:
                print(f"{path}: {error.json_path} failed {error.validator} validation", file=sys.stderr)
            passed = False
        else:
            print(f"{path.name}: graph schema valid")
    return 0 if passed else 1


if __name__ == "__main__":
    sys.exit(main())
