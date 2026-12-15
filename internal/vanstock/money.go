package vanstock

import (
	"fmt"
	"strconv"
	"strings"
)

// Money is an amount in minor units — paise in India, centavos in the
// Philippines. Both currencies this tool serves have exactly two minor digits,
// so one integer type covers both and the unit is never ambiguous.
//
// Nothing in this tool divides money. A part cost multiplied by a whole
// quantity and summed is exact integer arithmetic, so there is no rounding
// step to get wrong: see MinorDigits for the one place a fraction can appear
// and what happens to it.
type Money int64

// MinorDigits is how many decimal places the minor unit carries. Two for both
// INR and PHP.
const MinorDigits = 2

const minorPerMajor = 100

// Currency is the currency a register keeps its costs in. It is the owner's
// choice and is stored with the data, so a figure is never shown without one.
type Currency string

const (
	// INR is the Indian rupee; minor unit the paisa.
	INR Currency = "INR"
	// PHP is the Philippine peso; minor unit the centavo.
	PHP Currency = "PHP"
)

// Symbol is what to print in front of an amount.
func (c Currency) Symbol() string {
	switch c {
	case PHP:
		return "₱"
	default:
		return "₹"
	}
}

// MinorName is what the minor unit is called, for labelling a field so the
// unit is explicit in the interface and not only in the data model.
func (c Currency) MinorName() string {
	switch c {
	case PHP:
		return "centavos"
	default:
		return "paise"
	}
}

// ParseCurrency reads a currency code, defaulting to the rupee for an empty
// one so an old data file without the field still loads.
func ParseCurrency(raw string) (Currency, error) {
	switch Currency(strings.ToUpper(strings.TrimSpace(raw))) {
	case "", INR:
		return INR, nil
	case PHP:
		return PHP, nil
	}
	return "", fmt.Errorf("%q is not a currency this tool knows: use INR or PHP", raw)
}

// ParseMoney reads an amount typed in major units — "1250.75" — and returns it
// in minor units.
//
// More than two decimal places is REFUSED rather than rounded. A part costing
// "12.345" is not a cost this tool can hold exactly, and silently turning it
// into 12.34 or 12.35 would put a number in the register that nobody typed.
// The operator rounds it themselves, deliberately, and types what they decided.
func ParseMoney(raw string) (Money, error) {
	text := strings.TrimSpace(raw)
	text = strings.ReplaceAll(text, ",", "")
	text = strings.TrimPrefix(text, "₹")
	text = strings.TrimPrefix(text, "₱")
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}

	negative := strings.HasPrefix(text, "-")
	text = strings.TrimPrefix(text, "-")

	whole, frac, hasFrac := strings.Cut(text, ".")
	if whole == "" {
		whole = "0"
	}
	if hasFrac && len(frac) > MinorDigits {
		return 0, fmt.Errorf("%q has more than %d decimal places; this tool will not round it for you — type the amount you have decided on", raw, MinorDigits)
	}
	for len(frac) < MinorDigits {
		frac += "0"
	}

	major, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not an amount", raw)
	}
	minor := int64(0)
	if frac != "" {
		minor, err = strconv.ParseInt(frac, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%q is not an amount", raw)
		}
	}
	if major > (1<<62)/minorPerMajor {
		return 0, fmt.Errorf("%q is larger than this tool will hold", raw)
	}

	total := major*minorPerMajor + minor
	if negative {
		total = -total
	}
	return Money(total), nil
}

// String renders an amount in major units with both minor digits, without a
// currency symbol — the caller adds that, because the register knows the
// currency and a bare number does not.
func (m Money) String() string {
	sign := ""
	v := int64(m)
	if v < 0 {
		sign = "-"
		v = -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/minorPerMajor, v%minorPerMajor)
}

// Times multiplies an amount by a whole quantity. Exact: no division, so no
// rounding.
func (m Money) Times(qty int) Money { return Money(int64(m) * int64(qty)) }
