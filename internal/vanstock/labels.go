package vanstock

import (
	"fmt"
	"html"
	"strings"
)

// Labels. One SVG per part, in millimetres, so what comes out of the printer
// is the size it says it is rather than whatever the browser felt like.
//
// The payload is the part code and nothing else. No prefix, no separator, no
// embedded quantity: a scanner typing the code into this tool's scan box has
// to produce exactly the string the parts list holds, and anything added to
// the symbol is something that has to be stripped off again by code that could
// be wrong.
const (
	// LabelModuleMM is the width of one barcode module. 0.33mm is a common
	// narrow-element width for a desktop thermal printer; a wider module is
	// easier to read and takes more label.
	LabelModuleMM = 0.33
	// LabelMarginMM is the white margin around the whole label.
	LabelMarginMM = 2.0
	// LabelBarsMM is the height of the bars themselves.
	LabelBarsMM = 11.0
	// LabelHeightMM is the whole label height.
	LabelHeightMM = 25.0
)

// LabelInput is what goes on one bin label.
type LabelInput struct {
	Code     string
	Name     string
	Location string
	Unit     string
	Level    string
}

// LabelFor builds the label for a part, optionally as it sits in one van —
// which is where the reorder level on the label comes from, because a level is
// per van and a label that quoted a firm-wide one would be quoting a number
// this tool does not hold.
func (r *Register) LabelFor(code, location string) (LabelInput, error) {
	code = normaliseCode(code)
	part, ok := r.Part(code)
	if !ok {
		return LabelInput{}, fmt.Errorf("%s is not a part on this register's list, so there is nothing to print a label for", code)
	}
	in := LabelInput{Code: part.Code, Name: part.Name, Unit: part.Unit}
	if location != "" {
		loc, ok := r.Location(normaliseCode(location))
		if !ok {
			return LabelInput{}, fmt.Errorf("%s is not a van or store on this register", location)
		}
		in.Location = loc.Describe()
		if level, has := r.Level(part.Code, loc.ID); has {
			in.Level = fmt.Sprintf("reorder at %d", level.Level)
			if level.TopUpTo > 0 {
				in.Level = fmt.Sprintf("reorder at %d, top up to %d", level.Level, level.TopUpTo)
			}
		} else {
			in.Level = "no reorder level set"
		}
	}
	return in, nil
}

// LabelSVG renders one bin label. The width follows from the barcode: the
// quiet zones and the symbol at LabelModuleMM a module, plus the margins.
func LabelSVG(in LabelInput) (string, error) {
	pattern, err := Code128Pattern(in.Code)
	if err != nil {
		return "", err
	}

	totalModules := len(pattern) + 2*Code128QuietModules
	width := 2*LabelMarginMM + float64(totalModules)*LabelModuleMM
	if width < 50 {
		width = 50
	}
	height := float64(LabelHeightMM)

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%.2fmm" height="%.2fmm" viewBox="0 0 %.2f %.2f" role="img" aria-label="Part label %s">`,
		width, height, width, height, html.EscapeString(in.Code))
	fmt.Fprintf(&b, `<title>%s</title>`, html.EscapeString(in.Code+" — "+in.Name))
	fmt.Fprintf(&b, `<rect x="0" y="0" width="%.2f" height="%.2f" fill="#ffffff"/>`, width, height)

	// Each line gets the whole width. Nothing shares a line with anything
	// else, because two pieces of text on one line is how a long part name
	// ends up printed over the top of a van number. The clips are budgeted
	// against the label: at font size 2.2, Helvetica averages about 1.1mm a
	// character.
	chars := int((width - 2*LabelMarginMM) / 1.15)
	fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" font-family="Helvetica, Arial, sans-serif" font-size="3.1" font-weight="bold" fill="#000000">%s</text>`,
		LabelMarginMM, 5.0, html.EscapeString(clipLabel(in.Name, chars*3/4)))
	second := in.Location
	if in.Level != "" {
		second = strings.TrimSpace(second + " · " + in.Level)
		second = strings.TrimPrefix(second, "· ")
	}
	if in.Unit != "" {
		second = strings.TrimSpace(second + " · " + in.Unit)
		second = strings.TrimPrefix(second, "· ")
	}
	if second != "" {
		fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" font-family="Helvetica, Arial, sans-serif" font-size="2.2" fill="#000000">%s</text>`,
			LabelMarginMM, 8.2, html.EscapeString(clipLabel(second, chars)))
	}

	// The bars. One rectangle per run of bar modules, starting after the left
	// quiet zone.
	barTop := 9.2
	x := LabelMarginMM + float64(Code128QuietModules)*LabelModuleMM
	for i := 0; i < len(pattern); {
		j := i
		for j < len(pattern) && pattern[j] == pattern[i] {
			j++
		}
		runWidth := float64(j-i) * LabelModuleMM
		if pattern[i] == '1' {
			fmt.Fprintf(&b, `<rect x="%.3f" y="%.2f" width="%.3f" height="%.2f" fill="#000000"/>`,
				x, barTop, runWidth, LabelBarsMM)
		}
		x += runWidth
		i = j
	}

	// The part code in human-readable form under the bars: the line somebody
	// types in when the label is scuffed and the scanner will not read it.
	fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" text-anchor="middle" font-family="Courier, monospace" font-size="3" letter-spacing="0.25" fill="#000000">%s</text>`,
		width/2, barTop+LabelBarsMM+3.4, html.EscapeString(in.Code))
	b.WriteString(`</svg>`)
	return b.String(), nil
}

// clipLabel shortens a line that will not fit, with an ellipsis, so a long
// name cannot run off the label and silently lose the part that mattered.
func clipLabel(s string, max int) string {
	runes := []rune(s)
	if max < 1 {
		max = 1
	}
	if len(runes) <= max {
		return s
	}
	if max <= 1 {
		return "…"
	}
	return string(runes[:max-1]) + "…"
}
