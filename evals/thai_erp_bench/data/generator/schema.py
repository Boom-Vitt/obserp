# SPDX-License-Identifier: Apache-2.0
import sqlite3
from contextlib import closing
from pathlib import Path

DATA = Path(__file__).resolve().parents[1]


def build_database(path, invoices):
    with closing(sqlite3.connect(path)) as db, db:
        db.executescript((DATA / "schemas/erp.sql").read_text(encoding="utf-8"))
        for index, gold in enumerate(invoices, 1):
            buyer = gold["buyer"]
            db.execute("INSERT INTO customers VALUES (?, ?, ?)",
                       (buyer["id"], buyer["name"], buyer["tax_id"]))
            line = gold["lines"][0]
            item_id = f"SYN-ITEM-{index:03}"
            db.execute("INSERT INTO items VALUES (?, ?, ?)",
                       (item_id, line["description"], line["unit_price_satang"]))
            db.execute("INSERT INTO invoices VALUES (?, ?, ?, ?, ?, ?)",
                       (gold["invoice_number"], buyer["id"], gold["date_ce"],
                        gold["net_satang"], gold["vat_satang"], gold["total_satang"]))
            db.execute("INSERT INTO invoice_lines VALUES (?, ?, ?, ?)",
                       (gold["invoice_number"], item_id, line["quantity"], line["amount_satang"]))
            journal_id = f"SYN-JRN-{index:03}"
            db.execute("INSERT INTO journals VALUES (?, ?)", (journal_id, gold["invoice_number"]))
            db.executemany("INSERT INTO journal_lines VALUES (?, ?, ?, ?)", [
                (journal_id, "receivable", gold["total_satang"], 0),
                (journal_id, "revenue", 0, gold["net_satang"]),
                (journal_id, "output_vat", 0, gold["vat_satang"]),
            ])
            db.execute("INSERT INTO withholding VALUES (?, ?)",
                       (gold["invoice_number"], (gold["net_satang"] * 3 + 50) // 100))
        db.execute("INSERT INTO vat_returns VALUES (?, ?)",
                   ("2026-11", sum(g["vat_satang"] for g in invoices)))


def query(path, sql, parameters=()):
    with closing(sqlite3.connect(Path(path).resolve().as_uri() + "?mode=ro", uri=True)) as db:
        db.execute("PRAGMA query_only = ON")
        db.row_factory = sqlite3.Row
        return [dict(row) for row in db.execute(sql, parameters)]
