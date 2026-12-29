# Cashless Pre-Auth Desk & Insurance Receivables Tracker

A free, single-binary desk for small Indian hospitals and clinics that run TPA and insurer cashless cases. It captures each cashless case with the hospital's ROHINI details and package, keeps the pre-authorisation and final-bill document sets, times every authorisation request, and ages every claim by insurer or TPA. Each claim carries its deduction and denial reasons, a reply clock, and a reconciliation of billed, approved and received.

Part of **Open MSME**, free tools for micro and small businesses in India and the Philippines: <https://sreenivas-sadhu-prabhakara.github.io/openmsme/>

## What it does

- **Case capture.** Patient reference (an IP or MR number is safer than a name), insurer, TPA, policy and claim numbers, admission date, package. The hospital's name and ROHINI ID, the package rate and the document lists are **copied into the case when it is opened**. A later change in Settings never changes an open case. If you change a package rate, the tool names the cases still held at the old rate.
- **Authorisation clocks.** Each request (initial, enhancement or discharge) is paired with the first approval or denial on the same stage, and the elapsed time is rounded *up* to the minute. A request with no decision is timed against the current time and turns *overdue* once past its limit. A query is listed but does not stop the clock. Each request copies the limit in force when it was recorded, and whether the desk had confirmed it.
- **Document sets.** A pre-auth set and a final-bill set per case, ticked off as documents arrive. Each tick is an entry in the log. An empty list reads as "no list", never as "complete".
- **Reconciliation.** Billed, less deductions by reason heading, compared with approved; then approved, less received and TDS withheld, gives outstanding. Any part of billed − approved with no deduction reason on file is shown as **unexplained**. A case is "Settled" only when outstanding is nought, nothing is unexplained, and no query, deduction or denial is waiting on an answer. Overpayment is flagged. If the approved amount is below the package rate the case was opened at, it says by how much.
- **Reply clock.** Each query, deduction and denial is due a fixed number of days after it was raised, using the days you set. With no days set it shows "no deadline", never "on time".
- **Receivables aging.** By insurer or by TPA, in 0–30, 31–60, 61–90, 91–120 and over-120-day bands from the date the claim was submitted. Every case lands in exactly one place: aged, *billed but not submitted*, *no final bill yet*, or settled (counted, not shown). Denied claims are listed apart and not counted as owed. Names are matched with case, spaces and punctuation ignored, so "Medi Assist", "MediAssist" and "medi-assist." count as one payer, with every spelling shown. Look-alikes such as "Star Health" and "Star Health Insurance" are kept apart but placed side by side. An overpaid claim shows on its own row and is never netted against what the payer owes on its other claims. A past *as of* date counts only what had happened by the end of that day. CSV export.
- **Desk view.** Overdue clocks first, then overdue replies, then running clocks, open queries and missing documents.

## The ways it could mislead you, and what it does about each

| Risk | Defence | Test |
| --- | --- | --- |
| A short payment that reads as "settled" | Unexplained remainder shown; never "Settled" while billed − approved − reasons ≠ 0, or an issue is unanswered | `TestUnexplainedDeductionIsNeverSettled`, `TestDeductionsAboveTheGapAreFlagged`, `TestOverpaymentIsFlagged` |
| A claim that drops out of the receivables total | Every case lands in exactly one bucket; amounts state their basis (approved or bill) | `TestEveryCaseLandsInExactlyOnePlace`, `TestDenialIsNotCountedAsOwed` |
| A false "within time" on the 1-hour or 3-hour clock | Pending timed against now; ceil to the minute; a query is not a decision; limit snapshotted, also through corrections; unconfirmed limits marked and printed DRAFT | `TestTimer*`, `TestQueryDoesNotStopTheClock`, `TestLimitIsSnapshotAtRequest`, `TestCorrectionKeepsTheOriginalSnapshot` |
| One payer typed two ways | Loose key, spellings and look-alikes shown | `TestPayerSpellingsGroupTogether` |
| A typed amount read as another number | Integer paise; commas accepted only in Indian or international grouping; more than two decimals refused; round trip tested | `money_test.go` |
| History rewritten | Append-only log: no edit or delete route; corrections and voids are new entries; a late correction gives the same totals | `TestLateCorrectionGivesSameTotalsAsInOrder`, `TestCorrectionRules`, `TestNoEditOrDeleteRoute` |
| A deadline or document check that reassures falsely | "no deadline" and "no list" states; settings changes do not reach old entries | `TestNoReplyDaysSaysNoDeadline`, `TestDocumentSetAgainstItsOwnSnapshot` |

## Who it's for

Small hospitals, nursing homes, eye-care, dental and specialty clinics in India that run cashless cases through insurers and TPAs, especially the ones where the billing clerk is the cashless desk.

## The named rules it implements

| Rule | What the tool does with it | Source (looked up) |
| --- | --- | --- |
| IRDAI Master Circular on Health Insurance Business (May 2024): decision on a cashless pre-authorisation within **1 hour** of the request, in force from 31 July 2024 | Default 60-minute limit on initial requests; **unconfirmed until the desk ticks it** | Press report, Upstox: <https://upstox.com/news/personal-finance/insurance/how-long-does-cashless-health-insurance-claim-authorisation-take-latest-irdai-rules-and-data/article-185553> (checked 22 Dec 2026) |
| Same circular: final authorisation within **3 hours** of the discharge request | Default 180-minute limit on discharge requests; unconfirmed until ticked | Press report, Tribune India: <https://tribuneindia.com/news/irdai-sets-three-hour-limit-to-settle-cashless-health-claims-626490> (checked 22 Dec 2026) |
| ROHINI, the Registry of Hospitals in the Network of Insurance, kept by the Insurance Information Bureau of India | Stores the hospital's ID as typed and prints it on every case; no format check | GS1 India, <https://www.gs1india.org/rohini>; Banking Frontiers, <https://bankingfrontiers.com/rohini-a-registry-of-hospitals/> (looked up 29 Dec 2026) |
| PPN and other package rates | Your own agreed rates, typed in, copied into each case; none shipped | Your agreement with the network |

The circular itself was **not** opened by this tool's builders. The two limits are from press reports, and the tool says so in its interface. Not ruled on, and so not in the tool: any time limit for enhancement requests, whether a query pauses the insurer's clock, the insurer's deadline to settle a claim, ROHINI registration rules, and TDS rates. The reply deadline, the aging bands, the document lists and the deduction headings are this tool's own conventions or your settings. They do not come from any regulation.

## Install and run

```sh
go build -o cashless-desk .
./cashless-desk -addr 127.0.0.1:8080 -data ./cashless-pre-auth-desk-insurance-data.json
```

Open the address it prints. Go 1.25+, standard library only. Tests: `go test ./...`.

Times are India Standard Time. "When it happened" is typed by you, or left empty to mean the moment you save. "Recorded" is this computer's clock and cannot be typed. An event time more than five minutes in the future is refused.

## Your data

Everything is in the one JSON file named by `-data`. It is written atomically and created with mode `0600`, so only the user account that runs the tool (and an administrator of the machine) can read it. It holds patient references, policy and claim numbers and claim amounts: keep it where your patient records are kept, and back it up by copying it. A damaged, cut-off or empty file, or a JSON file that is not this desk's ledger, is refused at startup with a message and left unchanged, and is never opened as an empty desk. Nothing is sent anywhere, and no identifier appears in a log line or an exported file name. The desk answers only to an IP address or `localhost`, and takes changes only as JSON, so another web page cannot read it or add an entry to its log.

## Scope and accuracy: what it does not do

- It does not contact any insurer, TPA, portal or government system, and does not file anything.
- It does not produce any prescribed form. The document lists are working checklists you edit.
- It holds no time limit for enhancements and no settlement deadline. It does not work out TDS.
- It does not check a ROHINI ID, a policy or a package rate against anything.
- One computer, one desk: there is no sync between machines.
- The worked example on the docs page is made up. The tool starts empty.

## License

MIT. See `LICENSE`.
