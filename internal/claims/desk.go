package claims

import (
	"encoding/csv"
	"io"
	"sort"
	"strconv"
	"time"
)

// DeskItem is one thing waiting on someone, across every case.
type DeskItem struct {
	Case    string `json:"case"`
	Patient string `json:"patient"`
	Payer   string `json:"payer"`
	What    string `json:"what"`  // timer · issue · documents
	State   string `json:"state"` // overdue · pending · no-deadline · open · missing
	Text    string `json:"text"`
	Rank    int    `json:"-"`
}

// Desk lists what needs doing now, worst first: authorisation clocks past
// their limit, answers past their deadline, then the rest.
func (l *Ledger) Desk(now time.Time) []DeskItem {
	out := []DeskItem{}
	for _, id := range l.CaseIDs() {
		c, _ := l.Case(id, now)
		if c.StatusOK {
			continue
		}
		payer := c.Header.Insurer
		if c.Header.TPA != "" {
			payer += " via " + c.Header.TPA
		}
		add := func(what, state, text string, rank int) {
			out = append(out, DeskItem{Case: id, Patient: c.Header.Patient, Payer: payer, What: what, State: state, Text: text, Rank: rank})
		}
		for _, t := range c.Timers {
			switch t.State {
			case "overdue":
				add("timer", "overdue", string(t.Stage)+" request: "+t.Text, 0)
			case "pending":
				add("timer", "pending", string(t.Stage)+" request: "+t.Text, 2)
			case "untimed":
				if t.DecidedAt == nil {
					add("timer", "pending", string(t.Stage)+" request: "+t.Text, 2)
				}
			}
		}
		for _, is := range c.Issues {
			text := is.Kind + " (entry " + strconv.Itoa(is.Seq) + "): " + is.Text
			switch is.State {
			case "overdue":
				add("issue", "overdue", text+" — reply was due "+is.Due.Format("2006-01-02"), 1)
			case "open":
				add("issue", "open", text+" — reply due "+is.Due.Format("2006-01-02")+", "+strconv.Itoa(is.DaysLeft)+" days left", 3)
			case "no-deadline":
				add("issue", "no-deadline", text+" — no reply deadline: the days to answer were not set when it was recorded", 3)
			}
		}
		for _, ds := range []struct {
			name string
			set  DocSet
			need bool
		}{{"pre-authorisation", c.Preauth, true}, {"final bill", c.Final, c.Recon.HasBill && c.Submit == nil}} {
			if !ds.need {
				continue
			}
			if ds.set.NoList {
				add("documents", "missing", "The "+ds.name+" document list was empty when this case was opened: nothing to check it against.", 4)
			} else if ds.set.Missing > 0 {
				add("documents", "missing", strconv.Itoa(ds.set.Missing)+" of "+strconv.Itoa(len(ds.set.Items))+" "+ds.name+" documents not marked present.", 4)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Rank < out[j].Rank })
	return out
}

// WriteAgingCSV writes the receivables view as one row per claim, amounts in
// rupees with two decimals and no grouping so a spreadsheet reads them as numbers.
func WriteAgingCSV(w io.Writer, a Aging) error {
	cw := csv.NewWriter(w)
	head := []string{"payer", "case", "patient_ref", "claim_no", "status", "submitted", "days", "bucket", "basis",
		"billed_inr", "approved_inr", "deducted_with_reason_inr", "unexplained_inr", "received_inr", "tds_inr", "outstanding_inr", "open_issues"}
	if err := cw.Write(head); err != nil {
		return err
	}
	plain := func(p Paise) string {
		s := strconv.FormatInt(int64(p)/100, 10)
		r := int64(p) % 100
		if r < 0 {
			r = -r
			if p > -100 {
				s = "-" + s
			}
		}
		return s + "." + strconv.FormatInt(r/10, 10) + strconv.FormatInt(r%10, 10)
	}
	row := func(r AgingRow) []string {
		return []string{safeCell(r.Payer), r.Case, safeCell(r.Patient), safeCell(r.ClaimNo), r.Status, r.Submitted, strconv.Itoa(r.Days), r.Bucket, r.Basis,
			plain(r.Billed), plain(r.Approved), plain(r.Deducted), plain(r.Unexplained), plain(r.Received), plain(r.TDS), plain(r.Outstanding), strconv.Itoa(r.OpenIssues)}
	}
	for _, g := range a.Groups {
		for _, r := range g.Rows {
			if err := cw.Write(row(r)); err != nil {
				return err
			}
		}
	}
	for _, r := range a.Unsubmitted {
		r.Status = "NOT SUBMITTED: " + r.Status
		if err := cw.Write(row(r)); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// safeCell stops a typed value being run as a spreadsheet formula.
func safeCell(s string) string {
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '-' || s[0] == '@') {
		return "'" + s
	}
	return s
}
