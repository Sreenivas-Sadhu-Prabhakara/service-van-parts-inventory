package vanstock

import (
	"strings"
	"testing"
)

func rowFor(t *testing.T, r *Register, location, part string) StockRow {
	t.Helper()
	for _, row := range r.Board(location) {
		if row.Part == part {
			return row
		}
	}
	t.Fatalf("%s does not appear on the board for %s at all — a part that is missing from a board cannot be checked by anybody", part, location)
	return StockRow{}
}

// The most dangerous reading in this tool: a part with no reorder level set
// must never read as having enough. It reads as "no level set", it is counted
// separately, and it suggests no quantity.
func TestAPartWithNoReorderLevelReadsAsNoLevelSet(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 6, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 6, From: "STORE", To: "VAN-01"})

	row := rowFor(t, r, "VAN-01", "CAP-45")
	if row.State != LevelNotSet {
		t.Fatalf("state = %q, want %q", row.State, LevelNotSet)
	}
	if row.HasLevel {
		t.Fatal("HasLevel should be false when no level record exists")
	}
	if row.State == LevelOK {
		t.Fatal("a part with no level must never report as sufficient")
	}
	for _, phrase := range []string{"no reorder level is set", "not watching"} {
		if !strings.Contains(row.StateNote, phrase) {
			t.Fatalf("the note should say %q; got %q", phrase, row.StateNote)
		}
	}
	if row.Suggested != 0 || !strings.Contains(row.Basis.Note, "not the same as the van having enough") {
		t.Fatalf("the basis must refuse to suggest and say why: %+v", row.Basis)
	}
	if s := Summarise(r.Board("VAN-01")); s.NoLevel != 1 || s.OK != 0 {
		t.Fatalf("the summary should count this as unwatched, not as fine: %+v", s)
	}
	// And it is not in the alerts, because the tool has nothing to say about
	// it — it is in the list of parts nobody has set a level for.
	for _, a := range r.Alerts() {
		if a.Part == "CAP-45" && a.Location == "VAN-01" {
			t.Fatal("a part with no level cannot raise a low-stock alert")
		}
	}
	found := false
	for _, row := range r.NoLevelRows() {
		if row.Part == "CAP-45" && row.Location == "VAN-01" {
			found = true
		}
	}
	if !found {
		t.Fatal("a part with no level must be listed as one the tool is not watching")
	}
}

// Levels are per van: the same part can be watched in one van and not in
// another, and at different levels.
func TestReorderLevelsArePerVanAndPerPart(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutLevel(ReorderLevel{Location: "VAN-01", Part: "CAP-45", Level: 4, TopUpTo: 6}); err != nil {
		t.Fatalf("PutLevel: %v", err)
	}
	if _, err := r.PutLevel(ReorderLevel{Location: "VAN-02", Part: "CAP-45", Level: 0}); err != nil {
		t.Fatalf("PutLevel: %v", err)
	}
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 10, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 5, From: "STORE", To: "VAN-01"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 1, From: "STORE", To: "VAN-02"})

	one := rowFor(t, r, "VAN-01", "CAP-45")
	if one.State != LevelOK {
		t.Fatalf("5 on hand against a level of 4 is above it: %+v", one)
	}
	two := rowFor(t, r, "VAN-02", "CAP-45")
	if two.State != LevelOK || two.Level != 0 {
		t.Fatalf("1 on hand against a level of nought is above it: %+v", two)
	}
	// A level of nought is a real level — order when the last one goes — and
	// it is not the same as having no level.
	if !two.HasLevel {
		t.Fatal("a level of nought is still a level that was set")
	}
	record(t, r, Movement{Kind: Consumption, Part: "CAP-45", Qty: 1, From: "VAN-02", JobRef: "JOB-1"})
	two = rowFor(t, r, "VAN-02", "CAP-45")
	if two.State != LevelBelow {
		t.Fatalf("nought on hand against a level of nought is at it: %+v", two)
	}

	// The store is not a van and carries its own level, or none.
	store := rowFor(t, r, "STORE", "CAP-45")
	if store.State != LevelNotSet {
		t.Fatalf("the store has no level set here: %+v", store)
	}
}

// A part with a level set in a van but nothing ever issued to it must appear
// on that van's board as nought and below — this is the second trip the tool
// exists to prevent, and the easiest row to leave out by accident.
func TestAPartWithALevelButNoStockStillAppears(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutLevel(ReorderLevel{Location: "VAN-02", Part: "MCB-32", Level: 3, TopUpTo: 5}); err != nil {
		t.Fatalf("PutLevel: %v", err)
	}
	row := rowFor(t, r, "VAN-02", "MCB-32")
	if row.Qty != 0 || row.State != LevelBelow {
		t.Fatalf("want nought on hand and below level, got %+v", row)
	}
	if row.Suggested != 5 {
		t.Fatalf("top up to 5 from nought on hand with nothing on order = 5, got %d (%s)", row.Suggested, row.Basis.Note)
	}
}

// The suggested quantity has to show its working.
func TestSuggestionShowsWhatItWasDerivedFrom(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutLevel(ReorderLevel{Location: "VAN-01", Part: "CAP-45", Level: 4, TopUpTo: 8}); err != nil {
		t.Fatalf("PutLevel: %v", err)
	}
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 3, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 3, From: "STORE", To: "VAN-01"})

	row := rowFor(t, r, "VAN-01", "CAP-45")
	if row.Suggested != 5 {
		t.Fatalf("8 − 3 on hand − 0 on order = 5, got %d", row.Suggested)
	}
	basis := row.Basis
	if basis.Target != 8 || basis.TargetFrom != "top-up level" || basis.OnHand != 3 || basis.OnOrder != 0 {
		t.Fatalf("the basis does not state its terms: %+v", basis)
	}
	for _, want := range []string{"8 (top-up level)", "3 on hand", "nothing on order", "= 5"} {
		if !strings.Contains(basis.Note, want) {
			t.Fatalf("the working should contain %q; got %q", want, basis.Note)
		}
	}
}

// A top-up level below the reorder level would order the van straight back
// into a shortage.
func TestLevelValidation(t *testing.T) {
	r := fixture(t)
	cases := []struct {
		name string
		lv   ReorderLevel
		want string
	}{
		{"no part", ReorderLevel{Location: "VAN-01", Level: 1}, "both a part and the van"},
		{"negative level", ReorderLevel{Location: "VAN-01", Part: "CAP-45", Level: -1}, "cannot be negative"},
		{"top-up below level", ReorderLevel{Location: "VAN-01", Part: "CAP-45", Level: 5, TopUpTo: 3}, "below its own reorder level"},
		{"unknown part", ReorderLevel{Location: "VAN-01", Part: "NOPE", Level: 1}, "not a part on this register"},
		{"unknown van", ReorderLevel{Location: "VAN-77", Part: "CAP-45", Level: 1}, "not a van or store"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := r.PutLevel(c.lv); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error containing %q, got %v", c.want, err)
			}
		})
	}
}

// Clearing a level puts the part back to unwatched, not to a level of nought.
func TestRemovingALevelReturnsToNoLevelSet(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutLevel(ReorderLevel{Location: "VAN-01", Part: "CAP-45", Level: 2}); err != nil {
		t.Fatalf("PutLevel: %v", err)
	}
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 1, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 1, From: "STORE", To: "VAN-01"})
	if err := r.RemoveLevel("CAP-45", "VAN-01"); err != nil {
		t.Fatalf("RemoveLevel: %v", err)
	}
	row := rowFor(t, r, "VAN-01", "CAP-45")
	if row.State != LevelNotSet || row.HasLevel {
		t.Fatalf("want no level set, got %+v", row)
	}
	if err := r.RemoveLevel("CAP-45", "VAN-01"); err == nil {
		t.Fatal("clearing a level that is not set should say so")
	}
}

// An unreconciled balance suggests nothing at all: ordering against a number
// known to be wrong is how a van ends up with twice what it needs.
func TestUnreconciledSuggestsNothing(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutLevel(ReorderLevel{Location: "VAN-01", Part: "CAP-45", Level: 4}); err != nil {
		t.Fatalf("PutLevel: %v", err)
	}
	r.Movements = append(r.Movements, Movement{
		ID: "M-9001", Seq: 1, Kind: Consumption, Part: "CAP-45", Qty: 2,
		From: "VAN-01", JobRef: "JOB-X", OccurredOn: Today(),
	})
	row := rowFor(t, r, "VAN-01", "CAP-45")
	if row.State != LevelUnreconciled || row.Suggested != 0 {
		t.Fatalf("want an unreconciled row suggesting nothing, got %+v", row)
	}
	if !strings.Contains(row.Basis.Note, "unreconciled") {
		t.Fatalf("the basis should say why nothing is suggested: %q", row.Basis.Note)
	}
	if s := Summarise(r.Board("VAN-01")); s.Unreconciled != 1 {
		t.Fatalf("the summary should count it as unreconciled: %+v", s)
	}
}
