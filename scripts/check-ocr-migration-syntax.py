"""Parse SQL files and the OCR field validator without connecting to a database."""
import json
from pathlib import Path

from pglast import ast, parse_plpgsql, parse_sql, parser, split

ROOT = Path(__file__).resolve().parents[1]
SQL_ROOT = ROOT / "db"


def sql_source(path, active=()):
    path = path.resolve()
    if not path.is_relative_to(SQL_ROOT) or path in active:
        raise ValueError("SQL include is outside the project or recursive")
    lines = []
    for line in path.read_text(encoding="utf-8").splitlines(keepends=True):
        if line.startswith("\\ir "):
            lines.append(sql_source(path.parent / line[4:].strip(), (*active, path)))
        elif line.startswith("\\connect "):
            lines.append("\n")
        elif line.startswith("\\"):
            raise ValueError(f"Unsupported client directive in {path.name}")
        else:
            lines.append(line)
    return "".join(lines)


def embedded_tests(tree):
    if isinstance(tree, dict):
        call = tree.get("FuncCall", {})
        names = [part.get("String", {}).get("sval") for part in call.get("funcname", [])]
        if names and names[-1] in ("throws_ok", "lives_ok") and call.get("args"):
            constant = call["args"][0].get("A_Const", {}).get("sval", {}).get("sval")
            if constant is not None:
                yield constant
        for value in tree.values():
            yield from embedded_tests(value)
    elif isinstance(tree, list):
        for value in tree:
            yield from embedded_tests(value)


def main():
    version = parser.get_postgresql_version()
    if version[0] != 15:
        raise RuntimeError("Use pglast 5.10 to match the configured PostgreSQL 15 grammar")
    migrations = sorted((SQL_ROOT / "migrations").glob("*.sql"))
    tests = sorted((SQL_ROOT / "tests").glob("*.sql"))
    embedded = 0
    for path in [*migrations, *tests]:
        source = sql_source(path)
        parse_sql(source)
        if path.parent.name == "tests":
            for statement in embedded_tests(json.loads(parser.parse_sql_json(source))):
                parse_sql(statement)
                embedded += 1
    source = (SQL_ROOT / "migrations/20261111100000_audit_ocr_crosscheck.sql").read_text(encoding="utf-8")
    checked = 0
    for statement in split(source):
        node = parse_sql(statement)[0].stmt
        if isinstance(node, ast.CreateFunctionStmt) and [part.sval for part in node.funcname] == ["private", "valid_ocr_fields"]:
            parse_plpgsql(statement)
            checked += 1
    assert checked == 1, "OCR validator function must be checked exactly once"
    print(f"PASS PostgreSQL {version[0]}.{version[1]} grammar: {len(migrations)} migration envelopes, {len(tests)} SQL test envelopes, {embedded} embedded test statements, OCR validator body")
    print("Parser only; other function bodies, catalog dependencies, pgTAP behavior and RLS are not validated. Nothing executed against a database. Client includes expanded and connection directives omitted.")


if __name__ == "__main__":
    main()
