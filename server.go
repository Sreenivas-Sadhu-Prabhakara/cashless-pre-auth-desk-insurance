package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/cashless-pre-auth-desk-insurance/internal/claims"
)

// maxBodyBytes caps every request body. Nothing the interface sends is large.
const maxBodyBytes = 1 << 20

// Server wires the local web interface and the JSON API over one Store. The
// interface is served from the binary and talks to /api on the same loopback
// address; there is no outbound request of any kind.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	now   func() time.Time // the desk's clock; a test sets it
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: time.Now}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/case", s.handleCase)
	s.mux.HandleFunc("GET /api/desk", s.handleDesk)
	s.mux.HandleFunc("GET /api/aging", s.handleAging)
	s.mux.HandleFunc("GET /api/aging.csv", s.handleAgingCSV)
	s.mux.HandleFunc("POST /api/entry", s.handleEntry)
	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A local tool still sets the headers that stop a stray page in another
	// tab from reading patients' details.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	// A web page elsewhere can point a name of its own at 127.0.0.1 and read
	// the patient list through it. Only an IP address or localhost is answered.
	host := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host != "localhost" && net.ParseIP(host) == nil {
		writeError(w, http.StatusForbidden, errors.New("open the desk by its address, such as http://127.0.0.1:8080"))
		return
	}
	// Every change is JSON, so a form or a text/plain post from another site
	// cannot add an entry to the log, where it could never be deleted.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, errors.New("changes are sent as JSON"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

type caseSummary struct {
	ID       string `json:"id"`
	Patient  string `json:"patient"`
	Insurer  string `json:"insurer"`
	TPA      string `json:"tpa"`
	Admit    string `json:"admit"`
	Status   string `json:"status"`
	StatusOK bool   `json:"statusOk"`
}

type stateResponse struct {
	Now        string          `json:"now"` // IST, as a datetime-local value
	Today      string          `json:"today"`
	DataFile   string          `json:"dataFile"`
	Settings   claims.Settings `json:"settings"`
	Categories []string        `json:"categories"`
	Buckets    []string        `json:"buckets"`
	Cases      []caseSummary   `json:"cases"`
	Defaults   map[string]int  `json:"defaults"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	now := s.now().In(claims.IST)
	out := stateResponse{
		Now: now.Format("2006-01-02T15:04"), Today: now.Format("2006-01-02"), DataFile: s.store.Path(),
		Categories: claims.DeductionCategories, Cases: []caseSummary{},
		Defaults: map[string]int{"preauthMinutes": claims.DefaultPreauthMinutes, "dischargeMinutes": claims.DefaultDischargeMinutes},
	}
	for _, b := range claims.Buckets {
		out.Buckets = append(out.Buckets, b.Label)
	}
	s.store.Read(func(l *claims.Ledger) {
		out.Settings = l.Settings
		for _, id := range l.CaseIDs() {
			c, _ := l.Case(id, now)
			out.Cases = append(out.Cases, caseSummary{ID: id, Patient: c.Header.Patient, Insurer: c.Header.Insurer, TPA: c.Header.TPA,
				Admit: c.Header.Admit, Status: c.Status, StatusOK: c.StatusOK})
		}
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCase(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	var c claims.Case
	var ok bool
	s.store.Read(func(l *claims.Ledger) { c, ok = l.Case(id, s.now()) })
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Errorf("there is no case %q", id))
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleDesk(w http.ResponseWriter, r *http.Request) {
	var items []claims.DeskItem
	s.store.Read(func(l *claims.Ledger) { items = l.Desk(s.now()) })
	writeJSON(w, http.StatusOK, map[string]any{"now": claims.FormatMoment(s.now()), "items": items})
}

func (s *Server) aging(r *http.Request) (claims.Aging, error) {
	q := r.URL.Query()
	now := s.now()
	asOf := now
	if raw := strings.TrimSpace(q.Get("asOf")); raw != "" {
		d, err := claims.ParseDay(raw)
		if err != nil {
			return claims.Aging{}, err
		}
		asOf = d
	}
	by := q.Get("by")
	if by == "" {
		by = "insurer"
	}
	var a claims.Aging
	var err error
	s.store.Read(func(l *claims.Ledger) { a, err = l.Aging(by, asOf, now) })
	return a, err
}

func (s *Server) handleAging(w http.ResponseWriter, r *http.Request) {
	a, err := s.aging(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) handleAgingCSV(w http.ResponseWriter, r *http.Request) {
	a, err := s.aging(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// The file name carries the date and grouping only, never a patient or payer.
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="receivables-by-%s-%s.csv"`, a.By, a.AsOf))
	_ = claims.WriteAgingCSV(w, a)
}

func (s *Server) handleEntry(w http.ResponseWriter, r *http.Request) {
	var in claims.Input
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved claims.Entry
	if err := s.store.Write(func(l *claims.Ledger) error {
		var err error
		saved, err = l.Append(in, s.now())
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in claims.SettingsInput
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var notes []string
	if err := s.store.Write(func(l *claims.Ledger) error {
		var err error
		notes, err = l.SetSettings(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if notes == nil {
		notes = []string{}
	}
	var saved claims.Settings
	s.store.Read(func(l *claims.Ledger) { saved = l.Settings })
	writeJSON(w, http.StatusOK, map[string]any{"settings": saved, "notes": notes})
}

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
