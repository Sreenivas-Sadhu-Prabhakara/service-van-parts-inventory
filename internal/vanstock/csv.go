package vanstock

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
)

// CSV out. Both exports are for reading in a spreadsheet or sending to an
// accountant; neither comes back in. The movement register is append-only and
// a tool that let a spreadsheet overwrite it would be a tool with an edit path
// after all.

// WriteMovementsCSV writes the whole movement register, corrections included
// and marked, in the order it was recorded.
func WriteMovementsCSV(w io.Writer, r *Register) error {
	out := csv.NewWriter(w)
	ledger := r.Replay()
	symbol := r.Firm.Currency.Symbol()

	if err := out.Write([]string{
		"seq", "id", "occurred_on", "recorded_at_utc", "kind", "part", "part_name", "qty", "unit",
		"from", "to", "job_ref", "po_ref", "po_line",
		"cost_each_" + string(r.Firm.Currency), "cost_total_" + string(r.Firm.Currency),
		"by", "reason", "supersedes", "superseded_by_a_later_entry",
	}); err != nil {
		return err
	}

	supersededBy := map[string]string{}
	for _, m := range r.Movements {
		if m.Supersedes != "" {
			supersededBy[m.Supersedes] = m.ID
		}
	}

	for _, m := range r.Movements {
		unit := ""
		if p, ok := r.Part(m.Part); ok {
			unit = p.Unit
		}
		recorded := ""
		if !m.RecordedAt.IsZero() {
			recorded = m.RecordedAt.Format("2006-01-02 15:04:05")
		}
		poLine := ""
		if m.POLine > 0 {
			poLine = strconv.Itoa(m.POLine)
		}
		corrected := ""
		if ledger.Superseded[m.ID] {
			corrected = "yes, by " + supersededBy[m.ID]
		}
		name := ""
		if m.Part != "" {
			name = r.PartName(m.Part)
		}
		qty := ""
		if m.Qty != 0 {
			qty = strconv.Itoa(m.Qty)
		}
		if err := out.Write([]string{
			strconv.Itoa(m.Seq), m.ID, m.OccurredOn.String(), recorded, string(m.Kind),
			m.Part, name, qty, unit, m.From, m.To, m.JobRef, m.PORef, poLine,
			symbol + m.CostEach.String(), symbol + m.CostEach.Times(m.Qty).String(),
			m.By, m.Reason, m.Supersedes, corrected,
		}); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

// WriteStockCSV writes the stock position across every van, with the state
// against the reorder level spelled out in words — including, in full, the
// parts with no level set, which are the ones a spreadsheet of numbers alone
// would quietly present as fine.
func WriteStockCSV(w io.Writer, r *Register, rows []StockRow) error {
	out := csv.NewWriter(w)
	symbol := r.Firm.Currency.Symbol()
	if err := out.Write([]string{
		"location", "location_name", "kind", "part", "part_name", "unit",
		"on_hand", "reorder_level", "top_up_to", "state", "state_note",
		"on_order", "suggested_order", "basis", "cost_each_" + string(r.Firm.Currency), "value_" + string(r.Firm.Currency),
	}); err != nil {
		return err
	}
	for _, row := range rows {
		onHand := strconv.Itoa(row.Qty)
		if row.Unreconciled {
			onHand = "UNRECONCILED"
		}
		level, topUp := "no level set", ""
		if row.HasLevel {
			level = strconv.Itoa(row.Level)
			if row.TopUpTo > 0 {
				topUp = strconv.Itoa(row.TopUpTo)
			}
		}
		value := ""
		if row.HasValue {
			value = symbol + row.Value.String()
		}
		if err := out.Write([]string{
			row.Location, row.LocationName, string(row.LocationKind), row.Part, row.PartName, row.Unit,
			onHand, level, topUp, string(row.State), row.StateNote,
			strconv.Itoa(row.OnOrder), strconv.Itoa(row.Suggested), row.Basis.Note,
			symbol + row.CostEach.String(), value,
		}); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

// WriteOrderCSV writes one purchase order as a sheet to send to the supplier,
// with the working behind every quantity on the line beside it.
func WriteOrderCSV(w io.Writer, r *Register, status OrderStatus) error {
	out := csv.NewWriter(w)
	symbol := r.Firm.Currency.Symbol()
	if err := out.Write([]string{"order", status.Order.Ref, "supplier", status.Order.Supplier, "placed", status.Order.PlacedOn.String(), "state", status.State}); err != nil {
		return err
	}
	if err := out.Write([]string{
		"line", "part", "part_name", "qty_ordered", "received", "outstanding", "deliver_to",
		"cost_each_" + string(r.Firm.Currency), "line_total_" + string(r.Firm.Currency), "quantity_derived_from",
	}); err != nil {
		return err
	}
	for _, ls := range status.Lines {
		if err := out.Write([]string{
			strconv.Itoa(ls.Index), ls.Line.Part, ls.Line.PartName,
			strconv.Itoa(ls.Line.Qty), strconv.Itoa(ls.Received), strconv.Itoa(ls.Outstanding),
			r.LocationName(ls.Line.Dest),
			symbol + ls.Line.CostEach.String(), symbol + ls.Line.CostEach.Times(ls.Line.Qty).String(),
			ls.Line.Basis.Note,
		}); err != nil {
			return err
		}
	}
	if err := out.Write([]string{"", "", "", "", "", "", "total", "", symbol + status.Total.String(), ""}); err != nil {
		return err
	}
	out.Flush()
	return out.Error()
}

// WriteJobCSV writes what one job consumed in parts.
func WriteJobCSV(w io.Writer, r *Register, job JobRow) error {
	out := csv.NewWriter(w)
	symbol := r.Firm.Currency.Symbol()
	if err := out.Write([]string{"job", job.Ref, "parts_cost", symbol + job.PartsCost.String()}); err != nil {
		return err
	}
	if err := out.Write([]string{"movement", "occurred_on", "part", "part_name", "qty", "unit", "from_van",
		"cost_each_" + string(r.Firm.Currency), "cost_" + string(r.Firm.Currency), "corrected"}); err != nil {
		return err
	}
	for _, line := range job.Lines {
		corrected := ""
		if line.Corrected {
			corrected = "corrected by a later entry — excluded from the total"
		}
		if err := out.Write([]string{
			line.MovementID, line.OccurredOn.String(), line.Part, line.PartName,
			strconv.Itoa(line.Qty), line.Unit, line.FromName,
			symbol + line.CostEach.String(), symbol + line.Cost.String(), corrected,
		}); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

// Filename is a safe download name built only from a reference the operator
// typed, with anything that is not a letter, a digit or a dash removed.
func Filename(prefix, ref, ext string) string {
	safe := make([]rune, 0, len(ref))
	for _, r := range ref {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			safe = append(safe, r)
		default:
			safe = append(safe, '-')
		}
	}
	if len(safe) == 0 {
		return fmt.Sprintf("%s.%s", prefix, ext)
	}
	return fmt.Sprintf("%s-%s.%s", prefix, string(safe), ext)
}
