package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func newTestServer(t *testing.T) (*Server, *Store) {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "register.json"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>t</title>")}}
	return NewServer(store, ui), store
}

func do(t *testing.T, srv *Server, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshalling the request: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, reader)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body.String(), err)
	}
	return out
}

func okJSON(t *testing.T, srv *Server, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	rec := do(t, srv, method, target, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s %s = %d: %s", method, target, rec.Code, rec.Body.String())
	}
	return rec
}

// A worked register over the API, which is also the shortest honest smoke test
// of the whole stack.
func seed(t *testing.T, srv *Server) {
	t.Helper()
	okJSON(t, srv, http.MethodPost, "/api/starter", map[string]string{})
	okJSON(t, srv, http.MethodPut, "/api/part", map[string]any{
		"code": "CAP-45", "name": "Run capacitor 45uF", "unit": "each", "cost": "480.00", "category": "HVAC",
	})
	okJSON(t, srv, http.MethodPut, "/api/level", map[string]any{
		"location": "VAN-01", "part": "CAP-45", "level": 2, "topUpTo": 5,
	})
	okJSON(t, srv, http.MethodPost, "/api/movement", map[string]any{
		"kind": "receipt", "part": "CAP-45", "qty": 10, "to": "STORE",
	})
	okJSON(t, srv, http.MethodPost, "/api/movement", map[string]any{
		"kind": "issue", "part": "CAP-45", "qty": 4, "from": "STORE", "to": "VAN-01",
	})
}

func TestServerServesTheEmbeddedInterface(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := do(t, srv, http.MethodGet, "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
}

func TestStateAndBoardOverTheAPI(t *testing.T) {
	srv, _ := newTestServer(t)
	seed(t, srv)

	state := decode[struct {
		Firm struct {
			Currency string `json:"currency"`
		} `json:"firm"`
		Symbol    string                  `json:"symbol"`
		Parts     []struct{ Code string } `json:"parts"`
		Locations []struct{ ID string }   `json:"locations"`
		Counts    struct {
			Movements int `json:"movements"`
		} `json:"counts"`
	}](t, okJSON(t, srv, http.MethodGet, "/api/state", nil))
	if len(state.Parts) != 1 || len(state.Locations) != 3 || state.Counts.Movements != 2 {
		t.Fatalf("state does not reflect what was recorded: %+v", state)
	}
	if state.Symbol == "" || state.Firm.Currency == "" {
		t.Fatal("a figure must never be shown without the currency it is in")
	}

	board := decode[struct {
		Rows []struct {
			Part      string `json:"part"`
			Qty       int    `json:"qty"`
			State     string `json:"state"`
			Suggested int    `json:"suggested"`
			Basis     struct {
				Note string `json:"note"`
			} `json:"basis"`
		} `json:"rows"`
		Summary struct {
			Below   int `json:"below"`
			NoLevel int `json:"noLevel"`
		} `json:"summary"`
	}](t, okJSON(t, srv, http.MethodGet, "/api/board?location=VAN-01", nil))
	if len(board.Rows) != 1 || board.Rows[0].Qty != 4 || board.Rows[0].State != "ok" {
		t.Fatalf("van 1 should hold 4, above its level of 2: %+v", board.Rows)
	}

	if rec := do(t, srv, http.MethodGet, "/api/board?location=VAN-77", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("a van that does not exist should be a 404, got %d", rec.Code)
	}
}

// Recording a consumption a van cannot cover is refused over the API too, with
// the van named in the message the interface will show.
func TestRecordingBeyondVanStockIsRefusedWithTheVanNamed(t *testing.T) {
	srv, _ := newTestServer(t)
	seed(t, srv)

	rec := do(t, srv, http.MethodPost, "/api/movement", map[string]any{
		"kind": "consumption", "part": "CAP-45", "qty": 9, "from": "VAN-01", "jobRef": "JOB-4",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("want 422, got %d: %s", rec.Code, rec.Body.String())
	}
	body := decode[struct {
		Error string `json:"error"`
	}](t, rec)
	for _, want := range []string{"Van 1", "4 on hand", "cannot go negative"} {
		if !strings.Contains(body.Error, want) {
			t.Fatalf("the error should mention %q: %q", want, body.Error)
		}
	}

	// And nothing was written: the board is unchanged.
	board := decode[struct {
		Rows []struct {
			Qty int `json:"qty"`
		} `json:"rows"`
	}](t, okJSON(t, srv, http.MethodGet, "/api/board?location=VAN-01", nil))
	if board.Rows[0].Qty != 4 {
		t.Fatalf("a refused movement changed the balance to %d", board.Rows[0].Qty)
	}
}

// A select element sends its own label text when an option has no value, so
// the server validates every selection rather than trusting the form.
func TestTheServerRefusesPlaceholderSelections(t *testing.T) {
	srv, _ := newTestServer(t)
	seed(t, srv)

	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"placeholder kind", map[string]any{"kind": "— pick one —", "part": "CAP-45", "qty": 1, "to": "STORE"}, "not a kind of movement"},
		{"placeholder van", map[string]any{"kind": "issue", "part": "CAP-45", "qty": 1, "from": "STORE", "to": "— not allocated —"}, "not a van or store"},
		{"placeholder part", map[string]any{"kind": "receipt", "part": "— pick a part —", "qty": 1, "to": "STORE"}, "not a part on this register"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := do(t, srv, http.MethodPost, "/api/movement", c.body)
			if rec.Code == http.StatusOK {
				t.Fatalf("a placeholder was accepted as a real selection: %s", rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), c.want) {
				t.Fatalf("want %q in the refusal, got %s", c.want, rec.Body.String())
			}
		})
	}
}

func TestScanOverTheAPI(t *testing.T) {
	srv, _ := newTestServer(t)
	seed(t, srv)

	hit := decode[struct {
		Found bool   `json:"found"`
		Note  string `json:"note"`
		Rows  []struct {
			Location string `json:"location"`
			Qty      int    `json:"qty"`
		} `json:"rows"`
	}](t, okJSON(t, srv, http.MethodGet, "/api/scan?code=cap-45&location=VAN-01", nil))
	if !hit.Found || len(hit.Rows) == 0 || hit.Rows[0].Location != "VAN-01" || hit.Rows[0].Qty != 4 {
		t.Fatalf("a scan in van 1 should answer for van 1 first: %+v", hit)
	}

	miss := decode[struct {
		Found bool   `json:"found"`
		Note  string `json:"note"`
	}](t, okJSON(t, srv, http.MethodGet, "/api/scan?code=XYZ-1&location=VAN-01", nil))
	if miss.Found || !strings.Contains(miss.Note, "not in this tool's parts list") {
		t.Fatalf("an unknown code must be reported as unknown: %+v", miss)
	}
}

func TestLabelIsSVG(t *testing.T) {
	srv, _ := newTestServer(t)
	seed(t, srv)

	rec := okJSON(t, srv, http.MethodGet, "/api/label.svg?code=CAP-45&location=VAN-01", nil)
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "<svg") || !strings.Contains(rec.Body.String(), "CAP-45") {
		t.Fatalf("the label does not look like a labelled barcode: %s", rec.Body.String()[:120])
	}
	if rec := do(t, srv, http.MethodGet, "/api/label.svg?code=NOPE", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("a label for a part that does not exist should 404, got %d", rec.Code)
	}
}

func TestOrderLifecycleOverTheAPI(t *testing.T) {
	srv, _ := newTestServer(t)
	seed(t, srv)
	// Use three off the van so it falls to 1, below its level of 2.
	okJSON(t, srv, http.MethodPost, "/api/movement", map[string]any{
		"kind": "consumption", "part": "CAP-45", "qty": 3, "from": "VAN-01", "jobRef": "JOB-8",
	})

	suggestion := decode[struct {
		Lines []struct {
			Part string `json:"part"`
			Qty  int    `json:"qty"`
			Dest string `json:"dest"`
		} `json:"lines"`
	}](t, okJSON(t, srv, http.MethodGet, "/api/suggest?location=VAN-01", nil))
	if len(suggestion.Lines) != 1 || suggestion.Lines[0].Qty != 4 {
		t.Fatalf("top up to 5 from 1 on hand = 4: %+v", suggestion.Lines)
	}

	order := decode[struct {
		Ref string `json:"ref"`
	}](t, okJSON(t, srv, http.MethodPost, "/api/order", map[string]any{
		"supplier": "Spares Co",
		"lines":    []map[string]any{{"part": "CAP-45", "qty": 4, "dest": "VAN-01"}},
	}))
	if order.Ref == "" {
		t.Fatal("a placed order needs a reference")
	}

	// Asked again, there is nothing more to order.
	again := decode[struct {
		Lines   []struct{} `json:"lines"`
		Covered []struct {
			Part string `json:"part"`
		} `json:"covered"`
	}](t, okJSON(t, srv, http.MethodGet, "/api/suggest?location=VAN-01", nil))
	if len(again.Lines) != 0 || len(again.Covered) != 1 {
		t.Fatalf("the shortfall is already on order: %+v", again)
	}

	okJSON(t, srv, http.MethodPost, "/api/order/receive", map[string]any{"ref": order.Ref, "line": 1, "qty": 4})
	if rec := do(t, srv, http.MethodPost, "/api/order/receive", map[string]any{"ref": order.Ref, "line": 1, "qty": 1}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("receiving past the order should be refused, got %d: %s", rec.Code, rec.Body.String())
	}

	board := decode[struct {
		Rows []struct {
			Qty   int    `json:"qty"`
			State string `json:"state"`
		} `json:"rows"`
	}](t, okJSON(t, srv, http.MethodGet, "/api/board?location=VAN-01", nil))
	if board.Rows[0].Qty != 5 || board.Rows[0].State != "ok" {
		t.Fatalf("after receiving 4 the van holds 5: %+v", board.Rows)
	}
}

func TestExportsAreCSV(t *testing.T) {
	srv, _ := newTestServer(t)
	seed(t, srv)
	okJSON(t, srv, http.MethodPost, "/api/movement", map[string]any{
		"kind": "consumption", "part": "CAP-45", "qty": 1, "from": "VAN-01", "jobRef": "JOB-9",
	})

	for _, target := range []string{"/api/stock.csv", "/api/movements.csv", "/api/job.csv?ref=JOB-9"} {
		rec := okJSON(t, srv, http.MethodGet, target, nil)
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
			t.Fatalf("%s Content-Type = %q", target, ct)
		}
		if !strings.Contains(rec.Header().Get("Content-Disposition"), ".csv") {
			t.Fatalf("%s should download as a file", target)
		}
	}
	if rec := do(t, srv, http.MethodGet, "/api/job.csv?ref=NOPE", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("a job with no parts booked to it should 404, got %d", rec.Code)
	}

	movements := okJSON(t, srv, http.MethodGet, "/api/movements.csv", nil).Body.String()
	if !strings.Contains(movements, "cost_each_INR") {
		t.Fatal("a money column has to name its currency")
	}
}

// A cost with more decimal places than the currency has is refused rather than
// rounded, over the API as in the domain.
func TestPartCostRefusesWhatItCannotHold(t *testing.T) {
	srv, _ := newTestServer(t)
	seed(t, srv)
	rec := do(t, srv, http.MethodPut, "/api/part", map[string]any{"code": "VLV-9", "name": "Gas valve", "cost": "123.456"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "will not round it for you") {
		t.Fatalf("want a refusal that explains itself, got %d: %s", rec.Code, rec.Body.String())
	}
}

// The register survives a restart: it is reloaded from the file and the
// balances replay to the same numbers.
func TestRegisterSurvivesAReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "register.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>t</title>")}}
	srv := NewServer(store, ui)
	seed(t, srv)

	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reopening: %v", err)
	}
	srv2 := NewServer(reopened, ui)
	board := decode[struct {
		Rows []struct {
			Qty int `json:"qty"`
		} `json:"rows"`
	}](t, okJSON(t, srv2, http.MethodGet, "/api/board?location=VAN-01", nil))
	if len(board.Rows) != 1 || board.Rows[0].Qty != 4 {
		t.Fatalf("the register did not come back the same: %+v", board.Rows)
	}

	// And the next movement carries on from the last id rather than reusing it.
	okJSON(t, srv2, http.MethodPost, "/api/movement", map[string]any{
		"kind": "consumption", "part": "CAP-45", "qty": 1, "from": "VAN-01", "jobRef": "JOB-R",
	})
	movements := decode[struct {
		Rows []struct {
			ID string `json:"id"`
		} `json:"rows"`
	}](t, okJSON(t, srv2, http.MethodGet, "/api/movements", nil))
	seen := map[string]bool{}
	for _, row := range movements.Rows {
		if seen[row.ID] {
			t.Fatalf("movement id %s was reused after a reload", row.ID)
		}
		seen[row.ID] = true
	}
}

func TestStarterOnlyRunsOnAnEmptyRegister(t *testing.T) {
	srv, _ := newTestServer(t)
	okJSON(t, srv, http.MethodPost, "/api/starter", map[string]string{})
	if rec := do(t, srv, http.MethodPost, "/api/starter", map[string]string{}); rec.Code != http.StatusConflict {
		t.Fatalf("running the starter twice should be refused, got %d", rec.Code)
	}
}
