package vanstock

import (
	"fmt"
	"sort"
)

// JobLine is one part used on one job, valued at the cost it carried on the
// day it was fitted.
type JobLine struct {
	MovementID string `json:"movementId"`
	Part       string `json:"part"`
	PartName   string `json:"partName"`
	Unit       string `json:"unit"`
	Qty        int    `json:"qty"`
	CostEach   Money  `json:"costEach"`
	Cost       Money  `json:"cost"`
	From       string `json:"from"`
	FromName   string `json:"fromName"`
	OccurredOn Date   `json:"occurredOn"`
	Corrected  bool   `json:"corrected"`
}

// JobRow is everything consumed against one job reference.
//
// There is no separate job record to keep in step: a job exists here because
// parts were booked to it. The reference is whatever the firm already writes
// on its job cards.
type JobRow struct {
	Ref          string    `json:"ref"`
	Lines        []JobLine `json:"lines"`
	Items        int       `json:"items"`
	PartsCost    Money     `json:"partsCost"`
	Vans         []string  `json:"vans"`
	FirstOn      Date      `json:"firstOn"`
	LastOn       Date      `json:"lastOn"`
	Unreconciled bool      `json:"unreconciled"`
}

// Jobs lists every job parts have been booked to, most recent first.
//
// Corrected entries are shown on the job they belong to and excluded from its
// totals, so the history of what was booked where stays readable while the
// cost stays right.
func (r *Register) Jobs() []JobRow {
	ledger := r.Replay()
	byRef := map[string]*JobRow{}
	order := []string{}

	for _, m := range r.Movements {
		if m.Kind != Consumption || m.JobRef == "" {
			continue
		}
		row, ok := byRef[m.JobRef]
		if !ok {
			row = &JobRow{Ref: m.JobRef, Lines: []JobLine{}, Vans: []string{}}
			byRef[m.JobRef] = row
			order = append(order, m.JobRef)
		}
		corrected := ledger.Superseded[m.ID]
		line := JobLine{
			MovementID: m.ID,
			Part:       m.Part,
			PartName:   r.PartName(m.Part),
			Qty:        m.Qty,
			CostEach:   m.CostEach,
			Cost:       m.CostEach.Times(m.Qty),
			From:       m.From,
			FromName:   r.LocationName(m.From),
			OccurredOn: m.OccurredOn,
			Corrected:  corrected,
		}
		if p, ok := r.Part(m.Part); ok {
			line.Unit = p.Unit
		}
		row.Lines = append(row.Lines, line)
		if corrected {
			continue
		}
		row.Items += m.Qty
		row.PartsCost += line.Cost
		if _, bad := ledger.discrepancyBy[m.ID]; bad {
			row.Unreconciled = true
		}
		if !contains(row.Vans, m.From) {
			row.Vans = append(row.Vans, m.From)
		}
		if row.FirstOn.Zero() || m.OccurredOn.Before(row.FirstOn) {
			row.FirstOn = m.OccurredOn
		}
		if row.LastOn.Zero() || m.OccurredOn.After(row.LastOn) {
			row.LastOn = m.OccurredOn
		}
	}

	out := make([]JobRow, 0, len(order))
	for _, ref := range order {
		sort.Strings(byRef[ref].Vans)
		out = append(out, *byRef[ref])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LastOn.String() != out[j].LastOn.String() {
			return out[i].LastOn.After(out[j].LastOn)
		}
		return out[i].Ref > out[j].Ref
	})
	return out
}

// Job is one job by reference.
func (r *Register) Job(ref string) (JobRow, error) {
	for _, row := range r.Jobs() {
		if row.Ref == ref {
			return row, nil
		}
	}
	return JobRow{}, fmt.Errorf("no parts have been booked to job %q — if that is a job that used parts, they have not been recorded", ref)
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// ScanResult is the answer to a scanned or typed code.
//
// A miss is the dangerous case, so it is explicit rather than an empty result:
// a code that is not in the parts list reports that it is not in this tool's
// data, naming the code. It never comes back as a blank row that reads like
// "nothing to worry about".
type ScanResult struct {
	Code     string     `json:"code"`
	Found    bool       `json:"found"`
	Note     string     `json:"note"`
	Part     Part       `json:"part"`
	Location string     `json:"location"`
	Rows     []StockRow `json:"rows"`
}

// Scan resolves a code to a part and shows where it is. If a location is
// given, that van's row comes first.
func (r *Register) Scan(code, location string) ScanResult {
	code = normaliseCode(code)
	location = normaliseCode(location)
	out := ScanResult{Code: code, Location: location, Rows: []StockRow{}}
	if code == "" {
		out.Note = "nothing was scanned"
		return out
	}
	part, ok := r.Part(code)
	if !ok {
		out.Note = fmt.Sprintf("%s is not in this tool's parts list. It is not a part with no stock — it is a code this register has never seen. Add it as a part, or check the label.", code)
		return out
	}
	out.Found = true
	out.Part = part

	ledger := r.Replay()
	for _, l := range r.Locations {
		row := r.rowFor(code, l.ID, ledger)
		if row.Qty == 0 && !row.HasLevel && !row.Unreconciled && l.ID != location {
			continue
		}
		out.Rows = append(out.Rows, row)
	}
	sort.SliceStable(out.Rows, func(i, j int) bool {
		if (out.Rows[i].Location == location) != (out.Rows[j].Location == location) {
			return out.Rows[i].Location == location
		}
		return out.Rows[i].Location < out.Rows[j].Location
	})
	if len(out.Rows) == 0 {
		out.Note = fmt.Sprintf("%s is on the parts list but has no stock anywhere and no reorder level set in any van", part.Describe())
		return out
	}
	out.Note = fmt.Sprintf("%s — %s", part.Describe(), out.Rows[0].StateNote)
	return out
}
