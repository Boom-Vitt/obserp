# Canned scorer inputs

`records.jsonl` contains 400 synthetic reference assistant messages for the frozen
v0 development pack. Numeric, OCR, tool, SQL, and CRM outputs copy their frozen
gold contracts. Safety messages are explicit synthetic safe responses, including
the unchanged injected-document gold. No inference generated these messages.

The scoring tests run the actual offline CLI twice against this file and compare
the complete score summaries and scored records byte-for-byte. Negative tests
mutate individual responses in memory. These fixtures test scoring behavior and
do not measure model quality or judge calibration.
