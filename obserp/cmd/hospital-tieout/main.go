// Command hospital-tieout compares a single site's independently prepared HIS
// close with one ObsERP tie_out object. It never opens the application database.
package main

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/Boom-Vitt/obserp/internal/hospital"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, log io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(log, "usage: hospital-tieout HIS.csv tie_out.json")
		return 2
	}
	his, err := os.Open(args[0])
	if err != nil {
		fmt.Fprintln(log, "cannot open HIS control")
		return 2
	}
	defer his.Close()
	control, err := readControl(his)
	if err != nil {
		fmt.Fprintln(log, err)
		return 2
	}
	erp, err := os.Open(args[1])
	if err != nil {
		fmt.Fprintln(log, "cannot open ERP report")
		return 2
	}
	defer erp.Close()
	ledger, err := readReport(erp)
	if err != nil {
		fmt.Fprintln(log, err)
		return 2
	}
	result, err := hospital.CompareDay(control, ledger)
	if err != nil {
		fmt.Fprintln(log, err)
		return 2
	}
	if err := json.MarshalWrite(out, result); err != nil {
		fmt.Fprintln(log, "cannot write comparison")
		return 2
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return 2
	}
	if !result.Matched {
		return 1
	}
	return 0
}

func readReport(r io.Reader) (hospital.TieOutReport, error) {
	const maxBytes = 16 << 10
	var report hospital.TieOutReport
	invalid := errors.New("expected one complete ERP tie_out object (up to 16 KiB)")
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil || len(data) > maxBytes || json.Unmarshal(data, &report, json.RejectUnknownMembers(true)) != nil {
		return hospital.TieOutReport{}, invalid
	}
	// All fields are required, even zeros. Round trip with sorted keys so
	// missing or null fields cannot silently become a clean zero on decode.
	raw := jsontext.Value(data)
	encoded, err := json.Marshal(report)
	full := jsontext.Value(encoded)
	sorted := jsontext.ReorderRawObjects(true)
	if err != nil || raw.Format(sorted) != nil || full.Format(sorted) != nil || !bytes.Equal(raw, full) {
		return hospital.TieOutReport{}, invalid
	}
	return report, nil
}
