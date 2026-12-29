package claims

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Buckets are this tool's own aging bands, in days since the claim was
// submitted. They are a reporting convention, not a rule from any regulator.
var Buckets = []struct {
	Label string
	Max   int // inclusive upper bound; -1 for no bound
}{
	{"0-30", 30}, {"31-60", 60}, {"61-90", 90}, {"91-120", 120}, {"over 120", -1},
}

func bucketOf(days int) int {
	for i, b := range Buckets {
		if b.Max < 0 || days <= b.Max {
			return i
		}
	}
	return len(Buckets) - 1
}

// AgingRow is one claim on the receivables view.
type AgingRow struct {
	Case        string `json:"case"`
	Payer       string `json:"payer"` // as typed on this case
	Patient     string `json:"patient"`
	ClaimNo     string `json:"claimNo"`
	Status      string `json:"status"`
	Submitted   string `json:"submitted"` // date, or "" if not submitted
	Days        int    `json:"days"`
	Bucket      string `json:"bucket"`
	Basis       string `json:"basis"` // approved · billed
	Billed      Paise  `json:"billedPaise"`
	Approved    Paise  `json:"approvedPaise"`
	Deducted    Paise  `json:"deductedPaise"`
	Unexplained Paise  `json:"unexplainedPaise"`
	Received    Paise  `json:"receivedPaise"`
	TDS         Paise  `json:"tdsPaise"`
	Outstanding Paise  `json:"outstandingPaise"`
	OpenIssues  int    `json:"openIssues"`
}

// AgingGroup is one insurer or TPA and every claim it has not finished paying.
type AgingGroup struct {
	Key        string     `json:"key"`
	Name       string     `json:"name"`      // the most used spelling
	Spellings  []string   `json:"spellings"` // every way it was typed, when more than one
	LookAlikes []string   `json:"lookAlikes"`
	Rows       []AgingRow `json:"rows"`
	// ByBucket[i] is the outstanding total in Buckets[i], counting approved
	// and billed-basis amounts but never a denied claim.
	ByBucket    []Paise `json:"byBucketPaise"`
	Outstanding Paise   `json:"outstandingPaise"` // approved basis
	Pending     Paise   `json:"pendingPaise"`     // billed basis: submitted, no approved amount yet
	Denied      Paise   `json:"deniedPaise"`      // billed basis: the latest final decision is a denial
	Unexplained Paise   `json:"unexplainedPaise"`
}

// Aging is the receivables view: every case lands in exactly one place.
type Aging struct {
	AsOf        string       `json:"asOf"`
	By          string       `json:"by"`
	Buckets     []string     `json:"buckets"`
	Groups      []AgingGroup `json:"groups"`
	Unsubmitted []AgingRow   `json:"unsubmitted"` // billed, claim not sent: no age, but money waiting
	Unbilled    []string     `json:"unbilled"`    // no final bill recorded yet
	Settled     int          `json:"settled"`
	Total       Paise        `json:"totalPaise"` // outstanding + pending across all groups (not denied)
}

// Aging ages every claim by insurer ("insurer") or by whoever the hospital
// chases, the TPA where there is one ("tpa").
func (l *Ledger) Aging(by string, asOf time.Time, now time.Time) (Aging, error) {
	if by != "insurer" && by != "tpa" {
		return Aging{}, fmt.Errorf("age by insurer or tpa, not %q", by)
	}
	out := Aging{AsOf: DayOf(asOf).Format("2006-01-02"), By: by, Groups: []AgingGroup{}, Unsubmitted: []AgingRow{}, Unbilled: []string{}}
	for _, b := range Buckets {
		out.Buckets = append(out.Buckets, b.Label)
	}
	groups := map[string]*AgingGroup{}
	counts := map[string]map[string]int{}
	cutoff := DayOf(asOf).AddDate(0, 0, 1) // only what had happened by the end of the as-of day
	at := now
	if !at.Before(cutoff) {
		at = cutoff.Add(-time.Second)
	}
	for _, id := range l.CaseIDs() {
		c, _ := l.caseUpTo(id, at, cutoff)
		r := c.Recon
		if !r.HasBill {
			out.Unbilled = append(out.Unbilled, id)
			continue
		}
		if c.StatusOK {
			out.Settled++
			continue
		}
		payer := c.Header.Insurer
		if by == "tpa" && c.Header.TPA != "" {
			payer = c.Header.TPA
		}
		row := AgingRow{Case: id, Payer: payer, Patient: c.Header.Patient, ClaimNo: c.Header.ClaimNo, Status: c.Status,
			Basis: r.Basis, Billed: r.Billed, Approved: r.Approved, Deducted: r.Deducted, Unexplained: r.Unexplained,
			Received: r.Received, TDS: r.TDS, Outstanding: r.Outstanding}
		for _, is := range c.Issues {
			if is.State == "open" || is.State == "overdue" || is.State == "no-deadline" {
				row.OpenIssues++
			}
		}
		if c.Submit == nil {
			out.Unsubmitted = append(out.Unsubmitted, row)
			continue
		}
		row.Submitted = DayOf(*c.Submit).Format("2006-01-02")
		row.Days = DaysBetween(*c.Submit, asOf)
		if row.Days < 0 {
			row.Days = 0 // submitted after the as-of date: counted as new
		}
		bi := bucketOf(row.Days)
		row.Bucket = Buckets[bi].Label

		key := Key(payer)
		g := groups[key]
		if g == nil {
			g = &AgingGroup{Key: key, Rows: []AgingRow{}, ByBucket: make([]Paise, len(Buckets)), Spellings: []string{}, LookAlikes: []string{}}
			groups[key] = g
			counts[key] = map[string]int{}
		}
		counts[key][payer]++
		g.Rows = append(g.Rows, row)
		// An overpaid claim or an over-counted deduction shows on its own row; it is
		// never netted against what the payer still owes on its other claims.
		owed := max(r.Outstanding, 0)
		g.Unexplained += max(r.Unexplained, 0)
		switch {
		case r.Denied:
			g.Denied += owed
		case r.Basis == "billed":
			g.Pending += owed
			g.ByBucket[bi] += owed
		default:
			g.Outstanding += owed
			g.ByBucket[bi] += owed
		}
	}

	for key, g := range groups {
		names := make([]string, 0, len(counts[key]))
		for n := range counts[key] {
			names = append(names, n)
		}
		sort.Slice(names, func(i, j int) bool {
			if counts[key][names[i]] != counts[key][names[j]] {
				return counts[key][names[i]] > counts[key][names[j]]
			}
			return names[i] < names[j]
		})
		g.Name = names[0]
		if len(names) > 1 {
			g.Spellings = names
		}
		sort.Slice(g.Rows, func(i, j int) bool { return g.Rows[i].Days > g.Rows[j].Days })
		out.Total += g.Outstanding + g.Pending
	}
	// Look-alikes are kept apart but put side by side: one name inside
	// another ("Star Health" and "Star Health Insurance") may be one payer.
	for ka, a := range groups {
		for kb, b := range groups {
			if ka != kb && len(ka) >= 4 && strings.Contains(kb, ka) {
				a.LookAlikes = append(a.LookAlikes, b.Name)
				b.LookAlikes = append(b.LookAlikes, a.Name)
			}
		}
	}
	for _, g := range groups {
		sort.Strings(g.LookAlikes)
		out.Groups = append(out.Groups, *g)
	}
	sort.Slice(out.Groups, func(i, j int) bool {
		ti := out.Groups[i].Outstanding + out.Groups[i].Pending
		tj := out.Groups[j].Outstanding + out.Groups[j].Pending
		if ti != tj {
			return ti > tj
		}
		return out.Groups[i].Name < out.Groups[j].Name
	})
	return out, nil
}
