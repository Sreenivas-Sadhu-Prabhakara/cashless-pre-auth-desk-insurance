package claims

import (
	"fmt"
	"slices"
	"sort"
	"time"
)

// Case is everything the desk knows about one cashless case, worked out by
// replaying its standing entries. It is never stored.
type Case struct {
	ID       string      `json:"id"`
	Header   Header      `json:"header"`
	Status   string      `json:"status"`
	StatusOK bool        `json:"statusOk"` // true only for a case settled with nothing left to explain
	Timers   []Timer     `json:"timers"`
	Preauth  DocSet      `json:"preauthDocs"`
	Final    DocSet      `json:"finalDocs"`
	Recon    Recon       `json:"recon"`
	Issues   []Issue     `json:"issues"`
	Billed   *time.Time  `json:"billedAt"`
	Submit   *time.Time  `json:"submittedAt"`
	Timeline []EntryView `json:"timeline"`
}

// EntryView is an entry with what has happened to it since.
type EntryView struct {
	Entry
	SupersededBy int `json:"supersededBy,omitempty"`
}

// Timer is one authorisation request and how long the answer took.
type Timer struct {
	RequestSeq     int        `json:"requestSeq"`
	Stage          Stage      `json:"stage"`
	RequestedAt    time.Time  `json:"requestedAt"`
	LimitMinutes   int        `json:"limitMinutes"` // 0: this tool holds no limit for the stage
	LimitConfirmed bool       `json:"limitConfirmed"`
	DecidedAt      *time.Time `json:"decidedAt"`
	DecisionSeq    int        `json:"decisionSeq,omitempty"`
	Outcome        string     `json:"outcome,omitempty"`
	Minutes        int        `json:"minutes"` // elapsed, rounded up; to now while still pending
	State          string     `json:"state"`   // within · late · pending · overdue · untimed · unanswered
	Text           string     `json:"text"`
	QueriesBetween []int      `json:"queriesBetween"` // query decisions raised while the request waited
}

// DocSet is the state of one document list of a case.
type DocSet struct {
	Items   []DocItem `json:"items"`
	Missing int       `json:"missing"`
	NoList  bool      `json:"noList"` // the case was opened with an empty list: nothing can be "complete"
}

// DocItem is one document and whether it is in the file.
type DocItem struct {
	Item    string `json:"item"`
	Present bool   `json:"present"`
	Seq     int    `json:"seq,omitempty"` // the entry that last marked it
}

// Recon is the billed vs approved vs received reconciliation.
type Recon struct {
	Billed      Paise `json:"billedPaise"`
	HasBill     bool  `json:"hasBill"`
	Approved    Paise `json:"approvedPaise"`
	HasApproval bool  `json:"hasApproval"`
	ApprovalSeq int   `json:"approvalSeq,omitempty"`
	Denied      bool  `json:"denied"` // the latest final-stage decision is a denial
	Deducted    Paise `json:"deductedPaise"`
	ByCategory  []Sum `json:"byCategory"`
	Received    Paise `json:"receivedPaise"`
	TDS         Paise `json:"tdsPaise"`
	// Unexplained is billed − approved − deductions with a reason. Anything
	// other than nought is money cut with no reason on file, or a typing error.
	Unexplained  Paise    `json:"unexplainedPaise"`
	Outstanding  Paise    `json:"outstandingPaise"` // basis − received − TDS
	Basis        string   `json:"basis"`            // "approved", "billed" or "" when there is no bill
	PackageRate  Paise    `json:"packageRatePaise"`
	BelowPackage Paise    `json:"belowPackagePaise"` // approved below the package rate the case was opened at
	Warnings     []string `json:"warnings"`
}

// Sum is a total under a heading.
type Sum struct {
	Name   string `json:"name"`
	Amount Paise  `json:"amountPaise"`
}

// Issue is a query, deduction or denial and the clock on answering it.
type Issue struct {
	Seq       int        `json:"seq"`
	Kind      string     `json:"kind"` // query · deduction · denial
	Stage     Stage      `json:"stage,omitempty"`
	RaisedAt  time.Time  `json:"raisedAt"`
	Text      string     `json:"text"`
	Amount    Paise      `json:"amountPaise"`
	Due       *time.Time `json:"due"` // nil when no days were set when it was recorded
	ReplyDays int        `json:"replyDays"`
	RepliedAt *time.Time `json:"repliedAt"`
	ReplySeq  int        `json:"replySeq,omitempty"`
	State     string     `json:"state"` // answered · answered-late · open · overdue · no-deadline
	DaysLeft  int        `json:"daysLeft"`
}

// final-stage decisions are the ones that set the amount the insurer will pay.
func finalStage(s Stage) bool { return s == StageDischarge || s == StageClaim }

// byOccurred orders entries by when they happened, then by log order.
func byOccurred(es []Entry) {
	sort.SliceStable(es, func(i, j int) bool {
		if !es[i].OccurredAt.Equal(es[j].OccurredAt) {
			return es[i].OccurredAt.Before(es[j].OccurredAt)
		}
		return es[i].Seq < es[j].Seq
	})
}

// Case replays one case as of now. ok is false if there is no such case.
func (l *Ledger) Case(id string, now time.Time) (Case, bool) { return l.caseUpTo(id, now, time.Time{}) }

// caseUpTo replays only what had happened before cutoff, when cutoff is set,
// so a report as of a past date is not changed by payments made since.
func (l *Ledger) caseUpTo(id string, now, cutoff time.Time) (Case, bool) {
	h := l.header(id)
	if h == nil {
		return Case{}, false
	}
	now = now.In(IST)
	c := Case{ID: id, Header: *h, Timers: []Timer{}, Issues: []Issue{}, Timeline: []EntryView{}}

	gone := l.SupersededBy()
	for _, e := range l.Entries {
		if e.Case == id {
			c.Timeline = append(c.Timeline, EntryView{Entry: e, SupersededBy: gone[e.Seq]})
		}
	}

	standing := l.Effective(id)
	if !cutoff.IsZero() {
		standing = slices.DeleteFunc(standing, func(e Entry) bool { return e.Kind != KindOpen && !e.OccurredAt.Before(cutoff) })
	}
	byOccurred(standing)

	c.Timers = timers(standing, now)
	c.Preauth = docSet(h.PreauthDocs, SetPreauth, standing)
	c.Final = docSet(h.FinalDocs, SetFinal, standing)
	c.Recon = reconcile(h, standing)
	c.Issues = issues(standing, now)
	for _, e := range standing {
		t := e.OccurredAt
		switch e.Kind {
		case KindBill:
			c.Billed = &t
		case KindSubmit:
			c.Submit = &t
		}
	}
	c.Status, c.StatusOK = status(c)
	return c, true
}

func timers(standing []Entry, now time.Time) []Timer {
	out := []Timer{}
	for i, req := range standing {
		if req.Kind != KindRequest {
			continue
		}
		t := Timer{RequestSeq: req.Seq, Stage: req.Stage, RequestedAt: req.OccurredAt,
			LimitMinutes: req.LimitMinutes, LimitConfirmed: req.LimitConfirmed, QueriesBetween: []int{}}
		superseded := false
		for _, later := range standing[i+1:] {
			if later.Kind == KindRequest && later.Stage == req.Stage {
				superseded = true // a fresh request on the same stage: this one's answer, if any, came before it
				break
			}
			if later.Kind != KindDecision || later.Stage != req.Stage {
				continue
			}
			if later.Outcome == OutcomeQuery {
				t.QueriesBetween = append(t.QueriesBetween, later.Seq)
				continue
			}
			d := later.OccurredAt
			t.DecidedAt, t.DecisionSeq, t.Outcome = &d, later.Seq, later.Outcome
			break
		}
		end := now
		if t.DecidedAt != nil {
			end = *t.DecidedAt
		}
		elapsed := end.Sub(req.OccurredAt)
		t.Minutes = CeilMinutes(elapsed)
		limit := time.Duration(t.LimitMinutes) * time.Minute
		switch {
		case t.DecidedAt == nil && superseded:
			t.State = "unanswered"
			t.Text = "No approval or denial was recorded before the next request; nothing can be said about this one's clock."
		case t.LimitMinutes == 0 && t.DecidedAt != nil:
			t.State = "untimed"
			t.Text = fmt.Sprintf("Answered after %s. This tool holds no time limit for an %s request.", minutes(t.Minutes), t.Stage)
		case t.LimitMinutes == 0:
			t.State = "untimed"
			t.Text = fmt.Sprintf("Waiting %s so far. This tool holds no time limit for an %s request.", minutes(t.Minutes), t.Stage)
		case t.DecidedAt != nil && elapsed <= limit:
			t.State = "within"
			t.Text = fmt.Sprintf("%s after %s, within the %s limit.", t.Outcome, minutes(t.Minutes), minutes(t.LimitMinutes))
		case t.DecidedAt != nil:
			t.State = "late"
			t.Text = fmt.Sprintf("%s after %s: %s past the %s limit.", t.Outcome, minutes(t.Minutes), minutes(CeilMinutes(elapsed-limit)), minutes(t.LimitMinutes))
		case elapsed > limit:
			t.State = "overdue"
			t.Text = fmt.Sprintf("No decision recorded after %s: %s past the %s limit.", minutes(t.Minutes), minutes(CeilMinutes(elapsed-limit)), minutes(t.LimitMinutes))
		default:
			t.State = "pending"
			t.Text = fmt.Sprintf("No decision recorded yet: %s gone, %s left of the %s limit.", minutes(t.Minutes), minutes(int((limit-elapsed)/time.Minute)), minutes(t.LimitMinutes))
		}
		if len(t.QueriesBetween) > 0 && t.LimitMinutes > 0 {
			t.Text += " A query was raised while it waited; this tool does not stop the clock for a query."
		}
		if t.LimitMinutes > 0 && !t.LimitConfirmed {
			t.Text += " The limit had not been confirmed by the desk when the request was recorded."
		}
		out = append(out, t)
	}
	return out
}

func minutes(m int) string {
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %02d min", m/60, m%60)
}

func docSet(list []string, set string, standing []Entry) DocSet {
	ds := DocSet{Items: []DocItem{}, NoList: len(list) == 0}
	latest := map[string]Entry{}
	// Log order, not event order: the last thing the desk said about a document stands.
	sorted := append([]Entry(nil), standing...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Seq < sorted[j].Seq })
	for _, e := range sorted {
		if e.Kind == KindDoc && e.Set == set {
			latest[e.Item] = e
		}
	}
	for _, item := range list {
		e, ok := latest[item]
		di := DocItem{Item: item, Present: ok && e.Present}
		if ok {
			di.Seq = e.Seq
		}
		if !di.Present {
			ds.Missing++
		}
		ds.Items = append(ds.Items, di)
	}
	return ds
}

func reconcile(h *Header, standing []Entry) Recon {
	r := Recon{ByCategory: []Sum{}, Warnings: []string{}, PackageRate: h.PackageRate}
	cats := map[string]Paise{}
	bills := 0
	for _, e := range standing { // event order: the latest bill and the latest final decision stand
		switch e.Kind {
		case KindBill:
			r.Billed, r.HasBill = e.Amount, true
			bills++
		case KindDecision:
			if !finalStage(e.Stage) {
				continue
			}
			switch e.Outcome {
			case OutcomeApproved:
				r.Approved, r.HasApproval, r.ApprovalSeq, r.Denied = e.Amount, true, e.Seq, false
			case OutcomeDenied:
				r.Denied = true
			}
		case KindDeduction:
			r.Deducted += e.Amount
			cats[e.Category] += e.Amount
		case KindPayment:
			r.Received += e.Amount
			r.TDS += e.TDS
		}
	}
	for _, name := range DeductionCategories {
		if cats[name] != 0 {
			r.ByCategory = append(r.ByCategory, Sum{Name: name, Amount: cats[name]})
		}
	}
	if bills > 1 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d final bills are recorded and the latest is used. If one replaces another, correct the old one instead so the file shows which stands.", bills))
	}
	switch {
	case !r.HasBill:
		if r.Received+r.TDS > 0 {
			r.Warnings = append(r.Warnings, "Money is recorded as received but no final bill is: nothing can be reconciled until the bill is entered.")
		}
		return r
	case r.HasApproval && !r.Denied:
		r.Basis = "approved"
		r.Outstanding = r.Approved - r.Received - r.TDS
		r.Unexplained = r.Billed - r.Approved - r.Deducted
		if r.Approved > r.Billed {
			r.Warnings = append(r.Warnings, fmt.Sprintf("The approved amount %s is more than the final bill %s. Check both figures.", r.Approved.Rupees(), r.Billed.Rupees()))
		}
		if r.Unexplained > 0 {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s of the gap between billed and approved has no deduction reason recorded. Get the reason from the settlement letter, or contest it.", r.Unexplained.Rupees()))
		}
		if r.Unexplained < 0 {
			r.Warnings = append(r.Warnings, fmt.Sprintf("The deductions recorded add up to %s more than the gap between billed and approved. One of them is probably entered twice or wrongly.", (-r.Unexplained).Rupees()))
		}
		if h.PackageRate > 0 && r.Approved < h.PackageRate {
			r.BelowPackage = h.PackageRate - r.Approved
			r.Warnings = append(r.Warnings, fmt.Sprintf("Approved %s below the package rate of %s the case was opened at (%s).", r.BelowPackage.Rupees(), h.PackageRate.Rupees(), h.PackageCode))
		}
	default:
		r.Basis = "billed"
		r.Outstanding = r.Billed - r.Received - r.TDS
		if r.Denied {
			r.Warnings = append(r.Warnings, "The latest final decision is a denial. The amount is shown against the bill, not as owed by the insurer.")
		} else {
			r.Warnings = append(r.Warnings, "No final approved amount is recorded, so the amount is shown against the bill, not an approval.")
		}
	}
	if r.Outstanding < 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%s more has been received (with TDS) than the %s amount. Check for a payment entered twice.", (-r.Outstanding).Rupees(), r.Basis))
	}
	return r
}

func issues(standing []Entry, now time.Time) []Issue {
	replies := map[int]Entry{}
	for _, e := range standing { // event order: the first reply answers it
		if e.Kind == KindReply {
			if _, done := replies[e.Target]; !done {
				replies[e.Target] = e
			}
		}
	}
	out := []Issue{}
	for _, e := range standing {
		if !isIssue(e) {
			continue
		}
		is := Issue{Seq: e.Seq, Stage: e.Stage, RaisedAt: e.OccurredAt, Text: e.Note, Amount: e.Amount, ReplyDays: e.ReplyDays}
		switch {
		case e.Kind == KindDeduction:
			is.Kind = "deduction"
			is.Text = e.Category
			if e.Note != "" {
				is.Text += ": " + e.Note
			}
		case e.Outcome == OutcomeDenied:
			is.Kind = "denial"
		default:
			is.Kind = "query"
		}
		if e.ReplyDays > 0 {
			d := DayOf(e.OccurredAt).AddDate(0, 0, e.ReplyDays)
			is.Due = &d
		}
		if r, ok := replies[e.Seq]; ok {
			t := r.OccurredAt
			is.RepliedAt, is.ReplySeq = &t, r.Seq
			is.State = "answered"
			if is.Due != nil && DayOf(t).After(*is.Due) {
				is.State = "answered-late"
			}
		} else if is.Due == nil {
			is.State = "no-deadline"
		} else {
			is.DaysLeft = DaysBetween(now, *is.Due)
			is.State = "open"
			if is.DaysLeft < 0 {
				is.State = "overdue"
			}
		}
		out = append(out, is)
	}
	return out
}

// status is the one-line answer to "where is this case", and whether it is
// truly finished. A case is only settled when the approved amount is fully
// received, every rupee cut has a reason, and no query or deduction is
// waiting on the hospital.
func status(c Case) (string, bool) {
	r := c.Recon
	open := 0
	for _, is := range c.Issues {
		if is.State == "open" || is.State == "overdue" || is.State == "no-deadline" {
			open++
		}
	}
	switch {
	case !r.HasBill:
		return "In treatment or awaiting the final bill", false
	case c.Submit == nil:
		return "Billed, claim not yet submitted", false
	case r.Denied:
		return "Denied", false
	case !r.HasApproval:
		return "Submitted, awaiting the approved amount", false
	case r.Outstanding > 0:
		return "Approved, awaiting payment", false
	case r.Outstanding < 0:
		return "Received more than approved: check", false
	case r.Unexplained != 0:
		return "Paid, but part of the deduction has no reason", false
	case open > 0:
		return "Paid, with a query or deduction still unanswered", false
	default:
		return "Settled", true
	}
}
