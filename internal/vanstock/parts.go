package vanstock

import (
	"fmt"
	"strings"
)

// LocationKind separates the store from the vehicles. The distinction is not
// decoration: "issue to van" and "return to store" only mean anything if the
// tool knows which end is which, and a technician who picks the wrong end of a
// transfer would otherwise record a plausible-looking movement in the wrong
// direction.
type LocationKind string

const (
	// Warehouse is the fixed store the vans are loaded from.
	Warehouse LocationKind = "warehouse"
	// Van is a vehicle carrying stock to jobs.
	Van LocationKind = "van"
)

// ParseLocationKind reads a location kind.
func ParseLocationKind(raw string) (LocationKind, error) {
	switch LocationKind(strings.ToLower(strings.TrimSpace(raw))) {
	case Warehouse:
		return Warehouse, nil
	case Van, "":
		return Van, nil
	}
	return "", fmt.Errorf("%q is not a kind of location: use warehouse or van", raw)
}

// Label is the kind in words, for a sentence the operator reads.
func (k LocationKind) Label() string {
	if k == Warehouse {
		return "warehouse"
	}
	return "van"
}

// Location is one place stock can sit: the store, or a named van.
//
// There is no quantity field here, and there is not going to be one. What a
// van holds is a consequence of the movements recorded against it, worked out
// by replaying them — see Register.Replay. A stored per-van quantity is a
// second copy of the truth that goes out of step the first time a movement is
// corrected.
type Location struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Kind       LocationKind `json:"kind"`
	Technician string       `json:"technician"`
	Trade      string       `json:"trade"`
	Notes      string       `json:"notes"`
	Retired    bool         `json:"retired"`
}

// Validate normalises a location and refuses one that cannot be referred to.
func (l *Location) Validate() error {
	l.ID = normaliseCode(l.ID)
	l.Name = strings.TrimSpace(l.Name)
	l.Technician = strings.TrimSpace(l.Technician)
	l.Trade = strings.TrimSpace(l.Trade)
	l.Notes = strings.TrimSpace(l.Notes)
	if l.ID == "" {
		return fmt.Errorf("a van or store needs a short code, such as VAN-02 or STORE")
	}
	if err := asciiOnly(l.ID, "a location code"); err != nil {
		return err
	}
	if l.Name == "" {
		l.Name = l.ID
	}
	kind, err := ParseLocationKind(string(l.Kind))
	if err != nil {
		return err
	}
	l.Kind = kind
	return nil
}

// Describe names a location the way it should appear in an error message.
func (l Location) Describe() string {
	if l.Name != "" && l.Name != l.ID {
		return fmt.Sprintf("%s (%s)", l.Name, l.ID)
	}
	return l.ID
}

// Part is one stock-keeping item: a capacitor, a gas valve, an MCB.
//
// Code is the part number and is also what a scanner reads off the bin label,
// so it is restricted to the printable ASCII a Code 128 Set B symbol can carry
// — see code128.go. Cost is per unit, in the register's currency, in minor
// units.
type Part struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Unit     string `json:"unit"`
	Category string `json:"category"`
	Cost     Money  `json:"cost"`
	Supplier string `json:"supplier"`
	Notes    string `json:"notes"`
	Retired  bool   `json:"retired"`
}

// Validate normalises a part and refuses one that cannot be scanned or named.
func (p *Part) Validate() error {
	p.Code = normaliseCode(p.Code)
	p.Name = strings.TrimSpace(p.Name)
	p.Unit = strings.TrimSpace(p.Unit)
	p.Category = strings.TrimSpace(p.Category)
	p.Supplier = strings.TrimSpace(p.Supplier)
	p.Notes = strings.TrimSpace(p.Notes)
	if p.Code == "" {
		return fmt.Errorf("a part needs a code — the number you would read off the box or the bin label")
	}
	if err := asciiOnly(p.Code, "a part code"); err != nil {
		return err
	}
	if len(p.Code) > 48 {
		return fmt.Errorf("the part code %q is longer than 48 characters, which is more than a van label can carry legibly", p.Code)
	}
	if p.Name == "" {
		return fmt.Errorf("the part %s needs a name a technician would recognise", p.Code)
	}
	if p.Unit == "" {
		p.Unit = "each"
	}
	if p.Cost < 0 {
		return fmt.Errorf("the cost of %s cannot be negative", p.Code)
	}
	return nil
}

// Describe names a part the way it should appear in an error message.
func (p Part) Describe() string { return fmt.Sprintf("%s %s", p.Code, p.Name) }

// normaliseCode upper-cases and trims a code so "van-02", "VAN-02 " and
// "Van-02" are the same van. Scanners and keyboards disagree about case and a
// register with two spellings of one van is a register with no balances.
func normaliseCode(raw string) string {
	return strings.ToUpper(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

// asciiOnly refuses anything a Code 128 Set B barcode cannot carry, so a code
// is never accepted that the tool then cannot print a label for.
func asciiOnly(code, what string) error {
	for _, r := range code {
		if r < 32 || r > 126 {
			return fmt.Errorf("%s cannot contain %q: it must be printable ASCII, so that a barcode label can carry it", what, r)
		}
	}
	return nil
}
