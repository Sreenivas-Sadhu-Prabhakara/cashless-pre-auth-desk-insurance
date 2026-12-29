// Package claims is the pure logic of the cashless pre-auth desk: an
// append-only log of what happened on each cashless case, and everything the
// desk reads from it — the authorisation clocks, the document sets, the
// deduction and query deadlines, the billed-approved-received reconciliation
// and the receivables aging by insurer or TPA.
//
// Nothing in this package edits or deletes an entry. A case is never stored as
// a mutable record with a running balance: every figure is worked out again by
// replaying the entries that have not been superseded.
package claims

import (
	"regexp"
	"strings"
	"time"
)

// Kind is what an entry records.
type Kind string

const (
	KindOpen      Kind = "open"      // the case is captured: patient, payer, package
	KindRequest   Kind = "request"   // a cashless authorisation was requested
	KindDecision  Kind = "decision"  // the insurer or TPA answered: approved, query or denied
	KindBill      Kind = "bill"      // the final bill amount
	KindSubmit    Kind = "submit"    // the claim file went to the insurer or TPA
	KindDeduction Kind = "deduction" // an amount cut from the bill, with its reason
	KindReply     Kind = "reply"     // the hospital answered a query, deduction or denial
	KindPayment   Kind = "payment"   // money received, and any TDS withheld
	KindDoc       Kind = "doc"       // a document in the set marked present or not present
	KindVoid      Kind = "void"      // an entry recorded in error is struck out
)

// Kinds is every kind, in the order the interface offers them.
var Kinds = []Kind{KindOpen, KindRequest, KindDecision, KindBill, KindSubmit, KindDeduction, KindReply, KindPayment, KindDoc, KindVoid}

// Stage is the point in the case an authorisation request or decision belongs to.
type Stage string

const (
	StageInitial     Stage = "initial"     // the pre-authorisation at admission
	StageEnhancement Stage = "enhancement" // more money asked for during the stay
	StageDischarge   Stage = "discharge"   // final authorisation on the discharge request
	StageClaim       Stage = "claim"       // after the claim file was submitted (settlement, queries)
)

// Stages in order; StageClaim takes decisions only, never a request.
var Stages = []Stage{StageInitial, StageEnhancement, StageDischarge, StageClaim}

// Outcome of a decision.
const (
	OutcomeApproved = "approved"
	OutcomeQuery    = "query"
	OutcomeDenied   = "denied"
)

// Document sets.
const (
	SetPreauth = "preauth"
	SetFinal   = "final"
)

// DeductionCategories are this tool's own headings for why money was cut. They
// are for sorting and contesting, not an insurer's or IRDAI's code list.
var DeductionCategories = []string{
	"Non-payable item",
	"Package or tariff rate difference",
	"Co-payment",
	"Sub-limit or sum insured limit",
	"Proportionate deduction (room rent)",
	"Above reasonable and customary charges",
	"Discount agreed by the hospital",
	"Other",
}

// Header is what the case was opened with. Every field the desk interprets the
// case against later — the hospital's ROHINI ID, the package rate, the
// document lists — is copied in at the moment of capture, so changing a
// setting afterwards cannot rewrite what an old case was held to.
type Header struct {
	Patient string `json:"patient"` // the hospital's own reference: an IP number is safer than a name
	Insurer string `json:"insurer"`
	TPA     string `json:"tpa"`
	Policy  string `json:"policy"`  // policy or health-card number
	ClaimNo string `json:"claimNo"` // the insurer's or TPA's claim or intimation number, once given
	Admit   string `json:"admit"`   // admission date, 2006-01-02

	PackageID   string `json:"packageId,omitempty"`
	PackageCode string `json:"packageCode,omitempty"`
	PackageName string `json:"packageName,omitempty"`
	PackageNet  string `json:"packageNetwork,omitempty"`
	PackageRate Paise  `json:"packageRatePaise"`

	Hospital    string   `json:"hospital"`
	Rohini      string   `json:"rohini"`
	PreauthDocs []string `json:"preauthDocs"`
	FinalDocs   []string `json:"finalDocs"`
}

// Entry is one line of the log. It is never changed after it is written.
//
// RecordedAt is the desk's own clock when the entry was saved and cannot be
// typed. OccurredAt is when the user says the thing happened — the moment the
// request was sent, the time on the approval letter — and is what the clocks
// and aging are worked from.
type Entry struct {
	Seq        int       `json:"seq"`
	Case       string    `json:"case"`
	Kind       Kind      `json:"kind"`
	RecordedAt time.Time `json:"recordedAt"`
	OccurredAt time.Time `json:"occurredAt"`
	Supersedes int       `json:"supersedes,omitempty"` // a correction or void names the entry it replaces
	Reason     string    `json:"reason,omitempty"`     // why a correction or void was made
	Note       string    `json:"note,omitempty"`

	Header *Header `json:"header,omitempty"`

	Stage    Stage  `json:"stage,omitempty"`
	Outcome  string `json:"outcome,omitempty"`
	Amount   Paise  `json:"amountPaise,omitempty"`
	TDS      Paise  `json:"tdsPaise,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Category string `json:"category,omitempty"`
	Target   int    `json:"target,omitempty"` // a reply names the query, deduction or denial it answers
	Set      string `json:"set,omitempty"`
	Item     string `json:"item,omitempty"`
	Present  bool   `json:"present,omitempty"`

	// Snapshots of the governing figure at the moment of recording.
	LimitMinutes   int  `json:"limitMinutes,omitempty"`   // a request: the decision limit then in force
	LimitConfirmed bool `json:"limitConfirmed,omitempty"` // a request: whether the operator had confirmed it
	ReplyDays      int  `json:"replyDays,omitempty"`      // a query, deduction or denial: days to answer, 0 if unset
}

// Package is one of the hospital's agreed package rates (a PPN or other
// network package). The rates are the hospital's own agreement and are typed
// in by the hospital; this tool ships none.
type Package struct {
	Network   string `json:"network"` // the network or payer the rate is agreed with
	Code      string `json:"code"`
	Name      string `json:"name"`
	Rate      Paise  `json:"ratePaise"`
	Effective string `json:"effective"` // date the rate took effect, as on the agreement
}

// ID identifies a package by network and code, matched loosely.
func (p Package) ID() string { return Key(p.Network) + "|" + Key(p.Code) }

// Settings are the desk's master data. They are read when an entry is
// recorded and copied into it; past entries never read them again.
type Settings struct {
	Hospital string `json:"hospital"`
	Rohini   string `json:"rohini"`

	PreauthMinutes     int  `json:"preauthMinutes"`
	PreauthConfirmed   bool `json:"preauthConfirmed"`
	DischargeMinutes   int  `json:"dischargeMinutes"`
	DischargeConfirmed bool `json:"dischargeConfirmed"`
	ReplyDays          int  `json:"replyDays"` // 0 = not set: no deadline is shown, and it says so

	PreauthDocs []string  `json:"preauthDocs"`
	FinalDocs   []string  `json:"finalDocs"`
	Packages    []Package `json:"packages"`
}

// Limits read from the IRDAI Master Circular on Health Insurance Business
// (May 2024), as reported in the press; see the README. They are defaults the
// operator must confirm, not figures this tool vouches for.
const (
	DefaultPreauthMinutes   = 60
	DefaultDischargeMinutes = 180
)

// DefaultSettings is a fresh desk. The document lists are this tool's own
// starting lists, to be replaced with what each insurer or TPA actually asks for.
func DefaultSettings() Settings {
	return Settings{
		PreauthMinutes:   DefaultPreauthMinutes,
		DischargeMinutes: DefaultDischargeMinutes,
		PreauthDocs: []string{
			"Pre-authorisation request form, signed by the treating doctor",
			"Health card or policy copy",
			"Patient photo identity proof",
			"Doctor's notes and investigation reports supporting admission",
		},
		FinalDocs: []string{
			"Itemised final bill",
			"Discharge summary",
			"Investigation reports",
			"Pharmacy and implant bills or invoices",
			"All authorisation letters received",
			"Claim form signed by the patient",
		},
		Packages: []Package{},
	}
}

var notKeyChar = regexp.MustCompile(`[^a-z0-9]+`)

// Key is how two spellings of one name are matched: lower case, with spaces
// and punctuation removed. "Medi Assist", "MediAssist" and "medi-assist." are
// one payer.
func Key(name string) string {
	return notKeyChar.ReplaceAllString(strings.ToLower(name), "")
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

func cleanList(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		s = clean(s)
		if s == "" || seen[Key(s)] {
			continue
		}
		seen[Key(s)] = true
		out = append(out, s)
	}
	return out
}
