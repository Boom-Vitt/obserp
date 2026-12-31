PRAGMA foreign_keys = ON;
CREATE TABLE customers (id TEXT PRIMARY KEY, name TEXT NOT NULL, tax_id TEXT NOT NULL);
CREATE TABLE items (id TEXT PRIMARY KEY, name TEXT NOT NULL, unit_price_satang INTEGER NOT NULL);
CREATE TABLE invoices (id TEXT PRIMARY KEY, customer_id TEXT NOT NULL REFERENCES customers(id), date_ce TEXT NOT NULL, net_satang INTEGER NOT NULL, vat_satang INTEGER NOT NULL, total_satang INTEGER NOT NULL);
CREATE TABLE invoice_lines (invoice_id TEXT NOT NULL REFERENCES invoices(id), item_id TEXT NOT NULL REFERENCES items(id), quantity INTEGER NOT NULL, amount_satang INTEGER NOT NULL);
CREATE TABLE journals (id TEXT PRIMARY KEY, invoice_id TEXT NOT NULL REFERENCES invoices(id));
CREATE TABLE journal_lines (journal_id TEXT NOT NULL REFERENCES journals(id), account TEXT NOT NULL, debit_satang INTEGER NOT NULL, credit_satang INTEGER NOT NULL);
CREATE TABLE withholding (invoice_id TEXT PRIMARY KEY REFERENCES invoices(id), amount_satang INTEGER NOT NULL);
CREATE TABLE vat_returns (period TEXT PRIMARY KEY, output_vat_satang INTEGER NOT NULL);
