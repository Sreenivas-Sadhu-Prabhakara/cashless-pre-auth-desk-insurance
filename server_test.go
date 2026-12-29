package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/cashless-pre-auth-desk-insurance/internal/claims"
)

func testServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "desk.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(store, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}})
	s.now = func() time.Time { return time.Date(2026, 12, 29, 12, 0, 0, 0, claims.IST) }
	return s, path
}

func call(t *testing.T, s *Server, method, url, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, url, strings.NewReader(body))
	req.Host = "127.0.0.1:20696" // as the browser sends it; the server refuses any other name
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	out := map[string]any{}
	if strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
	}
	return rec, out
}

func TestEntryRoundTripAndRestart(t *testing.T) {
	s, path := testServer(t)
	rec, out := call(t, s, "POST", "/api/entry", `{"kind":"open","header":{"patient":"IP-9","insurer":"Acme","admit":"2026-12-20"}}`)
	if rec.Code != 200 || out["case"] != "C-0001" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	rec, out = call(t, s, "POST", "/api/entry", `{"case":"C-0001","kind":"bill","amount":"1,00,00"}`)
	if rec.Code != 400 || !strings.Contains(out["error"].(string), "1,00,00") {
		t.Fatalf("a misplaced comma must be refused, naming what was typed: %d %v", rec.Code, out)
	}
	if rec, _ = call(t, s, "POST", "/api/entry", `{"case":"C-0001","kind":"bill","amount":"21,350.00","occurredAt":"2026-12-22T12:00"}`); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	// Restart: a fresh store on the same file sees the same case.
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s2 := NewServer(store, fstest.MapFS{})
	s2.now = s.now
	_, c := call(t, s2, "GET", "/api/case?id=C-0001", "")
	recon := c["recon"].(map[string]any)
	if recon["billedPaise"].(float64) != 2135000 {
		t.Fatalf("after restart: %v", recon)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("the data file holds patient details and is %v", info.Mode().Perm())
	}
}

func TestUnknownFieldsAreRefused(t *testing.T) {
	s, _ := testServer(t)
	rec, _ := call(t, s, "POST", "/api/entry", `{"kind":"open","edit":true,"header":{"patient":"a","insurer":"b","admit":"2026-12-20"}}`)
	if rec.Code != 400 {
		t.Fatalf("an unknown field was accepted: %d", rec.Code)
	}
	rec, _ = call(t, s, "POST", "/api/entry", `{"case":"C-0001","kind":"edit"}`)
	if rec.Code != 400 {
		t.Fatalf("an unknown kind was accepted: %d", rec.Code)
	}
}

func TestNoEditOrDeleteRoute(t *testing.T) {
	s, _ := testServer(t)
	for _, m := range []string{"PUT", "DELETE", "PATCH"} {
		if rec, _ := call(t, s, m, "/api/entry", `{}`); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s /api/entry answered %d", m, rec.Code)
		}
	}
}

func TestAgingCSVFileNameCarriesNoIdentifiers(t *testing.T) {
	s, _ := testServer(t)
	call(t, s, "POST", "/api/entry", `{"kind":"open","header":{"patient":"Asha Rao","insurer":"Acme","admit":"2026-12-20"}}`)
	call(t, s, "POST", "/api/entry", `{"case":"C-0001","kind":"bill","amount":"1000"}`)
	call(t, s, "POST", "/api/entry", `{"case":"C-0001","kind":"submit"}`)
	rec, _ := call(t, s, "GET", "/api/aging.csv?by=tpa&asOf=2026-12-29", "")
	cd := rec.Header().Get("Content-Disposition")
	if cd != `attachment; filename="receivables-by-tpa-2026-12-29.csv"` || strings.Contains(cd, "Asha") || strings.Contains(cd, "Acme") {
		t.Fatalf("file name %q", cd)
	}
	if !strings.Contains(rec.Body.String(), "Asha Rao") {
		t.Fatal("the row itself should carry the patient reference")
	}
	if rec, _ := call(t, s, "GET", "/api/aging?by=doctor", ""); rec.Code != 400 {
		t.Fatal("an unknown grouping was accepted")
	}
}

func TestSettingsReturnNotesAndValidate(t *testing.T) {
	s, _ := testServer(t)
	rec, out := call(t, s, "PUT", "/api/settings", `{"preauthMinutes":60,"preauthConfirmed":true,"dischargeMinutes":180,"replyDays":15,"preauthDocs":["A"],"finalDocs":["B"],"packages":[{"network":"PPN","code":"X1","name":"x","rate":"80,50"}]}`)
	if rec.Code != 400 || !strings.Contains(out["error"].(string), "80,50") {
		t.Fatalf("a decimal comma in a package rate must be refused: %d %v", rec.Code, out)
	}
	rec, out = call(t, s, "PUT", "/api/settings", `{"preauthMinutes":60,"preauthConfirmed":true,"dischargeMinutes":180,"replyDays":15,"preauthDocs":["A"],"finalDocs":["B"],"packages":[]}`)
	if rec.Code != 200 || out["settings"].(map[string]any)["preauthConfirmed"] != true {
		t.Fatalf("%d %v", rec.Code, out)
	}
}

func TestDamagedDataFileIsRefused(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"empty":   "",
		"cut off": `{"settings":{},"entries":[{"seq":1,"case":"C-0001","kind":"open","header":{}}`,
		"gap":     `{"settings":{},"entries":[{"seq":2,"case":"C-0001","kind":"open","header":{}}]}`,
		// JSON that is not this desk's ledger used to open as an empty desk, and the next save overwrote it.
		"not ours": `{"version":1,"cases":[{"id":"C-0001"}]}`,
		"null":     `null`,
	} {
		path := filepath.Join(dir, strings.ReplaceAll(name, " ", "")+".json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil {
			t.Errorf("%s data file opened", name)
		}
		if raw, _ := os.ReadFile(path); string(raw) != content {
			t.Errorf("%s data file was changed", name)
		}
	}
}

func TestAnotherSiteCannotWriteOrRead(t *testing.T) {
	s, _ := testServer(t)
	open := `{"kind":"open","header":{"patient":"FORGED","insurer":"Acme","admit":"2026-12-20"}}`
	// A form or fetch from another site can send text/plain without asking first.
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", "multipart/form-data", ""} {
		req := httptest.NewRequest("POST", "/api/entry", strings.NewReader(open))
		req.Host = "127.0.0.1:20696"
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("a %q post answered %d", ct, rec.Code)
		}
	}
	if _, out := call(t, s, "GET", "/api/state", ""); len(out["cases"].([]any)) != 0 {
		t.Fatal("a cross-site post added a case")
	}
	// DNS rebinding: a page's own name pointed at 127.0.0.1.
	for host, want := range map[string]int{"evil.example:20696": 403, "localhost:20696": 200, "127.0.0.1:20696": 200, "[::1]:20696": 200} {
		req := httptest.NewRequest("GET", "/api/state", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Host %s answered %d, want %d", host, rec.Code, want)
		}
	}
}

func TestFailedSaveChangesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := OpenStore(filepath.Join(dir, "desk.json"))
	if err != nil {
		t.Fatal(err)
	}
	add := func() error {
		return s.Write(func(l *claims.Ledger) error {
			_, err := l.Append(claims.Input{Kind: claims.KindOpen, Header: &claims.HeaderInput{Patient: "a", Insurer: "b", Admit: "2026-12-01"}}, time.Now())
			return err
		})
	}
	if err := add(); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(dir)
	os.WriteFile(dir, nil, 0o600) // the folder is now a file, so every save fails
	if err := add(); err == nil {
		t.Fatal("the save should have failed")
	}
	n := 0
	s.Read(func(l *claims.Ledger) { n = len(l.Entries) })
	if n != 1 {
		t.Fatalf("a failed save left %d entries in memory", n)
	}
}
