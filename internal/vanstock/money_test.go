package vanstock

import (
	"strings"
	"testing"
)

// Money is integer minor units. The rounding rule is that there is none: an
// amount with more decimal places than the currency has is refused, so no
// number ever enters the register that nobody typed.
func TestParseMoney(t *testing.T) {
	ok := []struct {
		in   string
		want Money
	}{
		{"", 0},
		{"0", 0},
		{"1", 100},
		{"12.5", 1250},
		{"12.50", 1250},
		{"480", 48000},
		{"215.50", 21550},
		{"1,250.75", 125075},
		{"₹99.99", 9999},
		{"₱1.05", 105},
		{".5", 50},
		{"-12.25", -1225},
	}
	for _, c := range ok {
		got, err := ParseMoney(c.in)
		if err != nil {
			t.Fatalf("ParseMoney(%q): %v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("ParseMoney(%q) = %d, want %d", c.in, got, c.want)
		}
	}

	bad := []string{"12.345", "1.001", "abc", "12.5.5"}
	for _, in := range bad {
		if got, err := ParseMoney(in); err == nil {
			t.Fatalf("ParseMoney(%q) = %d, want a refusal", in, got)
		}
	}
	if _, err := ParseMoney("12.345"); err == nil || !strings.Contains(err.Error(), "will not round it for you") {
		t.Fatalf("the refusal should say the tool does not round: %v", err)
	}
}

func TestMoneyFormatsAndMultipliesExactly(t *testing.T) {
	cases := []struct {
		m    Money
		want string
	}{{0, "0.00"}, {5, "0.05"}, {50, "0.50"}, {48000, "480.00"}, {21550, "215.50"}, {-1225, "-12.25"}}
	for _, c := range cases {
		if got := c.m.String(); got != c.want {
			t.Fatalf("Money(%d).String() = %q, want %q", c.m, got, c.want)
		}
	}
	// 7 × ₹215.50 = ₹1508.50 exactly. A float would give 1508.4999999999998.
	if got := Money(21550).Times(7); got != 150850 {
		t.Fatalf("7 × 21550 = %d, want 150850", got)
	}
	if got := Money(1).Times(3); got != 3 {
		t.Fatalf("three paise is three paise, got %d", got)
	}
}

func TestCurrency(t *testing.T) {
	if c, err := ParseCurrency("php"); err != nil || c != PHP {
		t.Fatalf("ParseCurrency(php) = %v, %v", c, err)
	}
	if c, err := ParseCurrency(""); err != nil || c != INR {
		t.Fatalf("an empty currency should default to the rupee, got %v %v", c, err)
	}
	if _, err := ParseCurrency("USD"); err == nil {
		t.Fatal("a currency this tool does not serve should be refused, not guessed")
	}
	if INR.MinorName() != "paise" || PHP.MinorName() != "centavos" {
		t.Fatal("the minor unit has to be nameable, so a form can say what it wants")
	}
}

// What a job cost in parts is the cost those parts had when they were fitted,
// not the cost the supplier charges today.
func TestJobPartsCostUsesTheCostOnTheDay(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 4, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 4, From: "STORE", To: "VAN-01"})
	record(t, r, Movement{Kind: Consumption, Part: "CAP-45", Qty: 2, From: "VAN-01", JobRef: "JOB-21"})

	// The supplier puts the price up afterwards.
	if _, err := r.PutPart(Part{Code: "CAP-45", Name: "Run capacitor 45uF", Unit: "each", Cost: 99900}); err != nil {
		t.Fatalf("PutPart: %v", err)
	}

	job, err := r.Job("JOB-21")
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if job.PartsCost != 96000 {
		t.Fatalf("2 × ₹480.00 = ₹960.00 = 96000 paise, got %d", job.PartsCost)
	}
	if job.Items != 2 || len(job.Vans) != 1 || job.Vans[0] != "VAN-01" {
		t.Fatalf("the job should know what came off which van: %+v", job)
	}
}

// A corrected consumption stays visible on the job and out of its total.
func TestACorrectedConsumptionLeavesTheJobTotalRight(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "MCB-32", Qty: 6, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "MCB-32", Qty: 3, From: "STORE", To: "VAN-01"})
	record(t, r, Movement{Kind: Issue, Part: "MCB-32", Qty: 3, From: "STORE", To: "VAN-02"})
	wrong := record(t, r, Movement{Kind: Consumption, Part: "MCB-32", Qty: 2, From: "VAN-01", JobRef: "JOB-30"})
	record(t, r, Movement{Kind: Consumption, Part: "MCB-32", Qty: 2, From: "VAN-02", JobRef: "JOB-30",
		Supersedes: wrong.ID, Reason: "Suresh did this one, not Ravi"})

	job, err := r.Job("JOB-30")
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if len(job.Lines) != 2 {
		t.Fatalf("both entries belong on the job's history: %+v", job.Lines)
	}
	if job.Items != 2 {
		t.Fatalf("only the live entry counts towards what was used: %d", job.Items)
	}
	if job.PartsCost != 43100 {
		t.Fatalf("2 × ₹215.50 = ₹431.00 = 43100 paise, got %d", job.PartsCost)
	}
	corrected := 0
	for _, line := range job.Lines {
		if line.Corrected {
			corrected++
		}
	}
	if corrected != 1 {
		t.Fatalf("exactly one line should be marked as corrected, got %d", corrected)
	}
	if _, err := r.Job("JOB-NOPE"); err == nil {
		t.Fatal("a job nothing was booked to must say so, not come back empty")
	}
}

// A scan that misses must say it missed. An empty, calm-looking result for an
// unknown code is the most dangerous answer this tool could give.
func TestScanMissSaysItIsNotInTheData(t *testing.T) {
	r := fixture(t)
	out := r.Scan("WHO-KNOWS", "VAN-01")
	if out.Found {
		t.Fatal("an unknown code must not come back as found")
	}
	for _, want := range []string{"not in this tool's parts list", "not a part with no stock"} {
		if !strings.Contains(out.Note, want) {
			t.Fatalf("the miss should say %q; got %q", want, out.Note)
		}
	}
	if len(out.Rows) != 0 {
		t.Fatal("a miss has no rows")
	}
	if blank := r.Scan("", ""); blank.Found || blank.Note == "" {
		t.Fatal("an empty scan should say so")
	}
}

func TestScanFindsThePartAndPutsTheScannedVanFirst(t *testing.T) {
	r := fixture(t)
	record(t, r, Movement{Kind: Receipt, Part: "CAP-45", Qty: 9, To: "STORE"})
	record(t, r, Movement{Kind: Issue, Part: "CAP-45", Qty: 2, From: "STORE", To: "VAN-02"})

	out := r.Scan("cap-45", "VAN-02")
	if !out.Found || out.Part.Code != "CAP-45" {
		t.Fatalf("want the part found: %+v", out)
	}
	if len(out.Rows) == 0 || out.Rows[0].Location != "VAN-02" {
		t.Fatalf("the van that was scanned should come first: %+v", out.Rows)
	}
	if out.Rows[0].Qty != 2 {
		t.Fatalf("want 2 in VAN-02, got %d", out.Rows[0].Qty)
	}
	if !strings.Contains(out.Note, "no reorder level is set") {
		t.Fatalf("the scan should report the level state, not just the number: %q", out.Note)
	}
}

// The label a part gets printed on carries that part's code and nothing else,
// and it decodes back to exactly what went in.
func TestLabelCarriesThePartCodeAndNothingElse(t *testing.T) {
	r := fixture(t)
	in, err := r.LabelFor("CAP-45", "VAN-01")
	if err != nil {
		t.Fatalf("LabelFor: %v", err)
	}
	if in.Level != "no reorder level set" {
		t.Fatalf("a label for a van with no level must say so, got %q", in.Level)
	}
	svg, err := LabelSVG(in)
	if err != nil {
		t.Fatalf("LabelSVG: %v", err)
	}
	if !strings.HasPrefix(svg, "<svg") || !strings.HasSuffix(svg, "</svg>") {
		t.Fatal("the label should be one SVG document")
	}
	if !strings.Contains(svg, "CAP-45") {
		t.Fatal("the label should print the code in human-readable form too")
	}
	pattern, err := Code128Pattern("CAP-45")
	if err != nil {
		t.Fatalf("Code128Pattern: %v", err)
	}
	back, err := Code128Decode(pattern)
	if err != nil || back != "CAP-45" {
		t.Fatalf("the symbol should decode to exactly the part code, got %q %v", back, err)
	}
	if _, err := r.LabelFor("NOT-A-PART", ""); err == nil {
		t.Fatal("there is nothing to print for a part that is not on the list")
	}
}

func TestFilenameIsSafe(t *testing.T) {
	if got := Filename("job", "JOB-12/../etc", "csv"); strings.Contains(got, "/") || strings.Contains(got, "..") {
		t.Fatalf("a download name must not carry a path: %q", got)
	}
	if got := Filename("job", "", "csv"); got != "job.csv" {
		t.Fatalf("want job.csv, got %q", got)
	}
}
