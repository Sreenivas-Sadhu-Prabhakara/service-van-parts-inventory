package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"github.com/sreenivas-sadhu-prabhakara/service-van-parts-inventory/internal/vanstock"
)

// maxBodyBytes caps every request body. The interface never sends anything
// large.
const maxBodyBytes = 1 << 20 // 1 MiB

// Server wires the local web interface and the JSON API over one Store.
// Everything is same-origin: the interface is served from the binary and talks
// to /api on the same loopback address. There is no other origin involved and
// no outbound request of any kind.
//
// Every selection the interface offers is re-read here against the register —
// a part code, a van, a movement kind — rather than trusted because a dropdown
// produced it. A form can send anything.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/board", s.handleBoard)
	s.mux.HandleFunc("GET /api/alerts", s.handleAlerts)
	s.mux.HandleFunc("GET /api/reconciliation", s.handleReconciliation)
	s.mux.HandleFunc("GET /api/movements", s.handleMovements)
	s.mux.HandleFunc("GET /api/jobs", s.handleJobs)
	s.mux.HandleFunc("GET /api/orders", s.handleOrders)
	s.mux.HandleFunc("GET /api/suggest", s.handleSuggest)
	s.mux.HandleFunc("GET /api/scan", s.handleScan)
	s.mux.HandleFunc("GET /api/label.svg", s.handleLabel)
	s.mux.HandleFunc("GET /api/stock.csv", s.handleStockCSV)
	s.mux.HandleFunc("GET /api/movements.csv", s.handleMovementsCSV)
	s.mux.HandleFunc("GET /api/order.csv", s.handleOrderCSV)
	s.mux.HandleFunc("GET /api/job.csv", s.handleJobCSV)

	s.mux.HandleFunc("PUT /api/part", s.handlePutPart)
	s.mux.HandleFunc("DELETE /api/part", s.handleDeletePart)
	s.mux.HandleFunc("PUT /api/location", s.handlePutLocation)
	s.mux.HandleFunc("DELETE /api/location", s.handleDeleteLocation)
	s.mux.HandleFunc("PUT /api/level", s.handlePutLevel)
	s.mux.HandleFunc("DELETE /api/level", s.handleDeleteLevel)
	s.mux.HandleFunc("POST /api/movement", s.handleRecordMovement)
	s.mux.HandleFunc("POST /api/order", s.handlePlaceOrder)
	s.mux.HandleFunc("POST /api/order/receive", s.handleReceive)
	s.mux.HandleFunc("POST /api/order/cancel", s.handleCancelOrder)
	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	s.mux.HandleFunc("POST /api/starter", s.handleStarter)
}

// ---------- reads ----------

type kindInfo struct {
	Kind  vanstock.MovementKind `json:"kind"`
	Label string                `json:"label"`
	From  bool                  `json:"from"`
	To    bool                  `json:"to"`
}

type stateResponse struct {
	Today     vanstock.Date           `json:"today"`
	DataFile  string                  `json:"dataFile"`
	Firm      vanstock.Firm           `json:"firm"`
	Symbol    string                  `json:"symbol"`
	MinorName string                  `json:"minorName"`
	Parts     []vanstock.Part         `json:"parts"`
	Locations []vanstock.Location     `json:"locations"`
	Levels    []vanstock.ReorderLevel `json:"levels"`
	Kinds     []kindInfo              `json:"kinds"`
	Summary   vanstock.BoardSummary   `json:"summary"`
	Counts    counts                  `json:"counts"`
}

type counts struct {
	Movements     int `json:"movements"`
	OpenOrders    int `json:"openOrders"`
	Jobs          int `json:"jobs"`
	Discrepancies int `json:"discrepancies"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{
		Today:     vanstock.Today(),
		DataFile:  s.store.Path(),
		Parts:     []vanstock.Part{},
		Locations: []vanstock.Location{},
		Levels:    []vanstock.ReorderLevel{},
		Kinds:     []kindInfo{},
	}
	for _, kind := range vanstock.AllKinds() {
		out.Kinds = append(out.Kinds, kindInfo{Kind: kind, Label: kind.Label(), From: kind.TakesOut(), To: kind.PutsIn()})
	}
	s.store.Read(func(register *vanstock.Register) {
		out.Firm = register.Firm
		out.Symbol = register.Firm.Currency.Symbol()
		out.MinorName = register.Firm.Currency.MinorName()
		out.Parts = append(out.Parts, register.Parts...)
		out.Locations = append(out.Locations, register.Locations...)
		out.Levels = append(out.Levels, register.Levels...)
		out.Summary = vanstock.Summarise(register.BoardAll())
		out.Counts = counts{
			Movements:     len(register.Movements),
			Jobs:          len(register.Jobs()),
			Discrepancies: len(register.Replay().Discrepancies),
		}
		for _, status := range register.Statuses() {
			if status.Open {
				out.Counts.OpenOrders++
			}
		}
	})
	writeJSON(w, http.StatusOK, out)
}

type boardResponse struct {
	Location string                `json:"location"`
	Rows     []vanstock.StockRow   `json:"rows"`
	Summary  vanstock.BoardSummary `json:"summary"`
}

func (s *Server) handleBoard(w http.ResponseWriter, r *http.Request) {
	location := strings.TrimSpace(r.URL.Query().Get("location"))
	out := boardResponse{Location: location, Rows: []vanstock.StockRow{}}
	var missing bool
	s.store.Read(func(register *vanstock.Register) {
		if location == "" {
			out.Rows = append(out.Rows, register.BoardAll()...)
			return
		}
		if _, ok := register.Location(location); !ok {
			missing = true
			return
		}
		out.Rows = append(out.Rows, register.Board(location)...)
	})
	if missing {
		writeError(w, http.StatusNotFound, fmt.Errorf("%s is not a van or store on this register", location))
		return
	}
	out.Summary = vanstock.Summarise(out.Rows)
	writeJSON(w, http.StatusOK, out)
}

type alertsResponse struct {
	Alerts  []vanstock.StockRow   `json:"alerts"`
	NoLevel []vanstock.StockRow   `json:"noLevel"`
	Summary vanstock.BoardSummary `json:"summary"`
}

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	out := alertsResponse{Alerts: []vanstock.StockRow{}, NoLevel: []vanstock.StockRow{}}
	s.store.Read(func(register *vanstock.Register) {
		out.Alerts = append(out.Alerts, register.Alerts()...)
		out.NoLevel = append(out.NoLevel, register.NoLevelRows()...)
		out.Summary = vanstock.Summarise(register.BoardAll())
	})
	writeJSON(w, http.StatusOK, out)
}

type reconciliationResponse struct {
	Discrepancies []vanstock.Discrepancy `json:"discrepancies"`
}

func (s *Server) handleReconciliation(w http.ResponseWriter, r *http.Request) {
	out := reconciliationResponse{Discrepancies: []vanstock.Discrepancy{}}
	s.store.Read(func(register *vanstock.Register) {
		out.Discrepancies = append(out.Discrepancies, register.Replay().Discrepancies...)
	})
	writeJSON(w, http.StatusOK, out)
}

type movementRow struct {
	vanstock.Movement
	PartName     string `json:"partName"`
	FromName     string `json:"fromName"`
	ToName       string `json:"toName"`
	Corrected    bool   `json:"corrected"`
	CorrectedBy  string `json:"correctedBy"`
	Describe     string `json:"describe"`
	Discrepancy  string `json:"discrepancy"`
	CostTotalRaw int64  `json:"costTotal"`
}

type movementsResponse struct {
	Rows  []movementRow `json:"rows"`
	Total int           `json:"total"`
}

func (s *Server) handleMovements(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 5000 {
			writeError(w, http.StatusBadRequest, fmt.Errorf("%q is not a number of entries to show", raw))
			return
		}
		limit = parsed
	}
	part := strings.TrimSpace(r.URL.Query().Get("part"))
	location := strings.TrimSpace(r.URL.Query().Get("location"))

	out := movementsResponse{Rows: []movementRow{}}
	s.store.Read(func(register *vanstock.Register) {
		ledger := register.Replay()
		correctedBy := map[string]string{}
		for _, m := range register.Movements {
			if m.Supersedes != "" {
				correctedBy[m.Supersedes] = m.ID
			}
		}
		discrepancyNote := map[string]string{}
		for _, d := range ledger.Discrepancies {
			discrepancyNote[d.MovementID] = d.Note
		}
		// Newest first: the register is append-only, so the last line is the
		// one somebody is looking for.
		for i := len(register.Movements) - 1; i >= 0; i-- {
			m := register.Movements[i]
			if part != "" && !strings.EqualFold(m.Part, part) {
				continue
			}
			if location != "" && !strings.EqualFold(m.From, location) && !strings.EqualFold(m.To, location) {
				continue
			}
			out.Total++
			if len(out.Rows) >= limit {
				continue
			}
			row := movementRow{
				Movement:     m,
				Corrected:    ledger.Superseded[m.ID],
				CorrectedBy:  correctedBy[m.ID],
				Describe:     m.Describe(),
				Discrepancy:  discrepancyNote[m.ID],
				CostTotalRaw: int64(m.CostEach.Times(m.Qty)),
			}
			if m.Part != "" {
				row.PartName = register.PartName(m.Part)
			}
			if m.From != "" {
				row.FromName = register.LocationName(m.From)
			}
			if m.To != "" {
				row.ToName = register.LocationName(m.To)
			}
			out.Rows = append(out.Rows, row)
		}
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	out := []vanstock.JobRow{}
	s.store.Read(func(register *vanstock.Register) { out = append(out, register.Jobs()...) })
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out})
}

func (s *Server) handleOrders(w http.ResponseWriter, r *http.Request) {
	out := []vanstock.OrderStatus{}
	s.store.Read(func(register *vanstock.Register) { out = append(out, register.Statuses()...) })
	writeJSON(w, http.StatusOK, map[string]any{"orders": out})
}

func (s *Server) handleSuggest(w http.ResponseWriter, r *http.Request) {
	location := strings.TrimSpace(r.URL.Query().Get("location"))
	if location == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("say which van to work out an order for"))
		return
	}
	var out vanstock.Suggestion
	var err error
	s.store.Read(func(register *vanstock.Register) { out, err = register.Suggest(location) })
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var out vanstock.ScanResult
	s.store.Read(func(register *vanstock.Register) {
		out = register.Scan(query.Get("code"), query.Get("location"))
	})
	// A miss is a 200 with found:false and a sentence saying so, not a 404:
	// the request was answered, and the answer is that this register has never
	// seen the code. The interface shows the sentence.
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLabel(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var svg string
	var err error
	s.store.Read(func(register *vanstock.Register) {
		var in vanstock.LabelInput
		in, err = register.LabelFor(query.Get("code"), query.Get("location"))
		if err != nil {
			return
		}
		svg, err = vanstock.LabelSVG(in)
	})
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	_, _ = io.WriteString(w, svg)
}

func (s *Server) handleStockCSV(w http.ResponseWriter, r *http.Request) {
	location := strings.TrimSpace(r.URL.Query().Get("location"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+vanstock.Filename("van-stock", location, "csv")+`"`)
	s.store.Read(func(register *vanstock.Register) {
		rows := register.BoardAll()
		if location != "" {
			rows = register.Board(location)
		}
		_ = vanstock.WriteStockCSV(w, register, rows)
	})
}

func (s *Server) handleMovementsCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="van-stock-movements.csv"`)
	s.store.Read(func(register *vanstock.Register) {
		_ = vanstock.WriteMovementsCSV(w, register)
	})
}

func (s *Server) handleOrderCSV(w http.ResponseWriter, r *http.Request) {
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	var status vanstock.OrderStatus
	found := false
	s.store.Read(func(register *vanstock.Register) {
		if order, ok := register.Order(ref); ok {
			status, found = register.Status(order), true
		}
	})
	if !found {
		writeError(w, http.StatusNotFound, fmt.Errorf("there is no order %s", ref))
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+vanstock.Filename("purchase-order", ref, "csv")+`"`)
	s.store.Read(func(register *vanstock.Register) { _ = vanstock.WriteOrderCSV(w, register, status) })
}

func (s *Server) handleJobCSV(w http.ResponseWriter, r *http.Request) {
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	var job vanstock.JobRow
	var err error
	s.store.Read(func(register *vanstock.Register) { job, err = register.Job(ref) })
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+vanstock.Filename("job-parts", ref, "csv")+`"`)
	s.store.Read(func(register *vanstock.Register) { _ = vanstock.WriteJobCSV(w, register, job) })
}

// ---------- writes ----------

// partRequest takes the cost as the operator typed it, in major units, and
// parses it here. The data model holds minor units; the form holds rupees and
// paise; the conversion happens in one place and refuses anything it cannot
// hold exactly.
type partRequest struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Unit     string `json:"unit"`
	Category string `json:"category"`
	Cost     string `json:"cost"`
	Supplier string `json:"supplier"`
	Notes    string `json:"notes"`
	Retired  bool   `json:"retired"`
}

func (s *Server) handlePutPart(w http.ResponseWriter, r *http.Request) {
	var in partRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	cost, err := vanstock.ParseMoney(in.Cost)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	part := vanstock.Part{
		Code: in.Code, Name: in.Name, Unit: in.Unit, Category: in.Category,
		Cost: cost, Supplier: in.Supplier, Notes: in.Notes, Retired: in.Retired,
	}
	var saved vanstock.Part
	if err := s.store.Write(func(register *vanstock.Register) error {
		var err error
		saved, err = register.PutPart(part)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeletePart(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if err := s.store.Write(func(register *vanstock.Register) error {
		return register.RemovePart(code)
	}); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": code})
}

func (s *Server) handlePutLocation(w http.ResponseWriter, r *http.Request) {
	var in vanstock.Location
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved vanstock.Location
	if err := s.store.Write(func(register *vanstock.Register) error {
		var err error
		saved, err = register.PutLocation(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteLocation(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if err := s.store.Write(func(register *vanstock.Register) error {
		return register.RemoveLocation(id)
	}); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": id})
}

func (s *Server) handlePutLevel(w http.ResponseWriter, r *http.Request) {
	var in vanstock.ReorderLevel
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved vanstock.ReorderLevel
	if err := s.store.Write(func(register *vanstock.Register) error {
		var err error
		saved, err = register.PutLevel(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteLevel(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if err := s.store.Write(func(register *vanstock.Register) error {
		return register.RemoveLevel(query.Get("part"), query.Get("location"))
	}); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"cleared": query.Get("part")})
}

// movementRequest is only the fields a person can supply. The id, the sequence
// number, the recorded-at timestamp and the unit cost are the tool's to set,
// and a receipt against a purchase order goes through /api/order/receive so
// that an order reference cannot be attached to a receipt by hand.
type movementRequest struct {
	Kind       string        `json:"kind"`
	Part       string        `json:"part"`
	Qty        int           `json:"qty"`
	From       string        `json:"from"`
	To         string        `json:"to"`
	JobRef     string        `json:"jobRef"`
	Reason     string        `json:"reason"`
	Supersedes string        `json:"supersedes"`
	OccurredOn vanstock.Date `json:"occurredOn"`
	By         string        `json:"by"`
}

func (s *Server) handleRecordMovement(w http.ResponseWriter, r *http.Request) {
	var in movementRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	move := vanstock.Movement{
		Kind: vanstock.MovementKind(in.Kind), Part: in.Part, Qty: in.Qty,
		From: in.From, To: in.To, JobRef: in.JobRef, Reason: in.Reason,
		Supersedes: in.Supersedes, OccurredOn: in.OccurredOn, By: in.By,
	}
	var saved vanstock.Movement
	if err := s.store.Write(func(register *vanstock.Register) error {
		var err error
		saved, err = register.Record(move)
		return err
	}); err != nil {
		// 422: the request was understood and refused because recording it
		// would put the register in a state the business cannot be in.
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type orderRequest struct {
	Supplier   string        `json:"supplier"`
	Contact    string        `json:"contact"`
	PlacedOn   vanstock.Date `json:"placedOn"`
	ExpectedOn vanstock.Date `json:"expectedOn"`
	Notes      string        `json:"notes"`
	Lines      []struct {
		Part string `json:"part"`
		Qty  int    `json:"qty"`
		Dest string `json:"dest"`
		Note string `json:"note"`
	} `json:"lines"`
}

func (s *Server) handlePlaceOrder(w http.ResponseWriter, r *http.Request) {
	var in orderRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	order := vanstock.PurchaseOrder{
		Supplier: in.Supplier, Contact: in.Contact, PlacedOn: in.PlacedOn,
		ExpectedOn: in.ExpectedOn, Notes: in.Notes,
	}
	for _, line := range in.Lines {
		order.Lines = append(order.Lines, vanstock.OrderLine{
			Part: line.Part, Qty: line.Qty, Dest: line.Dest, Note: line.Note,
		})
	}
	var saved vanstock.PurchaseOrder
	if err := s.store.Write(func(register *vanstock.Register) error {
		var err error
		saved, err = register.PlaceOrder(order)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type receiveRequest struct {
	Ref        string        `json:"ref"`
	Line       int           `json:"line"`
	Qty        int           `json:"qty"`
	OccurredOn vanstock.Date `json:"occurredOn"`
	By         string        `json:"by"`
}

func (s *Server) handleReceive(w http.ResponseWriter, r *http.Request) {
	var in receiveRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if in.Qty <= 0 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("say how many of the line actually arrived"))
		return
	}
	var saved vanstock.Movement
	if err := s.store.Write(func(register *vanstock.Register) error {
		var err error
		saved, err = register.ReceiveLine(in.Ref, in.Line, in.Qty, in.OccurredOn, in.By)
		return err
	}); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type cancelRequest struct {
	Ref    string `json:"ref"`
	Reason string `json:"reason"`
}

func (s *Server) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	var in cancelRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved vanstock.PurchaseOrder
	if err := s.store.Write(func(register *vanstock.Register) error {
		var err error
		saved, err = register.CancelOrder(in.Ref, in.Reason)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type settingsRequest struct {
	Name     string `json:"name"`
	Currency string `json:"currency"`
	Notes    string `json:"notes"`
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	currency, err := vanstock.ParseCurrency(in.Currency)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(register *vanstock.Register) error {
		register.Firm.Name = strings.TrimSpace(in.Name)
		register.Firm.Notes = strings.TrimSpace(in.Notes)
		register.Firm.Currency = currency
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

// handleStarter puts a store and two vans on an empty register, so the first
// screen is not a form with nothing to pick from. It adds no parts: a parts
// list invented by this tool would be a list of part numbers nobody stocks.
func (s *Server) handleStarter(w http.ResponseWriter, r *http.Request) {
	added := []vanstock.Location{}
	if err := s.store.Write(func(register *vanstock.Register) error {
		if len(register.Locations) > 0 {
			return fmt.Errorf("this register already has vans on it; add the next one yourself so nothing you have set up is disturbed")
		}
		for _, l := range []vanstock.Location{
			{ID: "STORE", Name: "Workshop store", Kind: vanstock.Warehouse},
			{ID: "VAN-01", Name: "Van 1", Kind: vanstock.Van},
			{ID: "VAN-02", Name: "Van 2", Kind: vanstock.Van},
		} {
			saved, err := register.PutLocation(l)
			if err != nil {
				return err
			}
			added = append(added, saved)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added})
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
