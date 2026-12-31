"""Syntax-only check: uv run --no-project --with pglast==8.7 python scripts/testing/check-company-games-sql.py"""

from pathlib import Path

import pglast
from pglast import ast, parse_plpgsql, parse_sql
from pglast.parser import ParseError
from pglast.stream import RawStream


root = Path(__file__).resolve().parents[2]
migration = root / "db/migrations/20261111100100_company_games_ranking.sql"
fixtures = root / "db/tests/company_games_ranking.sql"

# Prove this parser catches the IF/CASE delimiter failure before checking the migration.
probe = "create function public.company_syntax_probe() returns boolean language plpgsql as $$ begin if %s then return true; end if; return false; end; $$"
try:
    parse_plpgsql(probe % "true and case when true then true else false end")
except ParseError:
    pass
else:
    raise AssertionError("Parser accepted an unparenthesized CASE in an IF condition")
parse_plpgsql(probe % "true and (case when true then true else false end)")

functions = 0
blocks = 0
statements = parse_sql(migration.read_text(encoding="utf-8"))
print(f"Syntax parser: {pglast.__version__}, Postgres {pglast.get_postgresql_version()}")
for parsed in statements:
    statement = parsed.stmt
    if isinstance(statement, ast.CreateFunctionStmt):
        name = ".".join(part.sval for part in statement.funcname)
        options = {option.defname: option.arg for option in statement.options}
        language = options["language"].sval
        if language == "plpgsql":
            parse_plpgsql(RawStream()(statement))
        elif language == "sql":
            parse_sql(options["as"][0].sval)
        else:
            raise AssertionError(f"Unchecked function language: {language}")
        functions += 1
        print(f"PASS {name} ({language})")
    elif isinstance(statement, ast.DoStmt):
        parse_plpgsql(RawStream()(statement))
        blocks += 1
        print("PASS anonymous RLS block (plpgsql)")

assert functions and blocks, "Expected both function bodies and an anonymous RLS block"
fixture_statements = parse_sql(fixtures.read_text(encoding="utf-8"))
print(f"PASS {len(statements)} migration statements, {functions} functions, {blocks} anonymous block")
print(f"PASS {len(fixture_statements)} SQL fixture statements; no database connection or writes")
