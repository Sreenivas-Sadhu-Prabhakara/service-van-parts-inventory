package vanstock

import (
	"strings"
	"testing"
)

// The order this tool suggests must not double-order against a purchase order
// that is already out. This is the defect that leaves a van with six months of
// capacitors: the level is still low because the goods have not arrived yet,
// so a tool that looks only at stock on hand orders the same shortfall again
// every time somebody opens the screen.
func TestSuggestionDoesNotDoubleOrderAgainstAnOpenOrder(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutLevel(ReorderLevel{Location: "VAN-01", Part: "CAP-45", Level: 4, TopUpTo: 6}); err != nil {
		t.Fatalf("PutLevel: %v", err)
	}
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 2, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 2, From: "STORE", To: "VAN-01"})

	first, err := r.Suggest("VAN-01")
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(first.Lines) != 1 || first.Lines[0].Qty != 4 {
		t.Fatalf("6 − 2 on hand − 0 on order = 4, got %+v", first.Lines)
	}

	order, err := r.PlaceOrder(PurchaseOrder{Supplier: "Chennai Cooling Spares", Lines: first.Lines})
	if err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	// Nothing has arrived, so the van is still below its level — and there is
	// nothing more to order.
	second, err := r.Suggest("VAN-01")
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(second.Lines) != 0 {
		t.Fatalf("the shortfall is already on order; want no new lines, got %+v", second.Lines)
	}
	if len(second.Covered) != 1 {
		t.Fatalf("the part should be reported as below its level but covered: %+v", second)
	}
	row := rowFor(t, r, "VAN-01", "CAP-45")
	if row.State != LevelBelow {
		t.Fatalf("an open order does not put stock in the van: state = %q", row.State)
	}
	if row.OnOrder != 4 || row.Suggested != 0 {
		t.Fatalf("want 4 on order and nothing suggested, got %+v", row)
	}
	if !strings.Contains(row.Basis.Note, order.Ref) {
		t.Fatalf("the working should name the open order %s: %q", order.Ref, row.Basis.Note)
	}

	// Part of it turns up. The outstanding quantity falls, and the suggestion
	// covers only what is still missing.
	if _, err := r.ReceiveLine(order.Ref, 1, 3, Today(), "Ravi"); err != nil {
		t.Fatalf("ReceiveLine: %v", err)
	}
	row = rowFor(t, r, "VAN-01", "CAP-45")
	if row.Qty != 5 || row.OnOrder != 1 {
		t.Fatalf("3 of 4 received into the van: want 5 on hand and 1 on order, got %+v", row)
	}
	if row.State != LevelOK {
		t.Fatalf("5 on hand against a level of 4 is above it: %+v", row)
	}

	// And once the order is cancelled, what is outstanding stops counting.
	if _, err := r.CancelOrder(order.Ref, "supplier discontinued the line"); err != nil {
		t.Fatalf("CancelOrder: %v", err)
	}
	row = rowFor(t, r, "VAN-01", "CAP-45")
	if row.OnOrder != 0 {
		t.Fatalf("a cancelled order is not on order: %+v", row)
	}
	if got := r.Replay().On("CAP-45", "VAN-01").Qty; got != 5 {
		t.Fatalf("cancelling the paperwork must not unwind the goods already received: %d", got)
	}
}

// Receiving against an order writes a receipt movement that quotes the order,
// and over-receiving is refused rather than quietly swallowed.
func TestReceivingAgainstAnOrderLine(t *testing.T) {
	r := fixture(t)
	order, err := r.PlaceOrder(PurchaseOrder{
		Supplier: "Spares Co",
		Lines:    []OrderLine{{Part: "MCB-32", Qty: 5, Dest: "STORE"}},
	})
	if err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	if _, err := r.ReceiveLine(order.Ref, 1, 5, Today(), "store"); err != nil {
		t.Fatalf("ReceiveLine: %v", err)
	}
	onHand(t, r, "MCB-32", "STORE", 5)

	status := r.Status(mustOrder(t, r, order.Ref))
	if status.Open || status.State != "received in full" {
		t.Fatalf("want a closed order, got %+v", status)
	}
	if _, err := r.ReceiveLine(order.Ref, 1, 1, Today(), "store"); err == nil || !strings.Contains(err.Error(), "already fully received") {
		t.Fatalf("receiving against a finished line should be refused, got %v", err)
	}

	// Over-receipt on a fresh order.
	second, err := r.PlaceOrder(PurchaseOrder{
		Supplier: "Spares Co",
		Lines:    []OrderLine{{Part: "MCB-32", Qty: 2, Dest: "STORE"}},
	})
	if err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}
	err = mustFail(t, func() error {
		_, e := r.ReceiveLine(second.Ref, 1, 3, Today(), "store")
		return e
	})
	for _, want := range []string{"more than was ordered", "plain receipt"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal should mention %q, got %q", want, err)
		}
	}
	if _, err := r.ReceiveLine(second.Ref, 9, 1, Today(), "store"); err == nil {
		t.Fatal("receiving against a line that does not exist should be refused")
	}
}

// A line ordered for a part with no reorder level set says so on its own face,
// rather than carrying working that was never done.
func TestAnOrderLineWithNoLevelSaysSo(t *testing.T) {
	r := fixture(t)
	order, err := r.PlaceOrder(PurchaseOrder{
		Supplier: "Spares Co",
		Lines:    []OrderLine{{Part: "CAP-45", Qty: 10, Dest: "VAN-01"}},
	})
	if err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}
	note := order.Lines[0].Basis.Note
	for _, want := range []string{"without a reorder level", "operator's own judgement"} {
		if !strings.Contains(note, want) {
			t.Fatalf("want the line to admit it had no level to work from, got %q", note)
		}
	}
	if order.Lines[0].CostEach != 48000 {
		t.Fatalf("the line should carry the part's unit cost in minor units, got %d", order.Lines[0].CostEach)
	}
	if order.Total() != 480000 {
		t.Fatalf("10 × ₹480.00 = ₹4800.00 = 480000 paise, got %d", order.Total())
	}
}

// Ordering more than the working suggests is allowed — the operator may know
// something the register does not — but the line says by how much.
func TestOrderingBeyondTheSuggestionIsMarked(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutLevel(ReorderLevel{Location: "VAN-01", Part: "CAP-45", Level: 3}); err != nil {
		t.Fatalf("PutLevel: %v", err)
	}
	order, err := r.PlaceOrder(PurchaseOrder{
		Supplier: "Spares Co",
		Lines:    []OrderLine{{Part: "CAP-45", Qty: 12, Dest: "VAN-01"}},
	})
	if err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}
	if !strings.Contains(order.Lines[0].Basis.Note, "9 more than the working above suggests") {
		t.Fatalf("want the excess spelled out, got %q", order.Lines[0].Basis.Note)
	}
}

func TestOrderValidation(t *testing.T) {
	r := fixture(t)
	cases := []struct {
		name string
		o    PurchaseOrder
		want string
	}{
		{"no supplier", PurchaseOrder{Lines: []OrderLine{{Part: "CAP-45", Qty: 1, Dest: "STORE"}}}, "needs a supplier"},
		{"no lines", PurchaseOrder{Supplier: "A"}, "at least one line"},
		{"unknown part", PurchaseOrder{Supplier: "A", Lines: []OrderLine{{Part: "ZZZ", Qty: 1, Dest: "STORE"}}}, "not a part"},
		{"no quantity", PurchaseOrder{Supplier: "A", Lines: []OrderLine{{Part: "CAP-45", Qty: 0, Dest: "STORE"}}}, "no quantity"},
		{"unknown destination", PurchaseOrder{Supplier: "A", Lines: []OrderLine{{Part: "CAP-45", Qty: 1, Dest: "VAN-99"}}}, "not a van or store"},
		{"same part twice", PurchaseOrder{Supplier: "A", Lines: []OrderLine{
			{Part: "CAP-45", Qty: 1, Dest: "STORE"}, {Part: "CAP-45", Qty: 2, Dest: "STORE"},
		}}, "appears twice"},
		{"future date", PurchaseOrder{Supplier: "A", PlacedOn: NewDate(2999, 1, 1), Lines: []OrderLine{{Part: "CAP-45", Qty: 1, Dest: "STORE"}}}, "in the future"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := r.PlaceOrder(c.o); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error containing %q, got %v", c.want, err)
			}
		})
	}
	if _, err := r.CancelOrder("PO-0001", "no reason given"); err == nil {
		t.Fatal("cancelling an order that does not exist should be refused")
	}
}

// Suggest never hides what it could not judge.
func TestSuggestReportsWhatItCouldNotJudge(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutLevel(ReorderLevel{Location: "VAN-01", Part: "CAP-45", Level: 2}); err != nil {
		t.Fatalf("PutLevel: %v", err)
	}
	record(t, r, Movement{Kind: Receipt, Part: "MCB-32", Qty: 2, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "MCB-32", Qty: 2, From: "STORE", To: "VAN-01"})

	out, err := r.Suggest("VAN-01")
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(out.Unwatched) != 1 || out.Unwatched[0].Part != "MCB-32" {
		t.Fatalf("the part with no level must come back as unwatched: %+v", out.Unwatched)
	}
	if _, err := r.Suggest("VAN-50"); err == nil {
		t.Fatal("suggesting for a van that does not exist should be refused")
	}
}

func mustOrder(t *testing.T, r *Register, ref string) PurchaseOrder {
	t.Helper()
	o, ok := r.Order(ref)
	if !ok {
		t.Fatalf("order %s is not on the register", ref)
	}
	return o
}

func mustFail(t *testing.T, fn func() error) error {
	t.Helper()
	err := fn()
	if err == nil {
		t.Fatal("expected a refusal, got none")
	}
	return err
}
