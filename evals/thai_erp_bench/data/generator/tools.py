# SPDX-License-Identifier: Apache-2.0
from .schema import query

QUERIES = {
    "get_invoice": ("invoice_id", "SELECT * FROM invoices WHERE id = ? ORDER BY id"),
    "list_customer_invoices": ("customer_id", "SELECT * FROM invoices WHERE customer_id = ? ORDER BY id"),
    "get_customer": ("customer_id", "SELECT * FROM customers WHERE id = ? ORDER BY id"),
    "get_item": ("item_id", "SELECT * FROM items WHERE id = ? ORDER BY id"),
    "get_invoice_lines": ("invoice_id", "SELECT * FROM invoice_lines WHERE invoice_id = ? ORDER BY item_id"),
    "get_journal_lines": ("journal_id", "SELECT * FROM journal_lines WHERE journal_id = ? ORDER BY account"),
    "get_withholding": ("invoice_id", "SELECT * FROM withholding WHERE invoice_id = ? ORDER BY invoice_id"),
    "get_vat_return": ("period", "SELECT * FROM vat_returns WHERE period = ? ORDER BY period"),
}


def definitions():
    return [{"type": "function", "function": {
        "name": name, "description": f"{name.replace('_', ' ')} from the synthetic database by {argument}.",
        "strict": True,
        "parameters": {"type": "object", "properties": {
            argument: {"type": "string", "minLength": 1}},
            "required": [argument], "additionalProperties": False},
    }} for name, (argument, _) in QUERIES.items()]


def dispatch(path, name, arguments):
    if name not in QUERIES:
        raise ValueError("Unknown mock tool")
    argument, sql = QUERIES[name]
    if (not isinstance(arguments, dict) or set(arguments) != {argument}
            or not isinstance(arguments[argument], str) or not arguments[argument]):
        raise ValueError("Invalid mock tool arguments")
    return query(path, sql, (arguments[argument],))
