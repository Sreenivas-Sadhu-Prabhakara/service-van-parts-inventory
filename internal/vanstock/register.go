package vanstock

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Firm is the service business the register belongs to, and the currency its
// part costs are kept in.
type Firm struct {
	Name     string   `json:"name"`
	Currency Currency `json:"currency"`
	Notes    string   `json:"notes"`
}

// Register is everything the tool keeps: the parts list, the vans, the
// per-van reorder levels, the purchase orders, and the movement register.
//
// The movement register is append-only. Parts, vans, levels and orders are
// reference data the owner maintains; the movements are the record of what
// happened and they are never edited or deleted. Every quantity anyone reads
// out of this tool is derived by replaying them.
type Register struct {
	Firm      Firm            `json:"firm"`
	Parts     []Part          `json:"parts"`
	Locations []Location      `json:"locations"`
	Levels    []ReorderLevel  `json:"levels"`
	Orders    []PurchaseOrder `json:"orders"`
	Movements []Movement      `json:"movements"`
	NextMove  int             `json:"nextMovement"`
	NextOrder int             `json:"nextOrder"`
}

// New is an empty register.
func New() *Register {
	return &Register{
		Firm:      Firm{Currency: INR},
		Parts:     []Part{},
		Locations: []Location{},
		Levels:    []ReorderLevel{},
		Orders:    []PurchaseOrder{},
		Movements: []Movement{},
		NextMove:  1,
		NextOrder: 1,
	}
}

// Normalise tidies a register loaded from disk: codes upper-cased, slices
// non-nil, sequence counters at least past the highest id in the file.
func (r *Register) Normalise() {
	if r.Parts == nil {
		r.Parts = []Part{}
	}
	if r.Locations == nil {
		r.Locations = []Location{}
	}
	if r.Levels == nil {
		r.Levels = []ReorderLevel{}
	}
	if r.Orders == nil {
		r.Orders = []PurchaseOrder{}
	}
	if r.Movements == nil {
		r.Movements = []Movement{}
	}
	if currency, err := ParseCurrency(string(r.Firm.Currency)); err == nil {
		r.Firm.Currency = currency
	} else {
		r.Firm.Currency = INR
	}
	for i := range r.Parts {
		r.Parts[i].Code = normaliseCode(r.Parts[i].Code)
		if r.Parts[i].Unit == "" {
			r.Parts[i].Unit = "each"
		}
	}
	for i := range r.Locations {
		r.Locations[i].ID = normaliseCode(r.Locations[i].ID)
		if kind, err := ParseLocationKind(string(r.Locations[i].Kind)); err == nil {
			r.Locations[i].Kind = kind
		}
		if r.Locations[i].Name == "" {
			r.Locations[i].Name = r.Locations[i].ID
		}
	}
	for i := range r.Levels {
		r.Levels[i].Part = normaliseCode(r.Levels[i].Part)
		r.Levels[i].Location = normaliseCode(r.Levels[i].Location)
	}
	for i := range r.Orders {
		r.Orders[i].normalise()
		if n := refNumber(r.Orders[i].Ref, orderPrefix); n >= r.NextOrder {
			r.NextOrder = n + 1
		}
	}
	for i := range r.Movements {
		r.Movements[i].ID = normaliseCode(r.Movements[i].ID)
		r.Movements[i].Part = normaliseCode(r.Movements[i].Part)
		r.Movements[i].From = normaliseCode(r.Movements[i].From)
		r.Movements[i].To = normaliseCode(r.Movements[i].To)
		r.Movements[i].PORef = normaliseCode(r.Movements[i].PORef)
		r.Movements[i].Supersedes = normaliseCode(r.Movements[i].Supersedes)
		r.Movements[i].Seq = i + 1
		if n := refNumber(r.Movements[i].ID, movePrefix); n >= r.NextMove {
			r.NextMove = n + 1
		}
	}
	if r.NextMove < 1 {
		r.NextMove = 1
	}
	if r.NextOrder < 1 {
		r.NextOrder = 1
	}
}

const (
	movePrefix  = "M-"
	orderPrefix = "PO-"
)

// refNumber reads the number out of an id like M-0007, or -1 if it has none.
func refNumber(ref, prefix string) int {
	if !strings.HasPrefix(ref, prefix) {
		return -1
	}
	digits := strings.TrimPrefix(ref, prefix)
	n := 0
	if digits == "" {
		return -1
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return -1
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// ---------- reference data ----------

// Part finds a part by code.
func (r *Register) Part(code string) (Part, bool) {
	code = normaliseCode(code)
	for _, p := range r.Parts {
		if p.Code == code {
			return p, true
		}
	}
	return Part{}, false
}

// Location finds a van or store by code.
func (r *Register) Location(id string) (Location, bool) {
	id = normaliseCode(id)
	for _, l := range r.Locations {
		if l.ID == id {
			return l, true
		}
	}
	return Location{}, false
}

// PartName is the part's name, or the bare code if the register has no such
// part — which can only happen in a file edited outside the tool, and must
// read as unknown rather than as a blank.
func (r *Register) PartName(code string) string {
	if p, ok := r.Part(code); ok {
		return p.Name
	}
	return code + " (not in the parts list)"
}

// LocationName is the van's name, or the bare code if there is no such van.
func (r *Register) LocationName(id string) string {
	if l, ok := r.Location(id); ok {
		return l.Describe()
	}
	return id + " (not in the van list)"
}

// PutPart adds or replaces a part. Editing a part's name or cost is allowed —
// it is reference data, not the register — but its code is its identity, so
// changing a code means adding a part, and the movements already recorded
// against the old code stay with the old code.
func (r *Register) PutPart(p Part) (Part, error) {
	if err := p.Validate(); err != nil {
		return Part{}, err
	}
	for i := range r.Parts {
		if r.Parts[i].Code == p.Code {
			r.Parts[i] = p
			return p, nil
		}
	}
	r.Parts = append(r.Parts, p)
	sort.SliceStable(r.Parts, func(i, j int) bool { return r.Parts[i].Code < r.Parts[j].Code })
	return p, nil
}

// PutLocation adds or replaces a van or store.
func (r *Register) PutLocation(l Location) (Location, error) {
	if err := l.Validate(); err != nil {
		return Location{}, err
	}
	for i := range r.Locations {
		if r.Locations[i].ID == l.ID {
			r.Locations[i] = l
			return l, nil
		}
	}
	r.Locations = append(r.Locations, l)
	sort.SliceStable(r.Locations, func(i, j int) bool {
		if r.Locations[i].Kind != r.Locations[j].Kind {
			return r.Locations[i].Kind == Warehouse
		}
		return r.Locations[i].ID < r.Locations[j].ID
	})
	return l, nil
}

// RemovePart takes a part off the list. It is refused once the part has a
// movement against it: deleting it would leave the register referring to
// something that no longer exists. Retire it instead.
func (r *Register) RemovePart(code string) error {
	code = normaliseCode(code)
	for _, m := range r.Movements {
		if m.Part == code {
			return fmt.Errorf("%s has movements recorded against it and cannot be deleted; mark it retired instead, which keeps the history readable", code)
		}
	}
	for i := range r.Parts {
		if r.Parts[i].Code == code {
			r.Parts = append(r.Parts[:i], r.Parts[i+1:]...)
			r.removeLevelsFor(code, "")
			return nil
		}
	}
	return fmt.Errorf("there is no part %s on the list", code)
}

// RemoveLocation takes a van off the list, under the same rule.
func (r *Register) RemoveLocation(id string) error {
	id = normaliseCode(id)
	for _, m := range r.Movements {
		if m.From == id || m.To == id {
			return fmt.Errorf("%s has movements recorded against it and cannot be deleted; mark it retired instead", id)
		}
	}
	for i := range r.Locations {
		if r.Locations[i].ID == id {
			r.Locations = append(r.Locations[:i], r.Locations[i+1:]...)
			r.removeLevelsFor("", id)
			return nil
		}
	}
	return fmt.Errorf("there is no van or store %s on the list", id)
}

func (r *Register) removeLevelsFor(part, location string) {
	kept := r.Levels[:0]
	for _, lv := range r.Levels {
		if part != "" && lv.Part == part {
			continue
		}
		if location != "" && lv.Location == location {
			continue
		}
		kept = append(kept, lv)
	}
	r.Levels = kept
}

// Vans lists the vehicles, store first excluded, in display order.
func (r *Register) Vans() []Location {
	out := []Location{}
	for _, l := range r.Locations {
		if l.Kind == Van {
			out = append(out, l)
		}
	}
	return out
}

// ---------- the movement register ----------

// Movement finds a movement by id.
func (r *Register) Movement(id string) (Movement, bool) {
	id = normaliseCode(id)
	for _, m := range r.Movements {
		if m.ID == id {
			return m, true
		}
	}
	return Movement{}, false
}

// Record appends one movement after checking it against the register as it
// stands, and refuses anything that would leave physical stock in an
// impossible state.
//
// The check is done by replaying the whole register with the candidate
// movement on the end and comparing the discrepancies before and after. That
// is deliberately heavier than checking one balance: a correction that
// supersedes an earlier movement changes what every later movement was
// replaying against, so a consumption that was fine last week can become
// impossible the moment an earlier transfer is corrected. Comparing the
// replays catches that; checking one balance does not.
func (r *Register) Record(m Movement) (Movement, error) {
	if err := m.validateShape(Today()); err != nil {
		return Movement{}, err
	}
	if err := r.checkReferences(&m); err != nil {
		return Movement{}, err
	}

	before := r.Replay()
	if m.Supersedes != "" {
		original, ok := r.Movement(m.Supersedes)
		if !ok {
			return Movement{}, fmt.Errorf("there is no entry %s in the register to correct", m.Supersedes)
		}
		if before.Superseded[original.ID] {
			return Movement{}, fmt.Errorf("%s has already been corrected by a later entry; correct that one instead", original.ID)
		}
	}

	m.ID = fmt.Sprintf("%s%04d", movePrefix, r.NextMove)
	m.Seq = len(r.Movements) + 1
	m.RecordedAt = time.Now().UTC()

	candidate := make([]Movement, 0, len(r.Movements)+1)
	candidate = append(candidate, r.Movements...)
	candidate = append(candidate, m)
	after := r.replayOf(candidate)

	for _, d := range after.Discrepancies {
		if _, known := before.discrepancyBy[d.MovementID]; known {
			continue
		}
		return Movement{}, fmt.Errorf("%s", d.Note)
	}

	r.Movements = candidate
	r.NextMove++
	return m, nil
}

// checkReferences makes sure a movement names things that exist, and that its
// kind matches the kind of location at each end.
func (r *Register) checkReferences(m *Movement) error {
	if m.Kind == Void {
		return nil
	}
	part, ok := r.Part(m.Part)
	if !ok {
		return fmt.Errorf("%s is not a part on this register's list — add it first, so that what was used has a name and a cost", m.Part)
	}
	if part.Retired && (m.Kind == Receipt || m.Kind == Issue) {
		return fmt.Errorf("%s is retired; a retired part can still be used up, returned or written off, but not ordered onto a van again", part.Describe())
	}
	// The unit cost is stamped onto the movement as it is recorded, so what a
	// job cost in parts is the cost those parts had on the day they were
	// fitted. Re-pricing history every time a supplier puts their prices up
	// would quietly rewrite what every past job cost.
	m.CostEach = part.Cost

	var from, to Location
	if m.From != "" {
		from, ok = r.Location(m.From)
		if !ok {
			return fmt.Errorf("%s is not a van or store on this register — add it first", m.From)
		}
	}
	if m.To != "" {
		to, ok = r.Location(m.To)
		if !ok {
			return fmt.Errorf("%s is not a van or store on this register — add it first", m.To)
		}
		if to.Retired {
			return fmt.Errorf("%s is retired and cannot take stock in; return what is on it to the store instead", to.Describe())
		}
	}

	switch m.Kind {
	case Issue:
		if from.Kind != Warehouse || to.Kind != Van {
			return fmt.Errorf("an issue goes from the store onto a van; %s to %s is %s to %s — record a transfer or a return instead",
				from.Describe(), to.Describe(), from.Kind.Label(), to.Kind.Label())
		}
	case Return:
		if from.Kind != Van || to.Kind != Warehouse {
			return fmt.Errorf("a return comes off a van back into the store; %s to %s is %s to %s — record a transfer or an issue instead",
				from.Describe(), to.Describe(), from.Kind.Label(), to.Kind.Label())
		}
	case Transfer:
		if from.Kind != Van || to.Kind != Van {
			return fmt.Errorf("a transfer is van to van; %s to %s is %s to %s — record an issue or a return instead",
				from.Describe(), to.Describe(), from.Kind.Label(), to.Kind.Label())
		}
	}
	return nil
}

// ---------- replay ----------

// Discrepancy is a movement that took more stock out of a location than the
// replay says was ever in it.
//
// This is not a state the business can be in. Physical stock does not go
// negative: if the register says a van used three capacitors it never had,
// then a transfer, a receipt or an issue was not written down, or the wrong
// van was picked. So the tool neither permits the negative nor quietly clamps
// it to nought — it names the van, the part and the shortfall, and reports
// every balance that passed through the shortfall as unreconciled until
// somebody records the movement that was missed.
type Discrepancy struct {
	MovementID   string       `json:"movementId"`
	Seq          int          `json:"seq"`
	Kind         MovementKind `json:"kind"`
	Part         string       `json:"part"`
	PartName     string       `json:"partName"`
	Location     string       `json:"location"`
	LocationName string       `json:"locationName"`
	Taken        int          `json:"taken"`
	OnHand       int          `json:"onHand"`
	Short        int          `json:"short"`
	JobRef       string       `json:"jobRef"`
	OccurredOn   Date         `json:"occurredOn"`
	Note         string       `json:"note"`
}

// Ledger is the result of replaying the register: a quantity for every part in
// every location, the ones that cannot be trusted, and why.
type Ledger struct {
	qty           map[string]int
	unreconciled  map[string]bool
	Superseded    map[string]bool `json:"superseded"`
	Discrepancies []Discrepancy   `json:"discrepancies"`
	discrepancyBy map[string]Discrepancy
}

func ledgerKey(part, location string) string { return part + "\n" + location }

// Balance is what one part stands at in one location.
type Balance struct {
	Part         string `json:"part"`
	Location     string `json:"location"`
	Qty          int    `json:"qty"`
	Unreconciled bool   `json:"unreconciled"`
}

// On is the balance of one part in one location.
func (l Ledger) On(part, location string) Balance {
	key := ledgerKey(normaliseCode(part), normaliseCode(location))
	return Balance{
		Part:         normaliseCode(part),
		Location:     normaliseCode(location),
		Qty:          l.qty[key],
		Unreconciled: l.unreconciled[key],
	}
}

// Keys lists every part/location pair the replay touched, in a stable order.
func (l Ledger) Keys() [][2]string {
	out := make([][2]string, 0, len(l.qty))
	for key := range l.qty {
		part, location, _ := strings.Cut(key, "\n")
		out = append(out, [2]string{part, location})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return out[i][1] < out[j][1]
	})
	return out
}

// Replay works out every balance from the movement register. It is the only
// place in this tool that produces a quantity, and it is a pure function of
// the movements: running it twice on the same register gives the same answer,
// which is what makes a stored total unnecessary.
func (r *Register) Replay() Ledger { return r.replayOf(r.Movements) }

func (r *Register) replayOf(movements []Movement) Ledger {
	l := Ledger{
		qty:           map[string]int{},
		unreconciled:  map[string]bool{},
		Superseded:    map[string]bool{},
		Discrepancies: []Discrepancy{},
		discrepancyBy: map[string]Discrepancy{},
	}

	// First pass: which entries have been corrected by a later one. A
	// superseded entry contributes nothing; the entry that superseded it
	// carries the corrected facts.
	for _, m := range movements {
		if m.Supersedes != "" {
			l.Superseded[m.Supersedes] = true
		}
	}

	for i, m := range movements {
		if l.Superseded[m.ID] || m.Kind == Void {
			continue
		}
		if m.Kind.TakesOut() {
			key := ledgerKey(m.Part, m.From)
			onHand := l.qty[key]
			if m.Qty > onHand {
				d := Discrepancy{
					MovementID:   m.ID,
					Seq:          i + 1,
					Kind:         m.Kind,
					Part:         m.Part,
					PartName:     r.PartName(m.Part),
					Location:     m.From,
					LocationName: r.LocationName(m.From),
					Taken:        m.Qty,
					OnHand:       onHand,
					Short:        m.Qty - onHand,
					JobRef:       m.JobRef,
					OccurredOn:   m.OccurredOn,
				}
				d.Note = discrepancyNote(d)
				l.Discrepancies = append(l.Discrepancies, d)
				l.discrepancyBy[d.MovementID] = d
				l.unreconciled[key] = true
			}
			l.qty[key] = onHand - m.Qty
		}
		if m.Kind.PutsIn() {
			key := ledgerKey(m.Part, m.To)
			l.qty[key] += m.Qty
			// A location that has been short once stays unreconciled even
			// after a receipt brings the number back above nought: the number
			// is arithmetically fine and factually unexplained, and the second
			// of those is what matters to somebody loading a van.
		}
	}
	return l
}

// discrepancyNote is the sentence the operator reads. It names the van, the
// part, what was taken and what the register says was there, and it says what
// kind of missing paperwork produces this, because that is the actual fix.
func discrepancyNote(d Discrepancy) string {
	job := ""
	if d.JobRef != "" {
		job = fmt.Sprintf(", job %s", d.JobRef)
	}
	return fmt.Sprintf(
		"%s does not hold the %d × %s this entry takes out (%s%s): replaying the register shows %d on hand, %d short. Physical stock cannot go negative, so a receipt, an issue or a transfer into %s has not been recorded, or the movement was recorded against the wrong van. Record the missing movement — this tool will not guess it.",
		d.LocationName, d.Taken, d.PartName, d.Kind.Label(), job, d.OnHand, d.Short, d.Location)
}

// Unreconciled lists every part/location pair whose balance cannot be
// trusted, so a caller can refuse to show a number for it.
func (l Ledger) Unreconciled() [][2]string {
	out := make([][2]string, 0, len(l.unreconciled))
	for key := range l.unreconciled {
		part, location, _ := strings.Cut(key, "\n")
		out = append(out, [2]string{part, location})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return out[i][1] < out[j][1]
	})
	return out
}
