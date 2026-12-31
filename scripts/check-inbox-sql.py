"""Parse SQL and every procedural body without connecting to a database.

Run with pglast 5.10 (PostgreSQL 15 grammar) or newer installed in the interpreter.
"""
from collections import Counter
from pathlib import Path
import sys

from pglast import ast, parse_plpgsql, parse_sql
from pglast.stream import RawStream

root = Path(__file__).resolve().parent.parent
prefixes = Counter(p.name.split("_", 1)[0] for p in root.glob("db/migrations/*.sql"))
duplicates = sorted(prefix for prefix, count in prefixes.items() if count > 1)
if duplicates:
    raise SystemExit(f"Duplicate migration timestamps: {duplicates}")
print(f"PASS: {len(prefixes)} unique migration timestamps")
inbox_files = sorted(root.glob("db/migrations/*_crm_inbox*.sql"))
if len(inbox_files) != 2:
    raise SystemExit("Expected both CRM inbox migrations")
files = [Path(p).resolve() for p in sys.argv[1:]] or inbox_files + [root / "db/tests/crm_inbox.sql"]
bodies = statements = 0
for file in files:
    parsed = parse_sql(file.read_text())
    for raw in parsed:
        node = raw.stmt
        language = None
        if isinstance(node, ast.CreateFunctionStmt):
            language = next((o.arg.sval for o in node.options if o.defname == "language"), None)
        if isinstance(node, ast.DoStmt) or language == "plpgsql":
            parse_plpgsql(RawStream()(raw))
            bodies += 1
    statements += len(parsed)
    print(f"Parsed {file.relative_to(root)}: {len(parsed)} statements")

# Prove the checker includes procedural bodies, not just CREATE FUNCTION syntax.
bad = "CREATE FUNCTION sample() RETURNS void LANGUAGE plpgsql AS $$ BEGIN IF true AND CASE WHEN true THEN true ELSE false END THEN NULL; END IF; END $$;"
try:
    parse_plpgsql(bad)
except Exception:
    pass
else:
    raise SystemExit("PL/pgSQL parser did not reject the CASE/IF regression")
print(f"PASS: {statements} statements and {bodies} PL/pgSQL bodies; no database accessed")
