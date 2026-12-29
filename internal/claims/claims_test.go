package claims

import (
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, IST)

func at(minutes int) time.Time { return t0.Add(time.Duration(minutes) * time.Minute) }

func stamp(m int) string { return at(m).Format("2006-01-02T15:04:05") }

func mustAppend(t *testing.T, l *Ledger, in Input, now time.Time) Entry {
	t.Helper()
	e, err := l.Append(in, now)
	if err != nil {
		t.Fatalf("append %+v: %v", in, err)
	}
	return e
}

func openCase(t *testing.T, l *Ledger, insurer, tpa string) string {
	t.Helper()
	e := mustAppend(t, l, Input{Kind: KindOpen, OccurredAt: stamp(0), Header: &HeaderInput{Patient: "IP-1", Insurer: insurer, TPA: tpa, Admit: "2026-12-01"}}, at(0))
	return e.Case
}

func caseAt(t *testing.T, l *Ledger, id string, now time.Time) Case {
	t.Helper()
	c, ok := l.Case(id, now)
	if !ok {
		t.Fatalf("no case %s", id)
	}
	return c
}

// ---------- risk: a false "within time" on the authorisation clock ----------

func TestTimerBoundaryExactlyAtLimitIsWithin(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	mustAppend(t, l, Input{Case: id, Kind: KindRequest, Stage: StageInitial, OccurredAt: stamp(0)}, at(0))
	mustAppend(t, l, Input{Case: id, Kind: KindDecision, Stage: StageInitial, Outcome: OutcomeApproved, Amount: "50000", OccurredAt: stamp(60)}, at(60))
	tm := caseAt(t, l, id, at(500)).Timers[0]
	if tm.State != "within" || tm.Minutes != 60 {
		t.Fatalf("60 minutes against a 60 minute limit: got %s %d", tm.State, tm.Minutes)
	}
}

func TestTimerOneSecondOverIsLateAndReadsAsSixtyOne(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	mustAppend(t, l, Input{Case: id, Kind: KindRequest, Stage: StageInitial, OccurredAt: stamp(0)}, at(0))
	decided := at(60).Add(time.Second).Format("2006-01-02T15:04:05")
	mustAppend(t, l, Input{Case: id, Kind: KindDecision, Stage: StageInitial, Outcome: OutcomeApproved, Amount: "50000", OccurredAt: decided}, at(61))
	tm := caseAt(t, l, id, at(500)).Timers[0]
	if tm.State != "late" || tm.Minutes != 61 {
		t.Fatalf("got %s %d, want late 61", tm.State, tm.Minutes)
	}
}

func TestTimerWithNoDecisionRunsAgainstNow(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	mustAppend(t, l, Input{Case: id, Kind: KindRequest, Stage: StageDischarge, OccurredAt: stamp(0)}, at(0))
	if s := caseAt(t, l, id, at(179)).Timers[0].State; s != "pending" {
		t.Fatalf("at 179 of 180 minutes: %s", s)
	}
	tm := caseAt(t, l, id, at(181)).Timers[0]
	if tm.State != "overdue" || tm.DecidedAt != nil {
		t.Fatalf("at 181 of 180 minutes with no decision: %s", tm.State)
	}
	if items := l.Desk(at(181)); len(items) == 0 || items[0].State != "overdue" {
		t.Fatalf("an overdue clock must top the desk: %+v", items)
	}
}

func TestQueryDoesNotStopTheClock(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	mustAppend(t, l, Input{Case: id, Kind: KindRequest, Stage: StageInitial, OccurredAt: stamp(0)}, at(0))
	mustAppend(t, l, Input{Case: id, Kind: KindDecision, Stage: StageInitial, Outcome: OutcomeQuery, Note: "send the ECG", OccurredAt: stamp(20)}, at(20))
	tm := caseAt(t, l, id, at(90)).Timers[0]
	if tm.State != "overdue" || len(tm.QueriesBetween) != 1 || !strings.Contains(tm.Text, "does not stop the clock") {
		t.Fatalf("a query is not a decision: %+v", tm)
	}
}

func TestLimitIsSnapshotAtRequest(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	mustAppend(t, l, Input{Case: id, Kind: KindRequest, Stage: StageInitial, OccurredAt: stamp(0)}, at(0))
	mustAppend(t, l, Input{Case: id, Kind: KindDecision, Stage: StageInitial, Outcome: OutcomeApproved, Amount: "1", OccurredAt: stamp(90)}, at(90))
	in := settingsInput(l.Settings)
	in.PreauthMinutes = 120 // relaxing the limit afterwards must not make the past read clean
	if _, err := l.SetSettings(in); err != nil {
		t.Fatal(err)
	}
	tm := caseAt(t, l, id, at(500)).Timers[0]
	if tm.State != "late" || tm.LimitMinutes != 60 {
		t.Fatalf("got %s against %d", tm.State, tm.LimitMinutes)
	}
	if tm.LimitConfirmed || !strings.Contains(tm.Text, "not been confirmed") {
		t.Fatalf("an unconfirmed limit must say so: %q", tm.Text)
	}
}

func TestCorrectionKeepsTheOriginalSnapshot(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	req := mustAppend(t, l, Input{Case: id, Kind: KindRequest, Stage: StageInitial, OccurredAt: stamp(0)}, at(0))
	mustAppend(t, l, Input{Case: id, Kind: KindDecision, Stage: StageInitial, Outcome: OutcomeApproved, Amount: "1", OccurredAt: stamp(90)}, at(90))
	in := settingsInput(l.Settings)
	in.PreauthMinutes, in.ReplyDays = 120, 30
	l.SetSettings(in)
	mustAppend(t, l, Input{Supersedes: req.Seq, Kind: KindRequest, Stage: StageInitial, OccurredAt: stamp(1), Amount: "500", Reason: "amount left out"}, at(100))
	if tm := caseAt(t, l, id, at(500)).Timers[0]; tm.State != "late" || tm.LimitMinutes != 60 {
		t.Fatalf("a correction brought in the relaxed limit: %+v", tm)
	}
	d := mustAppend(t, l, Input{Case: id, Kind: KindDeduction, Amount: "100", Category: "Other", OccurredAt: stamp(2)}, at(100))
	in.ReplyDays = 0
	l.SetSettings(in)
	mustAppend(t, l, Input{Supersedes: d.Seq, Kind: KindDeduction, Amount: "200", Category: "Other", OccurredAt: stamp(2), Reason: "typo"}, at(101))
	if is := caseAt(t, l, id, at(102)).Issues[0]; is.ReplyDays != 30 || is.Due == nil {
		t.Fatalf("a correction lost the deadline it was recorded under: %+v", is)
	}
}

func TestChangingALimitDropsItsConfirmation(t *testing.T) {
	l := New()
	in := settingsInput(l.Settings)
	in.PreauthConfirmed = true
	if _, err := l.SetSettings(in); err != nil || !l.Settings.PreauthConfirmed {
		t.Fatal("confirming the unchanged figure should stick")
	}
	in.PreauthMinutes = 45
	notes, _ := l.SetSettings(in)
	if l.Settings.PreauthConfirmed || len(notes) == 0 {
		t.Fatal("a changed figure is not the one that was confirmed")
	}
}

func TestEnhancementHasNoInventedLimit(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	mustAppend(t, l, Input{Case: id, Kind: KindRequest, Stage: StageEnhancement, OccurredAt: stamp(0)}, at(0))
	tm := caseAt(t, l, id, at(600)).Timers[0]
	if tm.State != "untimed" || tm.LimitMinutes != 0 {
		t.Fatalf("got %+v", tm)
	}
}

func TestEventTimeInTheFutureIsRefused(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	if _, err := l.Append(Input{Case: id, Kind: KindRequest, Stage: StageInitial, OccurredAt: stamp(60)}, at(0)); err == nil {
		t.Fatal("a request an hour from now was accepted")
	}
	e := mustAppend(t, l, Input{Case: id, Kind: KindRequest, Stage: StageInitial}, at(7))
	if !e.OccurredAt.Equal(at(7)) || !e.RecordedAt.Equal(at(7)) {
		t.Fatal("an empty time is now, taken at the moment of saving")
	}
}

// ---------- risk: a short payment that reads as settled ----------

func billedApprovedPaid(t *testing.T, l *Ledger, id, billed, approved, paid, tds string) {
	t.Helper()
	mustAppend(t, l, Input{Case: id, Kind: KindBill, Amount: billed, OccurredAt: stamp(100)}, at(100))
	mustAppend(t, l, Input{Case: id, Kind: KindSubmit, OccurredAt: stamp(110)}, at(110))
	mustAppend(t, l, Input{Case: id, Kind: KindDecision, Stage: StageClaim, Outcome: OutcomeApproved, Amount: approved, OccurredAt: stamp(200)}, at(200))
	if paid != "" || tds != "" {
		mustAppend(t, l, Input{Case: id, Kind: KindPayment, Amount: paid, TDS: tds, OccurredAt: stamp(300)}, at(300))
	}
}

func TestUnexplainedDeductionIsNeverSettled(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	billedApprovedPaid(t, l, id, "1,00,000", "85,000", "76,500", "8,500")
	c := caseAt(t, l, id, at(400))
	if c.Recon.Outstanding != 0 {
		t.Fatalf("approved 85,000 = 76,500 received + 8,500 TDS, outstanding %d", c.Recon.Outstanding)
	}
	if c.Recon.Unexplained != 1500000 || c.StatusOK {
		t.Fatalf("15,000 cut with no reason: unexplained %d, settled %v (%s)", c.Recon.Unexplained, c.StatusOK, c.Status)
	}
	mustAppend(t, l, Input{Case: id, Kind: KindDeduction, Amount: "10,000", Category: "Non-payable item", OccurredAt: stamp(200)}, at(400))
	mustAppend(t, l, Input{Case: id, Kind: KindDeduction, Amount: "5,000", Category: "Co-payment", OccurredAt: stamp(200)}, at(400))
	c = caseAt(t, l, id, at(400))
	if c.Recon.Unexplained != 0 {
		t.Fatalf("unexplained %d", c.Recon.Unexplained)
	}
	// Two deductions recorded with no deadline set are still waiting on an answer or a decision not to contest.
	if c.StatusOK {
		t.Fatal("deductions nobody has answered or accepted leave the case open")
	}
	for _, is := range c.Issues {
		mustAppend(t, l, Input{Case: id, Kind: KindReply, Target: is.Seq, Note: "accepted, not contested"}, at(401))
	}
	if c = caseAt(t, l, id, at(402)); !c.StatusOK || c.Status != "Settled" {
		t.Fatalf("now settled: %s", c.Status)
	}
}

func TestDeductionsAboveTheGapAreFlagged(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	billedApprovedPaid(t, l, id, "50000", "45000", "45000", "")
	mustAppend(t, l, Input{Case: id, Kind: KindDeduction, Amount: "5000", Category: "Other", OccurredAt: stamp(200)}, at(400))
	mustAppend(t, l, Input{Case: id, Kind: KindDeduction, Amount: "5000", Category: "Other", OccurredAt: stamp(200)}, at(400))
	c := caseAt(t, l, id, at(400))
	if c.Recon.Unexplained != -500000 || c.StatusOK || !strings.Contains(strings.Join(c.Recon.Warnings, " "), "entered twice") {
		t.Fatalf("got %+v", c.Recon)
	}
}

func TestPartPaymentStaysOutstanding(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	billedApprovedPaid(t, l, id, "20000", "20000", "12000", "")
	c := caseAt(t, l, id, at(400))
	if c.Recon.Outstanding != 800000 || c.StatusOK {
		t.Fatalf("got outstanding %d, %s", c.Recon.Outstanding, c.Status)
	}
}

func TestOverpaymentIsFlagged(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	billedApprovedPaid(t, l, id, "20000", "20000", "20000", "")
	mustAppend(t, l, Input{Case: id, Kind: KindPayment, Amount: "20000", OccurredAt: stamp(300)}, at(300))
	c := caseAt(t, l, id, at(400))
	if c.Recon.Outstanding != -2000000 || c.StatusOK {
		t.Fatalf("a payment entered twice must not read as settled: %s", c.Status)
	}
}

func TestApprovedBelowPackageRate(t *testing.T) {
	l := New()
	in := settingsInput(l.Settings)
	in.Packages = []PackageInput{{Network: "PPN", Code: "CAT-01", Name: "Cataract", Rate: "25,000"}}
	if _, err := l.SetSettings(in); err != nil {
		t.Fatal(err)
	}
	e := mustAppend(t, l, Input{Kind: KindOpen, Header: &HeaderInput{Patient: "IP-2", Insurer: "Acme", Admit: "2026-12-01", PackageID: "ppn|cat01"}}, at(0))
	billedApprovedPaid(t, l, e.Case, "25000", "22000", "", "")
	c := caseAt(t, l, e.Case, at(400))
	if c.Recon.BelowPackage != 300000 {
		t.Fatalf("below package %d", c.Recon.BelowPackage)
	}
	// A later rate change does not move the case, and says which cases stay at the old rate.
	in.Packages[0].Rate = "27000"
	notes, err := l.SetSettings(in)
	if err != nil || len(notes) != 1 || !strings.Contains(notes[0], e.Case) {
		t.Fatalf("notes %v %v", notes, err)
	}
	if c = caseAt(t, l, e.Case, at(400)); c.Recon.PackageRate != 2500000 {
		t.Fatalf("snapshot moved to %d", c.Recon.PackageRate)
	}
	// A correction keeps the old rate unless asked to refresh it.
	mustAppend(t, l, Input{Kind: KindOpen, Supersedes: e.Seq, Reason: "typo", Header: &HeaderInput{Patient: "IP-22", Insurer: "Acme", Admit: "2026-12-01", PackageID: "ppn|cat01"}}, at(401))
	if c = caseAt(t, l, e.Case, at(402)); c.Recon.PackageRate != 2500000 || c.Header.Patient != "IP-22" {
		t.Fatalf("got %d %s", c.Recon.PackageRate, c.Header.Patient)
	}
}

func TestDenialIsNotCountedAsOwed(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme Insurance", "")
	mustAppend(t, l, Input{Case: id, Kind: KindBill, Amount: "40000", OccurredAt: stamp(100)}, at(100))
	mustAppend(t, l, Input{Case: id, Kind: KindSubmit, OccurredAt: stamp(110)}, at(110))
	mustAppend(t, l, Input{Case: id, Kind: KindDecision, Stage: StageClaim, Outcome: OutcomeDenied, Note: "pre-existing disease", OccurredAt: stamp(200)}, at(200))
	a, _ := l.Aging("insurer", at(0).AddDate(0, 0, 10), at(300))
	g := a.Groups[0]
	if g.Denied != 4000000 || g.Outstanding != 0 || g.Pending != 0 || a.Total != 0 {
		t.Fatalf("denied %d outstanding %d pending %d total %d", g.Denied, g.Outstanding, g.Pending, a.Total)
	}
}

// ---------- risk: a claim that falls out of the receivables view ----------

func TestEveryCaseLandsInExactlyOnePlace(t *testing.T) {
	l := New()
	unbilled := openCase(t, l, "Acme", "")
	unsubmitted := openCase(t, l, "Acme", "")
	mustAppend(t, l, Input{Case: unsubmitted, Kind: KindBill, Amount: "1000"}, at(10))
	awaiting := openCase(t, l, "Acme", "")
	mustAppend(t, l, Input{Case: awaiting, Kind: KindBill, Amount: "3000"}, at(10))
	mustAppend(t, l, Input{Case: awaiting, Kind: KindSubmit}, at(10))
	approved := openCase(t, l, "Acme", "")
	billedApprovedPaid(t, l, approved, "5000", "5000", "1000", "")
	settled := openCase(t, l, "Acme", "")
	billedApprovedPaid(t, l, settled, "7000", "7000", "7000", "")

	a, _ := l.Aging("insurer", at(0), at(400))
	if len(a.Unbilled) != 1 || a.Unbilled[0] != unbilled {
		t.Fatalf("unbilled %v", a.Unbilled)
	}
	if len(a.Unsubmitted) != 1 || a.Unsubmitted[0].Case != unsubmitted {
		t.Fatalf("unsubmitted %v", a.Unsubmitted)
	}
	if a.Settled != 1 || len(a.Groups) != 1 || len(a.Groups[0].Rows) != 2 {
		t.Fatalf("settled %d groups %+v", a.Settled, a.Groups)
	}
	g := a.Groups[0]
	if g.Pending != 300000 || g.Outstanding != 400000 || a.Total != 700000 {
		t.Fatalf("pending %d outstanding %d total %d", g.Pending, g.Outstanding, a.Total)
	}
}

func TestAgingBucketsByDaysSinceSubmission(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme", "")
	mustAppend(t, l, Input{Case: id, Kind: KindBill, Amount: "1000", OccurredAt: "2026-12-01T10:00"}, at(120))
	mustAppend(t, l, Input{Case: id, Kind: KindSubmit, OccurredAt: "2026-12-01T23:50"}, at(900))
	for _, tc := range []struct {
		asOf   string
		days   int
		bucket string
	}{{"2026-12-31", 30, "0-30"}, {"2027-01-01", 31, "31-60"}, {"2027-03-31", 120, "91-120"}, {"2027-04-01", 121, "over 120"}} {
		asOf, _ := ParseDay(tc.asOf)
		a, _ := l.Aging("insurer", asOf, asOf)
		r := a.Groups[0].Rows[0]
		if r.Days != tc.days || r.Bucket != tc.bucket {
			t.Errorf("as of %s: %d days in %s, want %d in %s", tc.asOf, r.Days, r.Bucket, tc.days, tc.bucket)
		}
	}
}

// ---------- risk: one payer typed two ways ----------

func TestPayerSpellingsGroupTogether(t *testing.T) {
	l := New()
	for _, name := range []string{"Medi Assist", "MediAssist", "medi-assist."} {
		id := openCase(t, l, "Acme", name)
		mustAppend(t, l, Input{Case: id, Kind: KindBill, Amount: "1000"}, at(5))
		mustAppend(t, l, Input{Case: id, Kind: KindSubmit}, at(5))
	}
	id := openCase(t, l, "Acme", "Medi Assist Insurance TPA")
	mustAppend(t, l, Input{Case: id, Kind: KindBill, Amount: "1000"}, at(5))
	mustAppend(t, l, Input{Case: id, Kind: KindSubmit}, at(5))

	a, _ := l.Aging("tpa", at(10), at(10))
	if len(a.Groups) != 2 {
		t.Fatalf("groups %d", len(a.Groups))
	}
	g := a.Groups[0]
	if len(g.Rows) != 3 || len(g.Spellings) != 3 || g.Pending != 300000 {
		t.Fatalf("got %+v", g)
	}
	if len(g.LookAlikes) != 1 || g.LookAlikes[0] != "Medi Assist Insurance TPA" {
		t.Fatalf("look-alikes %v", g.LookAlikes)
	}
	byInsurer, _ := l.Aging("insurer", at(10), at(10))
	if len(byInsurer.Groups) != 1 || len(byInsurer.Groups[0].Rows) != 4 {
		t.Fatal("by insurer, all four are Acme")
	}
}

// ---------- risk: history rewritten, or a late correction giving other totals ----------

func TestLateCorrectionGivesSameTotalsAsInOrder(t *testing.T) {
	inOrder := New()
	a := openCase(t, inOrder, "Acme", "")
	billedApprovedPaid(t, inOrder, a, "60000", "50000", "50000", "")
	mustAppend(t, inOrder, Input{Case: a, Kind: KindDeduction, Amount: "10000", Category: "Co-payment", OccurredAt: stamp(200)}, at(210))

	late := New()
	b := openCase(t, late, "Acme", "")
	mustAppend(t, late, Input{Case: b, Kind: KindBill, Amount: "6000", OccurredAt: stamp(100)}, at(100)) // typo
	mustAppend(t, late, Input{Case: b, Kind: KindSubmit, OccurredAt: stamp(110)}, at(110))
	mustAppend(t, late, Input{Case: b, Kind: KindDecision, Stage: StageClaim, Outcome: OutcomeApproved, Amount: "50000", OccurredAt: stamp(200)}, at(200))
	d := mustAppend(t, late, Input{Case: b, Kind: KindDeduction, Amount: "1000", Category: "Co-payment", OccurredAt: stamp(200)}, at(210))
	p := mustAppend(t, late, Input{Case: b, Kind: KindPayment, Amount: "50000", OccurredAt: stamp(300)}, at(300))
	mustAppend(t, late, Input{Case: b, Kind: KindPayment, Amount: "50000", OccurredAt: stamp(300)}, at(301)) // entered twice
	// Corrections recorded much later, out of order.
	mustAppend(t, late, Input{Supersedes: d.Seq, Kind: KindDeduction, Amount: "10000", Category: "Co-payment", OccurredAt: stamp(200), Reason: "missed a zero"}, at(9000))
	mustAppend(t, late, Input{Supersedes: p.Seq + 1, Kind: KindVoid, Reason: "entered twice"}, at(9001))
	mustAppend(t, late, Input{Supersedes: 2, Kind: KindBill, Amount: "60000", OccurredAt: stamp(100), Reason: "missed a zero"}, at(9002))

	x, y := caseAt(t, inOrder, a, at(9999)).Recon, caseAt(t, late, b, at(9999)).Recon
	if x.Billed != y.Billed || x.Approved != y.Approved || x.Deducted != y.Deducted || x.Received != y.Received || x.Outstanding != y.Outstanding || x.Unexplained != y.Unexplained {
		t.Fatalf("in order %+v\nlate %+v", x, y)
	}
	c := caseAt(t, late, b, at(9999))
	struck := 0
	for _, v := range c.Timeline {
		if v.SupersededBy != 0 {
			struck++
		}
	}
	if struck != 3 || len(c.Timeline) != 10 {
		t.Fatalf("every original stays in the timeline, marked: %d struck of %d", struck, len(c.Timeline))
	}
}

func TestCorrectionRules(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme", "")
	bill := mustAppend(t, l, Input{Case: id, Kind: KindBill, Amount: "1000"}, at(5))
	for name, in := range map[string]Input{
		"no reason":       {Supersedes: bill.Seq, Kind: KindBill, Amount: "2000"},
		"other kind":      {Supersedes: bill.Seq, Kind: KindPayment, Amount: "2000", Reason: "x"},
		"no such entry":   {Supersedes: 99, Kind: KindVoid, Reason: "x"},
		"void the case":   {Supersedes: 1, Kind: KindVoid, Reason: "x"},
		"void, no target": {Case: id, Kind: KindVoid, Reason: "x"},
		"other case":      {Case: "C-0099", Supersedes: bill.Seq, Kind: KindVoid, Reason: "x"},
	} {
		if _, err := l.Append(in, at(6)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	fix := mustAppend(t, l, Input{Supersedes: bill.Seq, Kind: KindBill, Amount: "2000", Reason: "typo"}, at(7))
	if _, err := l.Append(Input{Supersedes: bill.Seq, Kind: KindBill, Amount: "3000", Reason: "again"}, at(8)); err == nil || !strings.Contains(err.Error(), "replaced by entry") {
		t.Fatalf("correcting a replaced entry: %v", err)
	}
	mustAppend(t, l, Input{Supersedes: fix.Seq, Kind: KindBill, Amount: "3000", Reason: "again"}, at(8))
	if c := caseAt(t, l, id, at(9)); c.Recon.Billed != 300000 {
		t.Fatalf("billed %d", c.Recon.Billed)
	}
}

func TestCheckRefusesADamagedLog(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme", "")
	mustAppend(t, l, Input{Case: id, Kind: KindBill, Amount: "1000"}, at(5))
	mustAppend(t, l, Input{Case: id, Kind: KindBill, Amount: "2000", Supersedes: 2, Reason: "x"}, at(6))
	if err := l.Check(); err != nil {
		t.Fatal(err)
	}
	cut := &Ledger{Entries: append([]Entry{}, l.Entries[0], l.Entries[2])}
	if err := cut.Check(); err == nil {
		t.Fatal("a log with entry 2 cut out was accepted")
	}
	twice := &Ledger{Entries: append([]Entry{}, l.Entries...)}
	extra := l.Entries[2]
	extra.Seq = 4
	twice.Entries = append(twice.Entries, extra)
	if err := twice.Check(); err == nil {
		t.Fatal("an entry superseded twice was accepted")
	}
}

// ---------- risk: a deadline or a document set that reassures falsely ----------

func TestNoReplyDaysSaysNoDeadline(t *testing.T) {
	l := New()
	id := openCase(t, l, "Acme", "")
	q := mustAppend(t, l, Input{Case: id, Kind: KindDecision, Stage: StageClaim, Outcome: OutcomeQuery, Note: "send the implant sticker"}, at(5))
	is := caseAt(t, l, id, at(100000)).Issues[0]
	if is.State != "no-deadline" || is.Due != nil {
		t.Fatalf("got %+v", is)
	}
	in := settingsInput(l.Settings)
	in.ReplyDays = 7
	l.SetSettings(in)
	if is = caseAt(t, l, id, at(100000)).Issues[0]; is.State != "no-deadline" {
		t.Fatal("a deadline set later must not be read into an old entry")
	}
	q2 := mustAppend(t, l, Input{Case: id, Kind: KindDeduction, Amount: "500", Category: "Other", OccurredAt: "2026-12-01T10:00"}, at(120))
	day := func(s string) time.Time { d, _ := ParseDay(s); return d.Add(10 * time.Hour) }
	if is = caseAt(t, l, id, day("2026-12-08")).Issues[1]; is.State != "open" || is.DaysLeft != 0 {
		t.Fatalf("due day itself: %+v", is)
	}
	if is = caseAt(t, l, id, day("2026-12-09")).Issues[1]; is.State != "overdue" {
		t.Fatalf("day after: %+v", is)
	}
	mustAppend(t, l, Input{Case: id, Kind: KindReply, Target: q2.Seq, Note: "contested with the tariff", OccurredAt: "2026-12-09T09:00"}, day("2026-12-09"))
	if is = caseAt(t, l, id, day("2026-12-10")).Issues[1]; is.State != "answered-late" {
		t.Fatalf("got %s", is.State)
	}
	_ = q
}

func TestDocumentSetAgainstItsOwnSnapshot(t *testing.T) {
	l := New()
	in := settingsInput(l.Settings)
	in.PreauthDocs = []string{}
	l.SetSettings(in)
	empty := openCase(t, l, "Acme", "")
	if c := caseAt(t, l, empty, at(1)); !c.Preauth.NoList {
		t.Fatal("an empty list must be reported as no list, not as complete")
	}
	in.PreauthDocs = []string{"Form", "ID"}
	l.SetSettings(in)
	id := openCase(t, l, "Acme", "")
	mustAppend(t, l, Input{Case: id, Kind: KindDoc, Set: SetPreauth, Item: "Form", Present: true}, at(2))
	if _, err := l.Append(Input{Case: id, Kind: KindDoc, Set: SetPreauth, Item: "Something else", Present: true}, at(2)); err == nil {
		t.Fatal("a document not on the case's list was accepted")
	}
	c := caseAt(t, l, id, at(3))
	if c.Preauth.Missing != 1 || c.Preauth.NoList {
		t.Fatalf("missing %d", c.Preauth.Missing)
	}
	in.PreauthDocs = []string{"Form"}
	l.SetSettings(in)
	if c = caseAt(t, l, id, at(3)); c.Preauth.Missing != 1 {
		t.Fatal("shortening the settings list must not make an old case complete")
	}
	mustAppend(t, l, Input{Case: id, Kind: KindDoc, Set: SetPreauth, Item: "ID", Present: true}, at(4))
	mustAppend(t, l, Input{Case: id, Kind: KindDoc, Set: SetPreauth, Item: "ID", Present: false}, at(5))
	if c = caseAt(t, l, id, at(6)); c.Preauth.Missing != 1 {
		t.Fatal("the last mark stands")
	}
}

func TestAgingCSVHasNoFormulaInjectionAndPlainAmounts(t *testing.T) {
	l := New()
	e := mustAppend(t, l, Input{Kind: KindOpen, Header: &HeaderInput{Patient: "=HYPERLINK(1)", Insurer: "@Acme", Admit: "2026-12-01"}}, at(0))
	billedApprovedPaid(t, l, e.Case, "1,23,456.78", "1,00,000", "", "")
	a, _ := l.Aging("insurer", at(500), at(500))
	var b strings.Builder
	if err := WriteAgingCSV(&b, a); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.Contains(out, "'=HYPERLINK") || !strings.Contains(out, "\n'@Acme,") || !strings.Contains(out, ",123456.78,100000.00,") {
		t.Fatalf("csv:\n%s", out)
	}
}

func settingsInput(s Settings) SettingsInput {
	in := SettingsInput{Hospital: s.Hospital, Rohini: s.Rohini, PreauthMinutes: s.PreauthMinutes, PreauthConfirmed: s.PreauthConfirmed,
		DischargeMinutes: s.DischargeMinutes, DischargeConfirmed: s.DischargeConfirmed, ReplyDays: s.ReplyDays,
		PreauthDocs: s.PreauthDocs, FinalDocs: s.FinalDocs}
	for _, p := range s.Packages {
		in.Packages = append(in.Packages, PackageInput{Network: p.Network, Code: p.Code, Name: p.Name, Rate: p.Rate.String(), Effective: p.Effective})
	}
	return in
}

func TestAgingAsOfAPastDateIgnoresWhatHappenedLater(t *testing.T) {
	l := New()
	later := time.Date(2026, 12, 29, 12, 0, 0, 0, IST)
	paid := openCase(t, l, "Acme", "")
	billedApprovedPaid(t, l, paid, "5000", "5000", "", "") // billed, submitted, approved on 1 Dec
	mustAppend(t, l, Input{Case: paid, Kind: KindPayment, Amount: "5000", OccurredAt: "2026-12-20T10:00"}, later)
	sentLate := openCase(t, l, "Acme", "")
	mustAppend(t, l, Input{Case: sentLate, Kind: KindBill, Amount: "3000", OccurredAt: stamp(100)}, at(100))
	mustAppend(t, l, Input{Case: sentLate, Kind: KindSubmit, OccurredAt: "2026-12-05T10:00"}, later)

	// As of 3 December: the payment of 20 December and the submission of 5 December had not happened.
	dec3, _ := ParseDay("2026-12-03")
	a, _ := l.Aging("insurer", dec3, later)
	if a.Settled != 0 || len(a.Groups) != 1 || len(a.Groups[0].Rows) != 1 || a.Groups[0].Rows[0].Case != paid {
		t.Fatalf("as of 3 Dec: settled %d groups %+v", a.Settled, a.Groups)
	}
	if g := a.Groups[0]; g.Outstanding != 500000 || g.Rows[0].Days != 2 || a.Total != 500000 {
		t.Errorf("as of 3 Dec the ₹5,000 approval was unpaid, 2 days old: %+v", g)
	}
	if len(a.Unsubmitted) != 1 || a.Unsubmitted[0].Case != sentLate {
		t.Errorf("as of 3 Dec %s was billed but not submitted: %+v", sentLate, a.Unsubmitted)
	}
	// Today: paid is settled and the late one is pending against its bill.
	a, _ = l.Aging("insurer", later, later)
	if a.Settled != 1 || len(a.Unsubmitted) != 0 || a.Total != 300000 {
		t.Errorf("today: settled %d unsubmitted %d total %d", a.Settled, len(a.Unsubmitted), a.Total)
	}
}

func TestAnOverpaidClaimIsNotNettedAgainstWhatOthersOwe(t *testing.T) {
	l := New()
	owing := openCase(t, l, "Acme", "")
	billedApprovedPaid(t, l, owing, "5000", "5000", "1000", "") // ₹4,000 owed
	twice := openCase(t, l, "Acme", "")
	billedApprovedPaid(t, l, twice, "7000", "7000", "7000", "")
	mustAppend(t, l, Input{Case: twice, Kind: KindPayment, Amount: "7000", OccurredAt: stamp(301)}, at(301)) // typed twice
	cut := openCase(t, l, "Acme", "")
	billedApprovedPaid(t, l, cut, "10000", "8000", "8000", "") // ₹2,000 cut with no reason
	over := openCase(t, l, "Acme", "")
	billedApprovedPaid(t, l, over, "10000", "8000", "8000", "")
	mustAppend(t, l, Input{Case: over, Kind: KindDeduction, Amount: "3000", Category: "Other", OccurredAt: stamp(250)}, at(250)) // ₹1,000 too much

	a, _ := l.Aging("insurer", at(400), at(400))
	g := a.Groups[0]
	if g.Outstanding != 400000 || g.ByBucket[0] != 400000 || a.Total != 400000 {
		t.Errorf("₹4,000 is owed; the ₹7,000 overpaid elsewhere must not cancel it: outstanding %d bucket %d total %d", g.Outstanding, g.ByBucket[0], a.Total)
	}
	if g.Unexplained != 200000 {
		t.Errorf("₹2,000 was cut with no reason; an over-counted deduction elsewhere must not cancel it: %d", g.Unexplained)
	}
	found := false
	for _, r := range g.Rows {
		found = found || (r.Case == twice && r.Outstanding == -700000)
	}
	if !found {
		t.Error("the overpaid claim must still show on its own row")
	}
}
