"""Bounded, read-only execution of untrusted SQL against synthetic fixtures."""
import sqlite3
from contextlib import closing
from pathlib import Path


SAFE_FUNCTIONS = frozenset(("count", "sum", "avg", "min", "max", "total", "round", "abs",
                            "coalesce", "ifnull", "nullif", "lower", "upper", "length",
                            "substr", "substring", "trim", "date", "strftime"))


def execute(path, sql):
    if not isinstance(sql, str) or not sql.strip() or len(sql) > 20000:
        raise ValueError("sql_execution_error")

    def authorize(action, first, second, database, trigger):
        if action in (sqlite3.SQLITE_SELECT, sqlite3.SQLITE_READ, sqlite3.SQLITE_RECURSIVE):
            return sqlite3.SQLITE_OK
        if action == sqlite3.SQLITE_FUNCTION and second in SAFE_FUNCTIONS:
            return sqlite3.SQLITE_OK
        return sqlite3.SQLITE_DENY

    with closing(sqlite3.connect(Path(path).resolve().as_uri() + "?mode=ro", uri=True)) as db:
        db.execute("PRAGMA query_only = ON")
        db.set_authorizer(authorize)
        ticks = 0

        def budget():
            nonlocal ticks
            ticks += 1
            return int(ticks > 1000)

        db.set_progress_handler(budget, 1000)
        db.setlimit(sqlite3.SQLITE_LIMIT_LENGTH, 1000000)
        try:
            cursor = db.execute(sql)
            names = [column[0] for column in cursor.description or []]
            if not names or len(names) != len(set(names)):
                raise ValueError("sql_execution_error")
            rows = cursor.fetchmany(10001)
            if len(rows) > 10000:
                raise ValueError("sql_execution_error")
            return [dict(zip(names, row)) for row in rows]
        except sqlite3.Error:
            raise ValueError("sql_execution_error") from None
