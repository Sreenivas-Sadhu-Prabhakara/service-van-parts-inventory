package vanstock

import (
	"fmt"
	"strings"
	"time"
)

// MovementKind is what happened. Six of them move stock and one of them
// cancels an earlier entry.
//
// Issue, Transfer and Return all take the same shape — out of one location,
// into another — and share one arithmetic path. They are separate kinds
// because they are separate events to the person recording them, and because a
// van that keeps receiving "transfers" from the store when nobody is issuing
// is a van whose paperwork is being filled in from memory.
type MovementKind string

const (
	// Receipt is stock arriving from a supplier into a location.
	Receipt MovementKind = "receipt"
	// Issue is stock going from the store onto a van.
	Issue MovementKind = "issue"
	// Transfer is stock going from one van to another.
	Transfer MovementKind = "transfer"
	// Return is unused stock coming off a van back into the store.
	Return MovementKind = "return"
	// Consumption is stock fitted on a job and gone.
	Consumption MovementKind = "consumption"
	// WriteOff is stock lost, damaged or scrapped.
	WriteOff MovementKind = "writeoff"
	// Void supersedes an earlier movement without moving anything, for an
	// entry that should never have been made at all.
	Void MovementKind = "void"
)

type kindSpec struct {
	label    string
	takesOut bool
	putsIn   bool
	needsJob bool
}

var kindSpecs = map[MovementKind]kindSpec{
	Receipt:     {label: "receipt from a supplier", putsIn: true},
	Issue:       {label: "issue to a van", takesOut: true, putsIn: true},
	Transfer:    {label: "transfer between vans", takesOut: true, putsIn: true},
	Return:      {label: "return to the store", takesOut: true, putsIn: true},
	Consumption: {label: "used on a job", takesOut: true, needsJob: true},
	WriteOff:    {label: "written off", takesOut: true},
	Void:        {label: "voided an earlier entry"},
}

// AllKinds lists the movement kinds in the order the interface offers them.
func AllKinds() []MovementKind {
	return []MovementKind{Receipt, Issue, Consumption, Return, Transfer, WriteOff, Void}
}

// ParseKind reads a movement kind and refuses an unknown one rather than
// letting it through to a switch statement that quietly does nothing.
func ParseKind(raw string) (MovementKind, error) {
	k := MovementKind(strings.ToLower(strings.TrimSpace(raw)))
	if _, ok := kindSpecs[k]; !ok {
		return "", fmt.Errorf("%q is not a kind of movement this tool records", raw)
	}
	return k, nil
}

// Label is the kind in words.
func (k MovementKind) Label() string {
	if spec, ok := kindSpecs[k]; ok {
		return spec.label
	}
	return string(k)
}

// TakesOut reports whether the kind removes stock from its From location.
func (k MovementKind) TakesOut() bool { return kindSpecs[k].takesOut }

// PutsIn reports whether the kind adds stock to its To location.
func (k MovementKind) PutsIn() bool { return kindSpecs[k].putsIn }

// Movement is one line of the stock register: append-only, never edited,
// never deleted, never back-dated.
//
// Two dates, deliberately apart. OccurredOn is what the person says happened
// and when — the day the part went into the boiler. RecordedAt is when this
// tool wrote the line down, set by the tool and not by the form. A part fitted
// on Friday and keyed in on Monday has both facts, and neither pretends to be
// the other.
//
// A mistake is corrected by recording a NEW movement that carries Supersedes:
// the id of the one it replaces. Both lines stay in the register, the
// superseded one visibly struck through, and the balances follow the
// correction because they are replayed from the lines rather than stored.
type Movement struct {
	ID         string       `json:"id"`
	Seq        int          `json:"seq"`
	Kind       MovementKind `json:"kind"`
	Part       string       `json:"part"`
	Qty        int          `json:"qty"`
	From       string       `json:"from"`
	To         string       `json:"to"`
	JobRef     string       `json:"jobRef"`
	PORef      string       `json:"poRef"`
	POLine     int          `json:"poLine"`
	CostEach   Money        `json:"costEach"`
	Reason     string       `json:"reason"`
	Supersedes string       `json:"supersedes"`
	OccurredOn Date         `json:"occurredOn"`
	RecordedAt time.Time    `json:"recordedAt"`
	By         string       `json:"by"`
}

// validateShape checks a movement against its own kind, without needing the
// register: the fields a kind requires are present and the ones it has no
// meaning for are empty.
func (m *Movement) validateShape(today Date) error {
	kind, err := ParseKind(string(m.Kind))
	if err != nil {
		return err
	}
	m.Kind = kind
	spec := kindSpecs[kind]

	m.Part = normaliseCode(m.Part)
	m.From = normaliseCode(m.From)
	m.To = normaliseCode(m.To)
	m.JobRef = strings.TrimSpace(m.JobRef)
	m.PORef = normaliseCode(m.PORef)
	m.Reason = strings.TrimSpace(m.Reason)
	m.Supersedes = normaliseCode(m.Supersedes)
	m.By = strings.TrimSpace(m.By)

	if kind == Void {
		if m.Supersedes == "" {
			return fmt.Errorf("a void has to say which entry it cancels")
		}
		if m.Reason == "" {
			return fmt.Errorf("a void needs a reason, so the register says why the entry was cancelled")
		}
		m.Part, m.From, m.To, m.JobRef, m.PORef, m.POLine, m.Qty, m.CostEach = "", "", "", "", "", 0, 0, 0
	} else {
		if m.Part == "" {
			return fmt.Errorf("a %s has to name a part", kind.Label())
		}
		if m.Qty <= 0 {
			return fmt.Errorf("a %s needs a quantity of at least one; this tool does not record a movement of nothing, and a reversal is a correction, not a negative quantity", kind.Label())
		}
		if spec.takesOut && m.From == "" {
			return fmt.Errorf("a %s has to say which van or store the stock came out of", kind.Label())
		}
		if !spec.takesOut {
			m.From = ""
		}
		if spec.putsIn && m.To == "" {
			return fmt.Errorf("a %s has to say which van or store the stock went into", kind.Label())
		}
		if !spec.putsIn {
			m.To = ""
		}
		if spec.takesOut && spec.putsIn && m.From == m.To {
			return fmt.Errorf("a %s from %s to itself moves nothing", kind.Label(), m.From)
		}
		if spec.needsJob && m.JobRef == "" {
			return fmt.Errorf("a part used on a job has to name the job, or nobody can say later what the job cost in parts")
		}
		if !spec.needsJob {
			m.JobRef = ""
		}
		if kind == WriteOff && m.Reason == "" {
			return fmt.Errorf("a write-off needs a reason: stock does not leave a van by itself")
		}
		if kind != Receipt {
			m.PORef, m.POLine = "", 0
		}
	}

	if m.OccurredOn.Zero() {
		m.OccurredOn = today
	}
	// An event cannot have happened tomorrow. It can have happened last week
	// and be keyed in today — that is what the two date fields are for — but
	// the register is not a diary of things that have not happened yet.
	if m.OccurredOn.After(today) {
		return fmt.Errorf("%s is in the future; record a movement after it has happened, not before", m.OccurredOn)
	}
	return nil
}

// Describe is the movement in one sentence, for the register view and for an
// error message about it.
func (m Movement) Describe() string {
	switch m.Kind {
	case Void:
		return fmt.Sprintf("voided %s", m.Supersedes)
	case Receipt:
		return fmt.Sprintf("%d × %s received into %s", m.Qty, m.Part, m.To)
	case Consumption:
		return fmt.Sprintf("%d × %s used from %s on job %s", m.Qty, m.Part, m.From, m.JobRef)
	case WriteOff:
		return fmt.Sprintf("%d × %s written off from %s", m.Qty, m.Part, m.From)
	default:
		return fmt.Sprintf("%d × %s moved from %s to %s", m.Qty, m.Part, m.From, m.To)
	}
}
