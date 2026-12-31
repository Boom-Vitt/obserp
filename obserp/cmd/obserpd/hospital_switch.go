package main

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/dynorm"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/hospital"
	"github.com/Boom-Vitt/obserp/internal/hospitalrag"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// The hospital module ships with obserp and stays hidden until the owner asks for it with
// `obserp-cli configure-hospital on`. While it is off, no page, chat tool, template, count or workflow shows it.
// Its code, tables and saved records stay as they are, and patient-data screening never depends on this switch.

// hospitalFamilies are the route families that serve only the hospital module.
var hospitalFamilies = []string{"/api/v2/hospital/", "/api/v2/commercial/clinic/"}

// hospitalAgentTools are the chat tools that read only the hospital module.
var hospitalAgentTools = map[string]bool{"get_hospital_overview": true, "search_hospital_sop": true}

// hospitalWorkflow is the built-in patient discharge workflow.
const hospitalWorkflow = "discharge"

// hospitalStudioChoices are the Studio module and link targets that belong to the hospital module.
var hospitalStudioChoices = []string{"hospital", "hospital_his_events", "doctor_fees", "pharmacy_lots", "longstay_contracts"}

// hospitalOn reports whether the owner asked for the hospital module.
func (rt *daemonRuntime) hospitalOn() bool { return rt.env.Hospital == "1" }

// hospitalOff answers every method before auth, as harnessBlocked does.
var hospitalOff = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{
		"error": "The hospital module is turned off on this obserp server.", "code": "hospital_module_off",
	})
})

// hospitalSOPs returns the hospital SOP pack for search and status, and nothing while the module is off. Question
// screening reads the pack itself (askHospitalSOP), because it also guards ordinary questions.
func (rt *daemonRuntime) hospitalSOPs() (*hospitalrag.Index, int) {
	if !rt.hospitalOn() {
		return nil, 0
	}
	return loadHospitalSOPIndex()
}

// addHospitalFigures adds the hospital counts to the company overview that the assistant reads. A caller without
// hospital access gets zeros.
func (rt *daemonRuntime) addHospitalFigures(ctx context.Context, r *http.Request, actor erpwire.Actor, now time.Time, supplyChain, hr map[string]any) {
	ov, err := rt.loadLiveHospitalOverview(ctx, r, actor, now)
	if err != nil {
		ov = hospital.Overview{}
	}
	var longstay int
	if ov.Longstay != nil {
		longstay = len(ov.Longstay.Invoices)
	}
	_, sopDocs := rt.hospitalSOPs()
	maps.Copy(supplyChain, map[string]any{
		"pharmacy_lots":      ov.Pharmacy.Lots,
		"fefo_expiry_alerts": len(ov.Pharmacy.ExpiryAlerts),
		"lot_recalls":        len(ov.Pharmacy.Recalls),
		"cold_chain_alerts":  len(ov.Pharmacy.ColdChainAlerts),
	})
	maps.Copy(hr, map[string]any{
		"jci_sqe_license_alerts_active": true,
		"longstay_contracts":            longstay,
		"controlled_dms_sop_docs":       sopDocs,
	})
}

// withoutHospitalWorkflow removes the discharge workflow from the two lists that offer workflows to people.
func withoutHospitalWorkflow(answer json.RawMessage) (json.RawMessage, error) {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(answer, &parts); err != nil {
		return nil, err
	}
	for _, name := range []string{"workflows", "paused"} {
		if parts[name] == nil {
			continue
		}
		var rows []json.RawMessage
		err := json.Unmarshal(parts[name], &rows)
		if err != nil {
			return nil, err
		}
		rows = slices.DeleteFunc(rows, func(row json.RawMessage) bool {
			var w struct {
				Key string `json:"key"`
			}
			return json.Unmarshal(row, &w) == nil && w.Key == hospitalWorkflow
		})
		if parts[name], err = json.Marshal(rows); err != nil {
			return nil, err
		}
	}
	return json.Marshal(parts)
}

// starterTemplates leaves out the hospital templates while the module is off.
func (rt *daemonRuntime) starterTemplates() []dynorm.TemplateMeta {
	all := dynorm.Templates()
	if rt.hospitalOn() {
		return all
	}
	return slices.DeleteFunc(all, func(t dynorm.TemplateMeta) bool { return t.Module == "hospital" })
}

// shownModels leaves out the models made from a hospital template while the module is off. It does not look at the
// model's own module: "hospital" used to be the default there, so a company's own model can carry it.
func (rt *daemonRuntime) shownModels(models []dynorm.ModelWithFields) []dynorm.ModelWithFields {
	if rt.hospitalOn() {
		return models
	}
	return slices.DeleteFunc(slices.Clone(models), func(m dynorm.ModelWithFields) bool {
		return rt.hiddenHospitalModel(m.ModelKey) || rt.hiddenStudioChoice(m.ExtendsTarget)
	})
}

// hiddenHospitalModel reports whether modelKey belongs to a hospital starter template while the module is off.
func (rt *daemonRuntime) hiddenHospitalModel(modelKey string) bool {
	if rt.hospitalOn() {
		return false
	}
	key := strings.TrimSpace(modelKey)
	return slices.ContainsFunc(dynorm.Templates(), func(t dynorm.TemplateMeta) bool {
		return t.Module == "hospital" && t.ModelKey == key
	})
}

// hiddenStudioChoice reports whether a Studio module or link target belongs to the hospital module while it is off.
func (rt *daemonRuntime) hiddenStudioChoice(name string) bool {
	return !rt.hospitalOn() && slices.Contains(hospitalStudioChoices, strings.TrimSpace(name))
}

// studioChoices leaves the hospital entries out of the modules or link targets that Studio offers.
func (rt *daemonRuntime) studioChoices(names []string) []string {
	if rt.hospitalOn() {
		return names
	}
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return slices.Contains(hospitalStudioChoices, n) })
}
