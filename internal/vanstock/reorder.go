package vanstock

import (
	"fmt"
	"sort"
	"strings"
)

// ReorderLevel is the point at which one part, in one van, needs topping up.
//
// It is per van and per part on purpose. The technician on HVAC carries gas
// valves and capacitors; the one on electrical carries MCBs and junction
// boxes. A single firm-wide reorder level would either keep ordering valves
// for a van that never fits one, or leave the HVAC van with the electrician's
// allowance.
//
// The existence of the record is what says a level has been set. Level 0 is a
// real and different answer — "order it when the last one goes" — so a part
// with no record reads as no level set, never as nought.
type ReorderLevel struct {
	Location string `json:"location"`
	Part     string `json:"part"`
	Level    int    `json:"level"`
	TopUpTo  int    `json:"topUpTo"`
	Note     string `json:"note"`
}

// LevelState is how a part in a van stands against its reorder level.
type LevelState string

const (
	// LevelNotSet means nobody has said how many of this part this van should
	// carry. It is NOT the same as having enough, and the interface must not
	// draw it as though it were.
	LevelNotSet LevelState = "no-level-set"
	// LevelBelow means on hand has fallen to or below the reorder level.
	LevelBelow LevelState = "below"
	// LevelOK means on hand is above the reorder level.
	LevelOK LevelState = "ok"
	// LevelUnreconciled means the replayed balance is not a number anyone can
	// act on, because a movement took more stock out than was ever in.
	LevelUnreconciled LevelState = "unreconciled"
)

// Validate checks a reorder level and refuses one that cannot be applied.
func (lv *ReorderLevel) Validate() error {
	lv.Part = normaliseCode(lv.Part)
	lv.Location = normaliseCode(lv.Location)
	lv.Note = strings.TrimSpace(lv.Note)
	if lv.Part == "" || lv.Location == "" {
		return fmt.Errorf("a reorder level needs both a part and the van it applies to")
	}
	if lv.Level < 0 {
		return fmt.Errorf("a reorder level cannot be negative")
	}
	if lv.TopUpTo < 0 {
		return fmt.Errorf("a top-up level cannot be negative")
	}
	if lv.TopUpTo > 0 && lv.TopUpTo < lv.Level {
		return fmt.Errorf("topping up to %d would leave the van below its own reorder level of %d", lv.TopUpTo, lv.Level)
	}
	return nil
}

// Level finds the reorder level for one part in one van.
func (r *Register) Level(part, location string) (ReorderLevel, bool) {
	part, location = normaliseCode(part), normaliseCode(location)
	for _, lv := range r.Levels {
		if lv.Part == part && lv.Location == location {
			return lv, true
		}
	}
	return ReorderLevel{}, false
}

// PutLevel sets or replaces a reorder level.
func (r *Register) PutLevel(lv ReorderLevel) (ReorderLevel, error) {
	if err := lv.Validate(); err != nil {
		return ReorderLevel{}, err
	}
	if _, ok := r.Part(lv.Part); !ok {
		return ReorderLevel{}, fmt.Errorf("%s is not a part on this register's list", lv.Part)
	}
	if _, ok := r.Location(lv.Location); !ok {
		return ReorderLevel{}, fmt.Errorf("%s is not a van or store on this register", lv.Location)
	}
	for i := range r.Levels {
		if r.Levels[i].Part == lv.Part && r.Levels[i].Location == lv.Location {
			r.Levels[i] = lv
			return lv, nil
		}
	}
	r.Levels = append(r.Levels, lv)
	return lv, nil
}

// RemoveLevel clears a reorder level, which puts the part back to no level
// set for that van rather than to a level of nought.
func (r *Register) RemoveLevel(part, location string) error {
	part, location = normaliseCode(part), normaliseCode(location)
	for i := range r.Levels {
		if r.Levels[i].Part == part && r.Levels[i].Location == location {
			r.Levels = append(r.Levels[:i], r.Levels[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("no reorder level is set for %s in %s", part, location)
}

// SuggestionBasis records what a suggested order quantity was worked out from.
// Every purchase-order line carries one, so a quantity on a purchase order can
// always be explained rather than merely trusted.
type SuggestionBasis struct {
	OnHand       int      `json:"onHand"`
	HasLevel     bool     `json:"hasLevel"`
	Level        int      `json:"level"`
	Target       int      `json:"target"`
	TargetFrom   string   `json:"targetFrom"`
	OnOrder      int      `json:"onOrder"`
	OpenOrders   []string `json:"openOrders"`
	Suggested    int      `json:"suggested"`
	Unreconciled bool     `json:"unreconciled"`
	Note         string   `json:"note"`
}

// StockRow is one part in one location: what is there, what should be there,
// what is already on order and what this tool would order.
type StockRow struct {
	Location     string          `json:"location"`
	LocationName string          `json:"locationName"`
	LocationKind LocationKind    `json:"locationKind"`
	Part         string          `json:"part"`
	PartName     string          `json:"partName"`
	Unit         string          `json:"unit"`
	Category     string          `json:"category"`
	Qty          int             `json:"qty"`
	Unreconciled bool            `json:"unreconciled"`
	HasLevel     bool            `json:"hasLevel"`
	Level        int             `json:"level"`
	TopUpTo      int             `json:"topUpTo"`
	State        LevelState      `json:"state"`
	StateNote    string          `json:"stateNote"`
	OnOrder      int             `json:"onOrder"`
	Suggested    int             `json:"suggested"`
	Basis        SuggestionBasis `json:"basis"`
	CostEach     Money           `json:"costEach"`
	Value        Money           `json:"value"`
	HasValue     bool            `json:"hasValue"`
}

// BoardSummary counts a board by state, including the count that matters most
// and is easiest to leave out: how many parts in this van nobody has set a
// level for, and which this tool is therefore not watching.
type BoardSummary struct {
	Below        int `json:"below"`
	OK           int `json:"ok"`
	NoLevel      int `json:"noLevel"`
	Unreconciled int `json:"unreconciled"`
}

// Board is every part that either has a balance in the given location or a
// reorder level set there, whether or not it has ever moved.
//
// A part with a level set and nothing ever issued appears as nought on hand
// and below its level. Leaving it out — which is what listing only parts with
// movements would do — is precisely the second trip this tool exists to
// prevent.
func (r *Register) Board(location string) []StockRow {
	location = normaliseCode(location)
	ledger := r.Replay()
	seen := map[string]bool{}
	codes := []string{}
	for _, key := range ledger.Keys() {
		if key[1] == location && !seen[key[0]] {
			seen[key[0]] = true
			codes = append(codes, key[0])
		}
	}
	for _, lv := range r.Levels {
		if lv.Location == location && !seen[lv.Part] {
			seen[lv.Part] = true
			codes = append(codes, lv.Part)
		}
	}
	sort.Strings(codes)

	rows := make([]StockRow, 0, len(codes))
	for _, code := range codes {
		rows = append(rows, r.rowFor(code, location, ledger))
	}
	return rows
}

// BoardAll is the same across every location, store included.
func (r *Register) BoardAll() []StockRow {
	rows := []StockRow{}
	for _, l := range r.Locations {
		rows = append(rows, r.Board(l.ID)...)
	}
	// A location in the register that is not on the list still has to show up,
	// or stock would vanish from the totals quietly.
	known := map[string]bool{}
	for _, l := range r.Locations {
		known[l.ID] = true
	}
	ledger := r.Replay()
	extras := map[string]bool{}
	for _, key := range ledger.Keys() {
		if !known[key[1]] {
			extras[key[1]] = true
		}
	}
	ids := make([]string, 0, len(extras))
	for id := range extras {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		rows = append(rows, r.Board(id)...)
	}
	return rows
}

// Summarise counts rows by state.
func Summarise(rows []StockRow) BoardSummary {
	var out BoardSummary
	for _, row := range rows {
		switch row.State {
		case LevelUnreconciled:
			out.Unreconciled++
		case LevelBelow:
			out.Below++
		case LevelOK:
			out.OK++
		default:
			out.NoLevel++
		}
	}
	return out
}

// Alerts is every row across every van that needs somebody's attention:
// below its level, or unreconciled. Rows with no level set are NOT in here,
// because this tool cannot say anything about them — they are counted in the
// summary instead, where their silence is visible.
func (r *Register) Alerts() []StockRow {
	rows := []StockRow{}
	for _, row := range r.BoardAll() {
		if row.State == LevelBelow || row.State == LevelUnreconciled {
			rows = append(rows, row)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if (rows[i].State == LevelUnreconciled) != (rows[j].State == LevelUnreconciled) {
			return rows[i].State == LevelUnreconciled
		}
		if rows[i].Location != rows[j].Location {
			return rows[i].Location < rows[j].Location
		}
		return rows[i].Part < rows[j].Part
	})
	return rows
}

// NoLevelRows is every part sitting in a van with no reorder level set for it
// there — the parts this tool is not watching, listed so that the operator can
// see exactly which they are.
func (r *Register) NoLevelRows() []StockRow {
	rows := []StockRow{}
	for _, row := range r.BoardAll() {
		if row.State == LevelNotSet {
			rows = append(rows, row)
		}
	}
	return rows
}

func (r *Register) rowFor(part, location string, ledger Ledger) StockRow {
	balance := ledger.On(part, location)
	row := StockRow{
		Location:     location,
		LocationName: r.LocationName(location),
		Part:         part,
		PartName:     r.PartName(part),
		Qty:          balance.Qty,
		Unreconciled: balance.Unreconciled,
	}
	if l, ok := r.Location(location); ok {
		row.LocationKind = l.Kind
	}
	if p, ok := r.Part(part); ok {
		row.Unit = p.Unit
		row.Category = p.Category
		row.CostEach = p.Cost
	}
	level, hasLevel := r.Level(part, location)
	row.HasLevel = hasLevel
	row.Level = level.Level
	row.TopUpTo = level.TopUpTo

	onOrder, openOrders := r.OnOrder(part, location)
	row.OnOrder = onOrder

	switch {
	case balance.Unreconciled:
		row.State = LevelUnreconciled
		row.StateNote = "the balance for this part in this van cannot be trusted — see the reconciliation list"
	case !hasLevel:
		row.State = LevelNotSet
		row.StateNote = "no reorder level is set for this part in this van, so this tool is not watching it"
	case balance.Qty <= level.Level:
		row.State = LevelBelow
		row.StateNote = fmt.Sprintf("%d on hand, at or below the reorder level of %d", balance.Qty, level.Level)
	default:
		row.State = LevelOK
		row.StateNote = fmt.Sprintf("%d on hand, above the reorder level of %d", balance.Qty, level.Level)
	}

	// Stock value is only shown where the balance is a number anyone can act
	// on. A value derived from an unreconciled quantity is a wrong number with
	// a currency symbol in front of it.
	if !balance.Unreconciled && balance.Qty > 0 {
		row.Value = row.CostEach.Times(balance.Qty)
		row.HasValue = true
	}

	row.Basis = basisFor(row, level, hasLevel, onOrder, openOrders)
	row.Suggested = row.Basis.Suggested
	return row
}

// basisFor works out the suggested order quantity and, more importantly,
// writes down what it came from. A purchase order that cannot explain its own
// quantities is one nobody can check.
func basisFor(row StockRow, level ReorderLevel, hasLevel bool, onOrder int, openOrders []string) SuggestionBasis {
	basis := SuggestionBasis{
		OnHand:       row.Qty,
		HasLevel:     hasLevel,
		Level:        level.Level,
		OnOrder:      onOrder,
		OpenOrders:   openOrders,
		Unreconciled: row.Unreconciled,
	}
	if basis.OpenOrders == nil {
		basis.OpenOrders = []string{}
	}

	switch {
	case row.Unreconciled:
		basis.Note = fmt.Sprintf("no quantity suggested: the balance of %s in %s is unreconciled, and ordering against a number that is wrong is how a van ends up with twice what it needs", row.Part, row.Location)
		return basis
	case !hasLevel:
		basis.Note = fmt.Sprintf("no quantity suggested: no reorder level is set for %s in %s. Set one — this is not the same as the van having enough", row.Part, row.Location)
		return basis
	}

	basis.Target = level.Level
	basis.TargetFrom = "reorder level"
	if level.TopUpTo > 0 {
		basis.Target = level.TopUpTo
		basis.TargetFrom = "top-up level"
	}

	suggested := basis.Target - basis.OnHand - basis.OnOrder
	if suggested < 0 {
		suggested = 0
	}
	basis.Suggested = suggested

	onOrderText := "nothing on order"
	if onOrder > 0 {
		onOrderText = fmt.Sprintf("%d already on order (%s)", onOrder, strings.Join(openOrders, ", "))
	}
	basis.Note = fmt.Sprintf("%d (%s) − %d on hand − %s = %d",
		basis.Target, basis.TargetFrom, basis.OnHand, onOrderText, suggested)
	if suggested == 0 && onOrder > 0 {
		basis.Note += ". Nothing to order: what is outstanding on the open order already covers the shortfall."
	}
	return basis
}
