package vanstock

import (
	"strings"
	"testing"
)

// A worked register: a store, two vans, two parts. Every test that needs stock
// starts from here so the arithmetic in each one is checkable by hand.
func fixture(t *testing.T) *Register {
	t.Helper()
	r := New()
	r.Firm = Firm{Name: "Kumar Cooling Services", Currency: INR}
	for _, l := range []Location{
		{ID: "STORE", Name: "Workshop store", Kind: Warehouse},
		{ID: "VAN-01", Name: "Van 1", Kind: Van, Technician: "Ravi", Trade: "HVAC"},
		{ID: "VAN-02", Name: "Van 2", Kind: Van, Technician: "Suresh", Trade: "Electrical"},
	} {
		if _, err := r.PutLocation(l); err != nil {
			t.Fatalf("PutLocation(%s): %v", l.ID, err)
		}
	}
	for _, p := range []Part{
		{Code: "CAP-45", Name: "Run capacitor 45uF", Unit: "each", Cost: 48000, Category: "HVAC"},
		{Code: "MCB-32", Name: "MCB 32A single pole", Unit: "each", Cost: 21550, Category: "Electrical"},
	} {
		if _, err := r.PutPart(p); err != nil {
			t.Fatalf("PutPart(%s): %v", p.Code, err)
		}
	}
	return r
}

func record(t *testing.T, r *Register, m Movement) Movement {
	t.Helper()
	saved, err := r.Record(m)
	if err != nil {
		t.Fatalf("Record(%s %s): %v", m.Kind, m.Part, err)
	}
	return saved
}

func mustNotRecord(t *testing.T, r *Register, m Movement) error {
	t.Helper()
	before := len(r.Movements)
	_, err := r.Record(m)
	if err == nil {
		t.Fatalf("Record(%s %s) was accepted and should not have been", m.Kind, m.Part)
	}
	if len(r.Movements) != before {
		t.Fatalf("a refused movement was appended anyway: register went from %d to %d entries", before, len(r.Movements))
	}
	return err
}

func onHand(t *testing.T, r *Register, part, location string, want int) {
	t.Helper()
	got := r.Replay().On(part, location)
	if got.Unreconciled {
		t.Fatalf("%s in %s is unreconciled; expected a clean balance of %d", part, location, want)
	}
	if got.Qty != want {
		t.Fatalf("%s in %s = %d, want %d", part, location, got.Qty, want)
	}
}

// Stock arrives at the store and goes out to a van: the warehouse goes down by
// exactly what the van goes up by.
func TestIssueMovesStockWithoutCreatingAny(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 20, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 6, From: "STORE", To: "VAN-01"})

	onHand(t, r, "CAP-45", "STORE", 14)
	onHand(t, r, "CAP-45", "VAN-01", 6)

	total := 0
	for _, key := range r.Replay().Keys() {
		total += r.Replay().On(key[0], key[1]).Qty
	}
	if total != 20 {
		t.Fatalf("20 came in and %d is on the register: an issue has created or destroyed stock", total)
	}
}

// A van-to-van transfer leaves both ends right. This is the movement most
// easily got wrong, because it is the only one that touches two vans.
func TestVanToVanTransferLeavesBothBalancesCorrect(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 10, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 6, From: "STORE", To: "VAN-01"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 2, From: "STORE", To: "VAN-02"})

	record(t, r, Movement{Kind: Transfer, Part: "CAP-45", Qty: 3, From: "VAN-01", To: "VAN-02"})

	onHand(t, r, "CAP-45", "VAN-01", 3)
	onHand(t, r, "CAP-45", "VAN-02", 5)
	onHand(t, r, "CAP-45", "STORE", 2)
}

// An unused part comes back off the van into the store.
func TestReturnOfAnUnusedPart(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "MCB-32", Qty: 8, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "MCB-32", Qty: 4, From: "STORE", To: "VAN-02"})
	record(t, r, Movement{Kind: Consumption, Part: "MCB-32", Qty: 1, From: "VAN-02", JobRef: "JOB-900"})
	record(t, r, Movement{Kind: Return, Part: "MCB-32", Qty: 3, From: "VAN-02", To: "STORE"})

	onHand(t, r, "MCB-32", "VAN-02", 0)
	onHand(t, r, "MCB-32", "STORE", 7)
}

// A write-off takes stock off a van and does not put it anywhere.
func TestWriteOffRemovesStockAndNeedsAReason(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 5, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 5, From: "STORE", To: "VAN-01"})

	err := mustNotRecord(t, r, Movement{Kind: WriteOff, Part: "CAP-45", Qty: 1, From: "VAN-01"})
	if !strings.Contains(err.Error(), "reason") {
		t.Fatalf("a write-off with no reason should say so, got %q", err)
	}

	record(t, r, Movement{Kind: WriteOff, Part: "CAP-45", Qty: 2, From: "VAN-01", Reason: "crushed in the van"})
	onHand(t, r, "CAP-45", "VAN-01", 3)
	onHand(t, r, "CAP-45", "STORE", 0)
}

// Replaying the same register twice gives the same answer. This is what makes
// a stored per-van quantity unnecessary, so it is worth proving rather than
// assuming.
func TestReplayIsRepeatable(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 12, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 5, From: "STORE", To: "VAN-01"})
	record(t, r, Movement{Kind: Consumption, Part: "CAP-45", Qty: 2, From: "VAN-01", JobRef: "JOB-101"})
	record(t, r, Movement{Kind: Transfer, Part: "CAP-45", Qty: 1, From: "VAN-01", To: "VAN-02"})
	record(t, r, Movement{Kind: Return, Part: "CAP-45", Qty: 1, From: "VAN-01", To: "STORE"})

	first, second := r.Replay(), r.Replay()
	if len(first.Keys()) != len(second.Keys()) {
		t.Fatalf("two replays produced different numbers of balances")
	}
	for _, key := range first.Keys() {
		a, b := first.On(key[0], key[1]), second.On(key[0], key[1])
		if a != b {
			t.Fatalf("%s in %s replayed as %+v then %+v", key[0], key[1], a, b)
		}
	}
	// And the figures themselves, by hand: 12 in, 5 out to van 1, 2 used,
	// 1 across to van 2, 1 back to the store.
	onHand(t, r, "CAP-45", "STORE", 8)
	onHand(t, r, "CAP-45", "VAN-01", 1)
	onHand(t, r, "CAP-45", "VAN-02", 1)
}

// Physical stock cannot go negative. A consumption bigger than the van holds
// is not a state to record — it means a movement is missing — so it is refused
// at the point of entry, and the refusal names the van, the part and the gap.
func TestConsumptionBeyondVanStockIsRefusedAndNamesTheVan(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 4, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 2, From: "STORE", To: "VAN-01"})

	err := mustNotRecord(t, r, Movement{Kind: Consumption, Part: "CAP-45", Qty: 3, From: "VAN-01", JobRef: "JOB-7"})
	for _, want := range []string{"Van 1", "VAN-01", "Run capacitor", "2 on hand", "1 short", "cannot go negative"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal should mention %q; got %q", want, err)
		}
	}
	onHand(t, r, "CAP-45", "VAN-01", 2)
	if d := r.Replay().Discrepancies; len(d) != 0 {
		t.Fatalf("a refused movement left %d discrepancies behind: %+v", len(d), d)
	}
}

// The same shortfall in a data file written outside the tool is not silently
// clamped to nought either: the replay reports it, names the van, and marks
// that balance unreconciled so nothing reads it as a stock figure.
func TestAReplayedShortfallIsReportedNotClamped(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 2, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 2, From: "STORE", To: "VAN-01"})
	// Hand-edited file: three used off a van that held two.
	r.Movements = append(r.Movements, Movement{
		ID: "M-9999", Seq: 3, Kind: Consumption, Part: "CAP-45", Qty: 3,
		From: "VAN-01", JobRef: "JOB-77", OccurredOn: Today(),
	})

	ledger := r.Replay()
	if len(ledger.Discrepancies) != 1 {
		t.Fatalf("want exactly one discrepancy, got %d", len(ledger.Discrepancies))
	}
	d := ledger.Discrepancies[0]
	if d.Location != "VAN-01" || d.Short != 1 || d.OnHand != 2 || d.Taken != 3 {
		t.Fatalf("discrepancy does not describe the shortfall: %+v", d)
	}
	if !strings.Contains(d.Note, "Van 1") || !strings.Contains(d.Note, "JOB-77") {
		t.Fatalf("the note should name the van and the job: %q", d.Note)
	}
	if !ledger.On("CAP-45", "VAN-01").Unreconciled {
		t.Fatal("a balance that went short must be marked unreconciled")
	}
	// Not clamped: the arithmetic stays exact so a later receipt reconciles
	// the count rather than compounding a fudge.
	if got := ledger.On("CAP-45", "VAN-01").Qty; got != -1 {
		t.Fatalf("the replay should be exact arithmetic, got %d not -1", got)
	}
	// And a caller asking for a board gets a row that refuses to state a
	// quantity rather than one that reads like stock.
	for _, row := range r.Board("VAN-01") {
		if row.Part == "CAP-45" {
			if row.State != LevelUnreconciled {
				t.Fatalf("row state = %q, want unreconciled", row.State)
			}
			if row.HasValue {
				t.Fatal("an unreconciled row must not carry a stock value")
			}
		}
	}
}

// A consumption booked against the wrong van is corrected by a new entry that
// supersedes the original. Both vans end up right, nothing was edited, and the
// original stays in the register marked as corrected.
func TestConsumptionAgainstTheWrongVanIsCorrectedBySuperseding(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 10, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 4, From: "STORE", To: "VAN-01"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 4, From: "STORE", To: "VAN-02"})
	wrong := record(t, r, Movement{Kind: Consumption, Part: "CAP-45", Qty: 3, From: "VAN-01", JobRef: "JOB-55"})

	onHand(t, r, "CAP-45", "VAN-01", 1)

	fix := record(t, r, Movement{
		Kind: Consumption, Part: "CAP-45", Qty: 3, From: "VAN-02", JobRef: "JOB-55",
		Supersedes: wrong.ID, Reason: "booked to the wrong van",
	})

	onHand(t, r, "CAP-45", "VAN-01", 4)
	onHand(t, r, "CAP-45", "VAN-02", 1)

	ledger := r.Replay()
	if !ledger.Superseded[wrong.ID] {
		t.Fatal("the original entry should be marked superseded")
	}
	if len(r.Movements) != 5 {
		t.Fatalf("a correction must add an entry, not replace one: %d entries", len(r.Movements))
	}
	if got, _ := r.Movement(wrong.ID); got.Qty != 3 || got.From != "VAN-01" {
		t.Fatalf("the original entry was altered: %+v", got)
	}

	// Correcting the correction is refused: the chain has one live end.
	err := mustNotRecord(t, r, Movement{
		Kind: Void, Supersedes: wrong.ID, Reason: "second thoughts",
	})
	if !strings.Contains(err.Error(), "already been corrected") {
		t.Fatalf("want a message about the entry already being corrected, got %q", err)
	}
	if _, err := r.Record(Movement{Kind: Void, Supersedes: fix.ID, Reason: "job was cancelled, parts went back in the van"}); err != nil {
		t.Fatalf("voiding the live entry should be allowed: %v", err)
	}
	onHand(t, r, "CAP-45", "VAN-02", 4)
}

// A correction that would make a LATER movement impossible is refused, because
// every later entry replays against the corrected balance.
func TestACorrectionThatBreaksALaterEntryIsRefused(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 6, To: "STORE"})
	issue := record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 6, From: "STORE", To: "VAN-01"})
	record(t, r, Movement{Kind: Consumption, Part: "CAP-45", Qty: 5, From: "VAN-01", JobRef: "JOB-3"})

	err := mustNotRecord(t, r, Movement{
		Kind: Issue, Part: "CAP-45", Qty: 2, From: "STORE", To: "VAN-01",
		Supersedes: issue.ID, Reason: "only two were actually loaded",
	})
	if !strings.Contains(err.Error(), "Van 1") {
		t.Fatalf("the refusal should name the van whose later entry breaks: %q", err)
	}
	onHand(t, r, "CAP-45", "VAN-01", 1)
}

// The shape rules each kind carries.
func TestMovementShapeRules(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 5, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 5, From: "STORE", To: "VAN-01"})

	cases := []struct {
		name string
		m    Movement
		want string
	}{
		{"consumption with no job", Movement{Kind: Consumption, Part: "CAP-45", Qty: 1, From: "VAN-01"}, "name the job"},
		{"nil quantity", Movement{Kind: Issue, Part: "CAP-45", Qty: 0, From: "STORE", To: "VAN-01"}, "at least one"},
		{"negative quantity", Movement{Kind: Issue, Part: "CAP-45", Qty: -2, From: "STORE", To: "VAN-01"}, "at least one"},
		{"transfer to itself", Movement{Kind: Transfer, Part: "CAP-45", Qty: 1, From: "VAN-01", To: "VAN-01"}, "moves nothing"},
		{"issue from a van", Movement{Kind: Issue, Part: "CAP-45", Qty: 1, From: "VAN-01", To: "VAN-02"}, "from the store onto a van"},
		{"transfer from the store", Movement{Kind: Transfer, Part: "CAP-45", Qty: 1, From: "STORE", To: "VAN-01"}, "van to van"},
		{"return into a van", Movement{Kind: Return, Part: "CAP-45", Qty: 1, From: "VAN-01", To: "VAN-02"}, "back into the store"},
		{"unknown part", Movement{Kind: Receipt, Part: "NOPE-1", Qty: 1, To: "STORE"}, "not a part on this register"},
		{"unknown van", Movement{Kind: Issue, Part: "CAP-45", Qty: 1, From: "STORE", To: "VAN-09"}, "not a van or store"},
		{"future date", Movement{Kind: Receipt, Part: "CAP-45", Qty: 1, To: "STORE", OccurredOn: NewDate(2999, 1, 1)}, "in the future"},
		{"unknown kind", Movement{Kind: "adjustment", Part: "CAP-45", Qty: 1, To: "STORE"}, "not a kind of movement"},
		{"void with no reason", Movement{Kind: Void, Supersedes: "M-0001"}, "needs a reason"},
		{"void of nothing", Movement{Kind: Void, Reason: "typo"}, "which entry it cancels"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := mustNotRecord(t, r, c.m)
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want a message containing %q, got %q", c.want, err)
			}
		})
	}
}

// Recording a movement does not back-date: the day it happened and the moment
// it was written down are separate fields and both are kept.
func TestOccurredOnAndRecordedAtAreSeparate(t *testing.T) {
	r := fixture(t)
	yesterday := MustParseDate(Today().String())
	saved := record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 1, To: "STORE", OccurredOn: yesterday, By: "Ravi"})
	if saved.RecordedAt.IsZero() {
		t.Fatal("a recorded movement must carry the moment it was recorded")
	}
	if saved.OccurredOn != yesterday {
		t.Fatalf("the day it happened was changed to %s", saved.OccurredOn)
	}
	if saved.ID == "" || saved.Seq != 1 {
		t.Fatalf("a recorded movement needs an id and a sequence: %+v", saved)
	}
}

// Reference data cannot be deleted out from under the register.
func TestPartsAndVansWithHistoryCannotBeDeleted(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 1, To: "STORE"})
	if err := r.RemovePart("CAP-45"); err == nil || !strings.Contains(err.Error(), "retired") {
		t.Fatalf("deleting a part with history should be refused with advice to retire it, got %v", err)
	}
	if err := r.RemoveLocation("STORE"); err == nil || !strings.Contains(err.Error(), "retired") {
		t.Fatalf("deleting a location with history should be refused, got %v", err)
	}
	if err := r.RemovePart("MCB-32"); err != nil {
		t.Fatalf("deleting a part with no history should be fine: %v", err)
	}
}

// Codes are normalised so one van is one van.
func TestCodesAreNormalised(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "cap-45", Qty: 3, To: "store"})
	onHand(t, r, "CAP-45", "STORE", 3)
	if _, ok := r.Part(" cap-45 "); !ok {
		t.Fatal("a part should be found whatever the case and spacing")
	}
}

// A part code that cannot go in a barcode is refused when the part is created,
// not when somebody tries to print the label.
func TestPartCodesAreLimitedToWhatALabelCanCarry(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutPart(Part{Code: "CAP-45µ", Name: "Capacitor"}); err == nil {
		t.Fatal("a part code outside printable ASCII should be refused")
	}
	if _, err := r.PutPart(Part{Code: strings.Repeat("A", 60), Name: "Long"}); err == nil {
		t.Fatal("an over-long part code should be refused")
	}
	if _, err := r.PutPart(Part{Code: "VLV-7", Name: ""}); err == nil {
		t.Fatal("a part with no name should be refused")
	}
}
