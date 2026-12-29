package claims

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Ledger is the whole desk: the master data and the log. It is what the data
// file holds.
type Ledger struct {
	Settings Settings `json:"settings"`
	Entries  []Entry  `json:"entries"`
}

// New is an empty desk with the default settings.
func New() *Ledger { return &Ledger{Settings: DefaultSettings(), Entries: []Entry{}} }

// Check refuses a log that has been damaged or hand-edited out of shape: the
// sequence numbers must run 1, 2, 3 … with no gap, every correction must point
// back to an earlier entry of the same case, and nothing may be superseded twice.
func (l *Ledger) Check() error {
	if l.Entries == nil {
		l.Entries = []Entry{}
	}
	if l.Settings.Packages == nil {
		l.Settings.Packages = []Package{}
	}
	replaced := map[int]int{}
	for i, e := range l.Entries {
		if e.Seq != i+1 {
			return fmt.Errorf("entry %d of the log is numbered %d: the log has been cut or reordered", i+1, e.Seq)
		}
		if !slices.Contains(Kinds, e.Kind) {
			return fmt.Errorf("entry %d has an unknown kind %q", e.Seq, e.Kind)
		}
		if e.Case == "" {
			return fmt.Errorf("entry %d belongs to no case", e.Seq)
		}
		if e.Kind == KindOpen && e.Header == nil {
			return fmt.Errorf("entry %d opens a case with no details", e.Seq)
		}
		if e.Supersedes != 0 {
			if e.Supersedes < 1 || e.Supersedes >= e.Seq {
				return fmt.Errorf("entry %d corrects entry %d, which is not earlier in the log", e.Seq, e.Supersedes)
			}
			if l.Entries[e.Supersedes-1].Case != e.Case {
				return fmt.Errorf("entry %d corrects an entry of another case", e.Seq)
			}
			if by, twice := replaced[e.Supersedes]; twice {
				return fmt.Errorf("entry %d is corrected twice, by %d and %d", e.Supersedes, by, e.Seq)
			}
			replaced[e.Supersedes] = e.Seq
		}
	}
	return nil
}

// SupersededBy maps each replaced entry to the entry that replaced it.
func (l *Ledger) SupersededBy() map[int]int {
	out := map[int]int{}
	for _, e := range l.Entries {
		if e.Supersedes != 0 {
			out[e.Supersedes] = e.Seq
		}
	}
	return out
}

// Effective is the entries of one case that stand: neither corrected nor
// struck out, and not themselves a void. Order is the log's order.
func (l *Ledger) Effective(caseID string) []Entry {
	gone := l.SupersededBy()
	out := []Entry{}
	for _, e := range l.Entries {
		if e.Case != caseID || e.Kind == KindVoid {
			continue
		}
		if _, replaced := gone[e.Seq]; replaced {
			continue
		}
		out = append(out, e)
	}
	return out
}

// header is the standing header of a case, or nil if there is no such case.
func (l *Ledger) header(caseID string) *Header {
	for _, e := range l.Effective(caseID) {
		if e.Kind == KindOpen {
			return e.Header
		}
	}
	return nil
}

// CaseIDs in the order the cases were opened.
func (l *Ledger) CaseIDs() []string {
	out := []string{}
	for _, e := range l.Entries {
		if e.Kind == KindOpen && e.Supersedes == 0 {
			out = append(out, e.Case)
		}
	}
	return out
}

// HeaderInput is a case's details as typed.
type HeaderInput struct {
	Patient   string `json:"patient"`
	Insurer   string `json:"insurer"`
	TPA       string `json:"tpa"`
	Policy    string `json:"policy"`
	ClaimNo   string `json:"claimNo"`
	Admit     string `json:"admit"`
	PackageID string `json:"packageId"`
	// RefreshPackage, on a correction, reads the package rate again from
	// Settings. Without it a correction keeps the rate the case was opened at.
	RefreshPackage bool `json:"refreshPackage"`
}

// Input is one entry as the interface sends it. Amounts are text, parsed here
// by the one rupee parser; times are India Standard Time.
type Input struct {
	Case       string       `json:"case"`
	Kind       Kind         `json:"kind"`
	OccurredAt string       `json:"occurredAt"` // empty: now, at the moment of saving
	Supersedes int          `json:"supersedes"`
	Reason     string       `json:"reason"`
	Note       string       `json:"note"`
	Header     *HeaderInput `json:"header"`
	Stage      Stage        `json:"stage"`
	Outcome    string       `json:"outcome"`
	Amount     string       `json:"amount"`
	TDS        string       `json:"tds"`
	Ref        string       `json:"ref"`
	Category   string       `json:"category"`
	Target     int          `json:"target"`
	Set        string       `json:"set"`
	Item       string       `json:"item"`
	Present    bool         `json:"present"`
}

// Append validates one entry, stamps it with the desk's clock and adds it to
// the end of the log. It is the only way anything enters the log; there is no
// edit and no delete.
func (l *Ledger) Append(in Input, now time.Time) (Entry, error) {
	now = now.In(IST)
	if !slices.Contains(Kinds, in.Kind) {
		return Entry{}, fmt.Errorf("%q is not something this desk records", in.Kind)
	}
	occurred, err := ParseMoment(in.OccurredAt)
	if err != nil {
		return Entry{}, err
	}
	if occurred.IsZero() {
		occurred = now
	}
	if occurred.After(now.Add(futureSlack)) {
		return Entry{}, fmt.Errorf("%s is in the future: record what has happened, when it has happened", FormatMoment(occurred))
	}

	e := Entry{
		Seq:        len(l.Entries) + 1,
		Case:       strings.TrimSpace(in.Case),
		Kind:       in.Kind,
		RecordedAt: now.Truncate(time.Second),
		OccurredAt: occurred.Truncate(time.Second),
		Note:       clean(in.Note),
		Reason:     clean(in.Reason),
	}

	var target *Entry
	if in.Supersedes != 0 {
		if in.Supersedes < 1 || in.Supersedes > len(l.Entries) {
			return Entry{}, fmt.Errorf("there is no entry %d to correct", in.Supersedes)
		}
		t := l.Entries[in.Supersedes-1]
		target = &t
		if by, done := l.SupersededBy()[t.Seq]; done {
			return Entry{}, fmt.Errorf("entry %d has already been replaced by entry %d: correct that one instead", t.Seq, by)
		}
		if t.Kind == KindVoid {
			return Entry{}, errors.New("a void cannot be corrected")
		}
		if e.Case != "" && e.Case != t.Case {
			return Entry{}, fmt.Errorf("entry %d belongs to case %s, not %s", t.Seq, t.Case, e.Case)
		}
		e.Case = t.Case
		if in.Kind != KindVoid && in.Kind != t.Kind {
			return Entry{}, fmt.Errorf("entry %d records a %s; its correction must record a %s too", t.Seq, t.Kind, t.Kind)
		}
		if e.Reason == "" {
			return Entry{}, errors.New("say why the entry is being corrected or struck out")
		}
		e.Supersedes = t.Seq
	} else if in.Kind == KindVoid {
		return Entry{}, errors.New("a void must name the entry it strikes out")
	}

	if in.Kind != KindOpen || target != nil {
		if l.header(e.Case) == nil {
			return Entry{}, fmt.Errorf("there is no case %q", e.Case)
		}
	}

	switch in.Kind {
	case KindVoid:
		if target.Kind == KindOpen {
			return Entry{}, errors.New("a case cannot be struck out; correct its details instead")
		}
		e.OccurredAt = e.RecordedAt
	case KindOpen:
		h, err := l.buildHeader(in.Header, target)
		if err != nil {
			return Entry{}, err
		}
		e.Header = h
		if target == nil {
			e.Case = fmt.Sprintf("C-%04d", len(l.CaseIDs())+1)
		}
	case KindRequest:
		switch in.Stage {
		case StageInitial:
			e.LimitMinutes, e.LimitConfirmed = l.Settings.PreauthMinutes, l.Settings.PreauthConfirmed
		case StageDischarge:
			e.LimitMinutes, e.LimitConfirmed = l.Settings.DischargeMinutes, l.Settings.DischargeConfirmed
		case StageEnhancement:
			// No limit for an enhancement is held in this tool's data: the clock shows elapsed time only.
		default:
			return Entry{}, fmt.Errorf("a request is for the initial pre-authorisation, an enhancement or the discharge, not %q", in.Stage)
		}
		e.Stage = in.Stage
		if e.Amount, err = ParseOptionalRupees(in.Amount); err != nil {
			return Entry{}, fmt.Errorf("amount requested: %w", err)
		}
	case KindDecision:
		if !slices.Contains(Stages, in.Stage) {
			return Entry{}, fmt.Errorf("%q is not a stage of the case", in.Stage)
		}
		e.Stage = in.Stage
		e.Outcome = in.Outcome
		e.Ref = clean(in.Ref)
		switch in.Outcome {
		case OutcomeApproved:
			if e.Amount, err = ParseRupees(in.Amount); err != nil {
				return Entry{}, fmt.Errorf("amount approved: %w", err)
			}
		case OutcomeQuery:
			if e.Note == "" {
				return Entry{}, errors.New("write down what the query asks for")
			}
			e.ReplyDays = l.Settings.ReplyDays
		case OutcomeDenied:
			if e.Note == "" {
				return Entry{}, errors.New("write down the reason given for the denial")
			}
			e.ReplyDays = l.Settings.ReplyDays
		default:
			return Entry{}, fmt.Errorf("a decision is approved, query or denied, not %q", in.Outcome)
		}
	case KindBill:
		if e.Amount, err = ParseRupees(in.Amount); err != nil {
			return Entry{}, fmt.Errorf("final bill: %w", err)
		}
		if e.Amount == 0 {
			return Entry{}, errors.New("a final bill of nought is not a bill")
		}
		e.Ref = clean(in.Ref)
	case KindSubmit:
		e.Ref = clean(in.Ref)
	case KindDeduction:
		if e.Amount, err = ParseRupees(in.Amount); err != nil {
			return Entry{}, fmt.Errorf("amount deducted: %w", err)
		}
		if e.Amount == 0 {
			return Entry{}, errors.New("a deduction of nought records nothing")
		}
		if !slices.Contains(DeductionCategories, in.Category) {
			return Entry{}, fmt.Errorf("choose a reason for the deduction from the list, not %q", in.Category)
		}
		e.Category = in.Category
		e.ReplyDays = l.Settings.ReplyDays
	case KindReply:
		issue, ok := l.findEffective(e.Case, in.Target)
		if !ok || !isIssue(issue) {
			return Entry{}, fmt.Errorf("entry %d is not a standing query, deduction or denial of case %s", in.Target, e.Case)
		}
		e.Target = in.Target
		e.Ref = clean(in.Ref)
		if e.Note == "" {
			return Entry{}, errors.New("write down what was sent in reply")
		}
	case KindPayment:
		if e.Amount, err = ParseOptionalRupees(in.Amount); err != nil {
			return Entry{}, fmt.Errorf("amount received: %w", err)
		}
		if e.TDS, err = ParseOptionalRupees(in.TDS); err != nil {
			return Entry{}, fmt.Errorf("TDS withheld: %w", err)
		}
		if e.Amount+e.TDS == 0 {
			return Entry{}, errors.New("a payment of nought records nothing")
		}
		e.Ref = clean(in.Ref)
	case KindDoc:
		h := l.header(e.Case)
		var list []string
		switch in.Set {
		case SetPreauth:
			list = h.PreauthDocs
		case SetFinal:
			list = h.FinalDocs
		default:
			return Entry{}, fmt.Errorf("%q is not a document set", in.Set)
		}
		if !slices.Contains(list, in.Item) {
			return Entry{}, fmt.Errorf("%q is not in this case's %s document list", in.Item, in.Set)
		}
		e.Set, e.Item, e.Present = in.Set, in.Item, in.Present
	}

	// A correction is held to the figures its original was recorded under, so
	// a limit relaxed since cannot be brought in by "correcting" a past entry.
	if target != nil && target.Kind == KindRequest && e.Kind == KindRequest && target.Stage == e.Stage {
		e.LimitMinutes, e.LimitConfirmed = target.LimitMinutes, target.LimitConfirmed
	}
	if target != nil && isIssue(*target) && isIssue(e) {
		e.ReplyDays = target.ReplyDays
	}

	l.Entries = append(l.Entries, e)
	return e, nil
}

func isIssue(e Entry) bool {
	return e.Kind == KindDeduction || (e.Kind == KindDecision && (e.Outcome == OutcomeQuery || e.Outcome == OutcomeDenied))
}

func (l *Ledger) findEffective(caseID string, seq int) (Entry, bool) {
	for _, e := range l.Effective(caseID) {
		if e.Seq == seq {
			return e, true
		}
	}
	return Entry{}, false
}

// buildHeader validates a case's details and copies in the snapshots. A
// correction keeps the snapshots of the entry it corrects — the hospital
// details and document lists the case was opened under — and keeps its
// package rate unless the package itself is changed.
func (l *Ledger) buildHeader(in *HeaderInput, target *Entry) (*Header, error) {
	if in == nil {
		return nil, errors.New("the case details are missing")
	}
	h := &Header{
		Patient: clean(in.Patient), Insurer: clean(in.Insurer), TPA: clean(in.TPA),
		Policy: clean(in.Policy), ClaimNo: clean(in.ClaimNo), Admit: strings.TrimSpace(in.Admit),
	}
	if h.Patient == "" {
		return nil, errors.New("give the patient's reference (the IP or MR number is enough)")
	}
	if h.Insurer == "" {
		return nil, errors.New("name the insurer")
	}
	if _, err := ParseDay(h.Admit); err != nil {
		return nil, fmt.Errorf("admission date: %w", err)
	}
	pkgID := strings.TrimSpace(in.PackageID)
	if target != nil {
		old := target.Header
		h.Hospital, h.Rohini = old.Hospital, old.Rohini
		h.PreauthDocs, h.FinalDocs = old.PreauthDocs, old.FinalDocs
		if pkgID == old.PackageID && !in.RefreshPackage {
			h.PackageID, h.PackageCode, h.PackageName, h.PackageNet, h.PackageRate = old.PackageID, old.PackageCode, old.PackageName, old.PackageNet, old.PackageRate
			return h, nil
		}
	} else {
		h.Hospital, h.Rohini = l.Settings.Hospital, l.Settings.Rohini
		h.PreauthDocs = slices.Clone(l.Settings.PreauthDocs)
		h.FinalDocs = slices.Clone(l.Settings.FinalDocs)
	}
	if pkgID != "" {
		found := false
		for _, p := range l.Settings.Packages {
			if p.ID() == pkgID {
				h.PackageID, h.PackageCode, h.PackageName, h.PackageNet, h.PackageRate = pkgID, p.Code, p.Name, p.Network, p.Rate
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("package %q is not in the package list under Settings", pkgID)
		}
	}
	return h, nil
}

// SettingsInput is the settings as typed: package rates are rupee text.
type SettingsInput struct {
	Hospital           string         `json:"hospital"`
	Rohini             string         `json:"rohini"`
	PreauthMinutes     int            `json:"preauthMinutes"`
	PreauthConfirmed   bool           `json:"preauthConfirmed"`
	DischargeMinutes   int            `json:"dischargeMinutes"`
	DischargeConfirmed bool           `json:"dischargeConfirmed"`
	ReplyDays          int            `json:"replyDays"`
	PreauthDocs        []string       `json:"preauthDocs"`
	FinalDocs          []string       `json:"finalDocs"`
	Packages           []PackageInput `json:"packages"`
}

// PackageInput is one package rate as typed.
type PackageInput struct {
	Network   string `json:"network"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	Rate      string `json:"rate"`
	Effective string `json:"effective"`
}

// SetSettings validates and replaces the master data. Changing a limit or a
// package rate touches no past entry: each one carries its own snapshot. The
// returned notes name the open cases still held to an old package rate, so a
// corrected rate is not mistaken for a corrected case.
func (l *Ledger) SetSettings(in SettingsInput) ([]string, error) {
	s := Settings{
		Hospital: clean(in.Hospital), Rohini: strings.TrimSpace(in.Rohini),
		PreauthMinutes: in.PreauthMinutes, PreauthConfirmed: in.PreauthConfirmed,
		DischargeMinutes: in.DischargeMinutes, DischargeConfirmed: in.DischargeConfirmed,
		ReplyDays:   in.ReplyDays,
		PreauthDocs: cleanList(in.PreauthDocs), FinalDocs: cleanList(in.FinalDocs),
		Packages: []Package{},
	}
	if s.PreauthMinutes < 1 || s.PreauthMinutes > 1440 || s.DischargeMinutes < 1 || s.DischargeMinutes > 1440 {
		return nil, errors.New("an authorisation limit is between 1 and 1440 minutes")
	}
	if s.ReplyDays < 0 || s.ReplyDays > 365 {
		return nil, errors.New("days to answer a query is between 0 (not set) and 365")
	}
	// A changed figure is not the one the operator confirmed: it must be
	// confirmed again, on its own, after it is saved.
	var notes []string
	if s.PreauthMinutes != l.Settings.PreauthMinutes && s.PreauthConfirmed {
		s.PreauthConfirmed = false
		notes = append(notes, "The pre-authorisation limit changed, so it is unconfirmed again: check it and confirm it.")
	}
	if s.DischargeMinutes != l.Settings.DischargeMinutes && s.DischargeConfirmed {
		s.DischargeConfirmed = false
		notes = append(notes, "The discharge limit changed, so it is unconfirmed again: check it and confirm it.")
	}
	seen := map[string]bool{}
	for i, p := range in.Packages {
		pkg := Package{Network: clean(p.Network), Code: clean(p.Code), Name: clean(p.Name), Effective: strings.TrimSpace(p.Effective)}
		if pkg.Code == "" || pkg.Network == "" {
			return nil, fmt.Errorf("package %d needs a network and a code", i+1)
		}
		rate, err := ParseRupees(p.Rate)
		if err != nil {
			return nil, fmt.Errorf("package %s rate: %w", pkg.Code, err)
		}
		pkg.Rate = rate
		if pkg.Effective != "" {
			if _, err := ParseDay(pkg.Effective); err != nil {
				return nil, fmt.Errorf("package %s effective date: %w", pkg.Code, err)
			}
		}
		if seen[pkg.ID()] {
			return nil, fmt.Errorf("package %s appears twice for %s", pkg.Code, pkg.Network)
		}
		seen[pkg.ID()] = true
		s.Packages = append(s.Packages, pkg)
	}

	for _, old := range l.Settings.Packages {
		for _, now := range s.Packages {
			if now.ID() != old.ID() || now.Rate == old.Rate {
				continue
			}
			var held []string
			for _, id := range l.CaseIDs() {
				if h := l.header(id); h != nil && h.PackageID == old.ID() && h.PackageRate != now.Rate {
					held = append(held, id)
				}
			}
			if len(held) > 0 {
				notes = append(notes, fmt.Sprintf("Package %s changed from %s to %s. Cases already opened keep the rate they were opened at: %s. To move one to the new rate, correct its details and tick \"use the current package rate\".",
					now.Code, old.Rate.Rupees(), now.Rate.Rupees(), strings.Join(held, ", ")))
			}
		}
	}
	l.Settings = s
	return notes, nil
}
