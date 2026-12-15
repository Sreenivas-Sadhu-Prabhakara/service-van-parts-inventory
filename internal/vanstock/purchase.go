package vanstock

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// OrderLine is one part on a purchase order, with the destination it is bound
// for and the working that produced the quantity.
//
// Basis is frozen when the line is created. It is what the van held, what its
// level was and what was already on order at that moment — so a quantity can
// be explained a week later even though every one of those numbers has moved
// on since.
type OrderLine struct {
	Part     string          `json:"part"`
	PartName string          `json:"partName"`
	Qty      int             `json:"qty"`
	Dest     string          `json:"dest"`
	CostEach Money           `json:"costEach"`
	Basis    SuggestionBasis `json:"basis"`
	Note     string          `json:"note"`
}

// PurchaseOrder is what was asked of a supplier. It carries no received
// quantity of its own: what has come in is worked out from the receipt
// movements that quote this order, which keeps one record of the facts rather
// than two.
type PurchaseOrder struct {
	Ref          string      `json:"ref"`
	Supplier     string      `json:"supplier"`
	Contact      string      `json:"contact"`
	PlacedOn     Date        `json:"placedOn"`
	ExpectedOn   Date        `json:"expectedOn"`
	Lines        []OrderLine `json:"lines"`
	Notes        string      `json:"notes"`
	CancelledOn  Date        `json:"cancelledOn"`
	CancelReason string      `json:"cancelReason"`
	RecordedAt   time.Time   `json:"recordedAt"`
}

func (o *PurchaseOrder) normalise() {
	o.Ref = normaliseCode(o.Ref)
	o.Supplier = strings.TrimSpace(o.Supplier)
	o.Contact = strings.TrimSpace(o.Contact)
	o.Notes = strings.TrimSpace(o.Notes)
	o.CancelReason = strings.TrimSpace(o.CancelReason)
	if o.Lines == nil {
		o.Lines = []OrderLine{}
	}
	for i := range o.Lines {
		o.Lines[i].Part = normaliseCode(o.Lines[i].Part)
		o.Lines[i].Dest = normaliseCode(o.Lines[i].Dest)
		if o.Lines[i].Basis.OpenOrders == nil {
			o.Lines[i].Basis.OpenOrders = []string{}
		}
	}
}

// Cancelled reports whether the order was called off.
func (o PurchaseOrder) Cancelled() bool { return !o.CancelledOn.Zero() }

// Total is the order's value: each line's quantity times its unit cost, summed
// as integers. No division happens anywhere in this sum, so there is nothing
// to round.
func (o PurchaseOrder) Total() Money {
	var total Money
	for _, line := range o.Lines {
		total += line.CostEach.Times(line.Qty)
	}
	return total
}

// Order finds a purchase order by reference.
func (r *Register) Order(ref string) (PurchaseOrder, bool) {
	ref = normaliseCode(ref)
	for _, o := range r.Orders {
		if o.Ref == ref {
			return o, true
		}
	}
	return PurchaseOrder{}, false
}

// ReceivedOn is how much of one order line has arrived, worked out from the
// receipt movements that quote the order and the line.
func (r *Register) ReceivedOn(ref string, line int) int {
	ref = normaliseCode(ref)
	ledger := r.Replay()
	total := 0
	for _, m := range r.Movements {
		if m.Kind == Receipt && m.PORef == ref && m.POLine == line && !ledger.Superseded[m.ID] {
			total += m.Qty
		}
	}
	return total
}

// LineStatus is one order line as it stands: ordered, arrived, still to come.
type LineStatus struct {
	Index       int       `json:"index"`
	Line        OrderLine `json:"line"`
	Received    int       `json:"received"`
	Outstanding int       `json:"outstanding"`
}

// OrderStatus is a purchase order with its derived state, for display.
type OrderStatus struct {
	Order       PurchaseOrder `json:"order"`
	Lines       []LineStatus  `json:"lines"`
	Open        bool          `json:"open"`
	State       string        `json:"state"`
	Outstanding int           `json:"outstanding"`
	Total       Money         `json:"total"`
}

// Status is the derived state of one order.
func (r *Register) Status(o PurchaseOrder) OrderStatus {
	out := OrderStatus{Order: o, Lines: []LineStatus{}, Total: o.Total()}
	for i, line := range o.Lines {
		received := r.ReceivedOn(o.Ref, i+1)
		outstanding := line.Qty - received
		if outstanding < 0 {
			outstanding = 0
		}
		out.Outstanding += outstanding
		out.Lines = append(out.Lines, LineStatus{Index: i + 1, Line: line, Received: received, Outstanding: outstanding})
	}
	switch {
	case o.Cancelled():
		out.State = "cancelled"
	case out.Outstanding == 0:
		out.State = "received in full"
	case out.Outstanding < totalQty(o):
		out.Open = true
		out.State = "part received"
	default:
		out.Open = true
		out.State = "open"
	}
	return out
}

func totalQty(o PurchaseOrder) int {
	total := 0
	for _, line := range o.Lines {
		total += line.Qty
	}
	return total
}

// Statuses is every order, newest first.
func (r *Register) Statuses() []OrderStatus {
	out := make([]OrderStatus, 0, len(r.Orders))
	for _, o := range r.Orders {
		out = append(out, r.Status(o))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Order.Ref > out[j].Order.Ref })
	return out
}

// OnOrder is how much of one part is outstanding on open orders bound for one
// destination, with the references of those orders.
//
// This is what stops the tool ordering the same capacitors twice. A van below
// its level with a purchase order already out for the difference does not need
// another one, and a suggestion that ignored open orders would produce exactly
// that — the classic double order that leaves six months of stock in a van.
func (r *Register) OnOrder(part, dest string) (int, []string) {
	part, dest = normaliseCode(part), normaliseCode(dest)
	total := 0
	refs := []string{}
	for _, o := range r.Orders {
		if o.Cancelled() {
			continue
		}
		status := r.Status(o)
		lineTotal := 0
		for _, ls := range status.Lines {
			if ls.Line.Part == part && ls.Line.Dest == dest {
				lineTotal += ls.Outstanding
			}
		}
		if lineTotal > 0 {
			total += lineTotal
			refs = append(refs, o.Ref)
		}
	}
	sort.Strings(refs)
	return total, refs
}

// Suggest builds the draft lines for an order for one van: every part below
// its reorder level there, with a quantity and the working behind it.
//
// Parts with no reorder level set are never silently skipped — they come back
// in Unwatched so the caller shows them, because "nothing to order" from a van
// where half the parts have no level is not an answer.
type Suggestion struct {
	Location     string      `json:"location"`
	LocationName string      `json:"locationName"`
	Lines        []OrderLine `json:"lines"`
	Unwatched    []StockRow  `json:"unwatched"`
	Unreconciled []StockRow  `json:"unreconciled"`
	Covered      []StockRow  `json:"covered"`
}

// Suggest works out what to order for one van.
func (r *Register) Suggest(location string) (Suggestion, error) {
	location = normaliseCode(location)
	loc, ok := r.Location(location)
	if !ok {
		return Suggestion{}, fmt.Errorf("%s is not a van or store on this register", location)
	}
	out := Suggestion{
		Location:     loc.ID,
		LocationName: loc.Describe(),
		Lines:        []OrderLine{},
		Unwatched:    []StockRow{},
		Unreconciled: []StockRow{},
		Covered:      []StockRow{},
	}
	for _, row := range r.Board(location) {
		switch row.State {
		case LevelUnreconciled:
			out.Unreconciled = append(out.Unreconciled, row)
		case LevelNotSet:
			out.Unwatched = append(out.Unwatched, row)
		case LevelBelow:
			if row.Suggested == 0 {
				// Below its level but already covered by an open order.
				out.Covered = append(out.Covered, row)
				continue
			}
			out.Lines = append(out.Lines, OrderLine{
				Part:     row.Part,
				PartName: row.PartName,
				Qty:      row.Suggested,
				Dest:     row.Location,
				CostEach: row.CostEach,
				Basis:    row.Basis,
			})
		}
	}
	return out, nil
}

// PlaceOrder records a purchase order. Quantities and destinations are the
// caller's; the basis against each line is recomputed here from the register as
// it stands, so a line cannot claim working that was never done.
func (r *Register) PlaceOrder(o PurchaseOrder) (PurchaseOrder, error) {
	o.normalise()
	if o.Supplier == "" {
		return PurchaseOrder{}, fmt.Errorf("a purchase order needs a supplier")
	}
	if len(o.Lines) == 0 {
		return PurchaseOrder{}, fmt.Errorf("a purchase order needs at least one line")
	}
	if o.PlacedOn.Zero() {
		o.PlacedOn = Today()
	}
	if o.PlacedOn.After(Today()) {
		return PurchaseOrder{}, fmt.Errorf("%s is in the future; record the order on the day it is placed", o.PlacedOn)
	}

	ledger := r.Replay()
	seen := map[string]bool{}
	for i := range o.Lines {
		line := &o.Lines[i]
		part, ok := r.Part(line.Part)
		if !ok {
			return PurchaseOrder{}, fmt.Errorf("%s is not a part on this register's list", line.Part)
		}
		if line.Qty <= 0 {
			return PurchaseOrder{}, fmt.Errorf("the line for %s has no quantity", line.Part)
		}
		dest, ok := r.Location(line.Dest)
		if !ok {
			return PurchaseOrder{}, fmt.Errorf("%s is not a van or store this order can be delivered to", line.Dest)
		}
		if dest.Retired {
			return PurchaseOrder{}, fmt.Errorf("%s is retired and cannot be a delivery destination", dest.Describe())
		}
		key := line.Part + "\n" + line.Dest
		if seen[key] {
			return PurchaseOrder{}, fmt.Errorf("%s appears twice on this order for %s; put it on one line", line.Part, dest.Describe())
		}
		seen[key] = true

		line.PartName = part.Name
		line.CostEach = part.Cost
		line.Note = strings.TrimSpace(line.Note)

		// Recompute the working, including what is already outstanding
		// elsewhere, and say plainly when this order goes past it.
		row := r.rowFor(line.Part, line.Dest, ledger)
		line.Basis = row.Basis
		if row.State == LevelBelow && line.Qty > row.Suggested && row.Suggested >= 0 {
			line.Basis.Note += fmt.Sprintf(". This order asks for %d, which is %d more than the working above suggests.", line.Qty, line.Qty-row.Suggested)
		}
		if row.State == LevelNotSet {
			line.Basis.Note = fmt.Sprintf("ordered without a reorder level: no level is set for %s in %s, so the quantity of %d is the operator's own judgement and nothing here checked it", line.Part, dest.Describe(), line.Qty)
		}
	}

	o.Ref = fmt.Sprintf("%s%04d", orderPrefix, r.NextOrder)
	o.RecordedAt = time.Now().UTC()
	r.Orders = append(r.Orders, o)
	r.NextOrder++
	return o, nil
}

// CancelOrder calls an order off. What has already been received against it
// stays received — the receipt movements are part of the register and are not
// unwound by cancelling the paperwork.
func (r *Register) CancelOrder(ref, reason string) (PurchaseOrder, error) {
	ref = normaliseCode(ref)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return PurchaseOrder{}, fmt.Errorf("cancelling an order needs a reason")
	}
	for i := range r.Orders {
		if r.Orders[i].Ref != ref {
			continue
		}
		if r.Orders[i].Cancelled() {
			return PurchaseOrder{}, fmt.Errorf("%s was already cancelled on %s", ref, r.Orders[i].CancelledOn)
		}
		r.Orders[i].CancelledOn = Today()
		r.Orders[i].CancelReason = reason
		return r.Orders[i], nil
	}
	return PurchaseOrder{}, fmt.Errorf("there is no order %s", ref)
}

// ReceiveLine records what actually turned up against one order line, as a
// receipt movement in the register quoting the order and the line.
//
// Receiving more than was ordered is refused. A supplier who sent extra has
// sent something the order does not cover, and silently swallowing it would
// make the order's own arithmetic a lie; record a plain receipt without an
// order reference instead, which this tool also accepts.
func (r *Register) ReceiveLine(ref string, line, qty int, occurredOn Date, by string) (Movement, error) {
	ref = normaliseCode(ref)
	order, ok := r.Order(ref)
	if !ok {
		return Movement{}, fmt.Errorf("there is no order %s", ref)
	}
	if order.Cancelled() {
		return Movement{}, fmt.Errorf("%s was cancelled on %s; record a plain receipt if the goods came anyway", ref, order.CancelledOn)
	}
	if line < 1 || line > len(order.Lines) {
		return Movement{}, fmt.Errorf("%s has %d lines; there is no line %d", ref, len(order.Lines), line)
	}
	target := order.Lines[line-1]
	received := r.ReceivedOn(ref, line)
	outstanding := target.Qty - received
	if outstanding <= 0 {
		return Movement{}, fmt.Errorf("line %d of %s (%s) is already fully received: %d of %d", line, ref, target.Part, received, target.Qty)
	}
	if qty > outstanding {
		return Movement{}, fmt.Errorf("line %d of %s is for %d × %s with %d still to come; receiving %d would be more than was ordered. Record the extra as a plain receipt, so the order still says what was asked for",
			line, ref, target.Qty, target.Part, outstanding, qty)
	}

	return r.Record(Movement{
		Kind:       Receipt,
		Part:       target.Part,
		Qty:        qty,
		To:         target.Dest,
		PORef:      ref,
		POLine:     line,
		OccurredOn: occurredOn,
		By:         by,
	})
}
