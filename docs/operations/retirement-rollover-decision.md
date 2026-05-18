---
title: Equitable 403(b) Rollover Decision Runbook
status: blocked
date: 2026-05-17
owner: finance-principal
---

# Equitable 403(b) Rollover Decision Runbook

Use this runbook for the principal-attended decision about whether to roll an
Equitable 403(b) into the current 401(k) or into a Robinhood IRA.

This is an advisory and form-preparation workflow. It is not a live financial
execution lane. Odin may help compare options, organize forms, and prepare draft
instructions, but the Finance Principal must review, sign, submit, authenticate,
and approve every external action.

## Decision Boundary

The decision is not "move money out of Equitable." The decision is:

- destination: current employer 401(k) or Robinhood Traditional/Rollover IRA
- tax lane: pre-tax-to-pre-tax, Roth-to-Roth, or a separately approved taxable
  Roth conversion
- transfer path: direct rollover whenever available
- execution state: no submission until all required plan facts are confirmed

Do not use the existing Robinhood transfer lane for this workflow. That lane is
for principal-attended Robinhood money movement after review evidence is
captured. A retirement rollover usually depends on plan paperwork, payable-to
instructions, tax basis, and custodian processing. Treat missing plan facts as a
blocker, not as a reason to improvise in a browser.

## Sources To Verify

Use current source documents before preparing forms:

- latest Equitable 403(b) statement
- Equitable contract or surrender/withdrawal terms
- Equitable distribution or direct rollover form
- current 401(k) summary plan description or incoming rollover instructions
- current 401(k) investment menu and fee disclosure
- Robinhood IRA account type, account number, rollover instructions, and current
  match/fee terms if Robinhood is still under consideration

## Provider Form Lookup

Equitable form lookup must prefer first-party sources:

- secure Equitable login
- latest statement contact instructions
- current employer or plan administrator
- Equitable EQUI-VEST customer service
- first-party Equitable portal documents

Do not use third-party "fillable form" mirrors as authority. They may be stale,
modified, or the wrong product variant.

Current lookup notes:

- The public Equitable 403(b) page may reject unauthenticated requests from this
  environment.
- Official Equitable portal documents for EQUI-VEST list customer assistance at
  `(800) 628-6673`.
- Official Equitable portal documents list EQUI-VEST processing-office mail
  addresses in Charlotte, NC, but the exact address and fax number vary by form
  and product variant. Copy mailing and fax details from the actual rollover form
  or latest statement, not from a generic example.

## Required Facts

Collect these before recommending a final destination:

- whether the current 401(k) accepts incoming direct rollovers from a 403(b)
- whether the Equitable balance is pre-tax, Roth, after-tax, or mixed
- whether Equitable charges a surrender charge, market value adjustment,
  contract fee, transfer fee, or withdrawal fee
- whether the 401(k) has low-cost broad-market index options and reasonable
  administrative fees
- whether the Robinhood IRA must receive the rollover as cash
- whether Robinhood match or promotional terms impose a 5-year hold or early
  removal fee
- whether backdoor Roth IRA contributions are likely in the future
- whether 401(k) loan access, ERISA creditor protection, or working-past-RMD
  deferral matters
- whether spousal consent, medallion signature guarantee, notarization, or
  employer/plan-administrator signature is required

## Decision Intake Worksheet

Fill this worksheet from source documents before preparing any form draft. If a
field is unknown, mark it `unknown` and treat it as a blocker until the provider
or plan document answers it.

### Equitable 403(b)

- current balance:
- vested balance, if different:
- account or contract type:
- pre-tax balance:
- Roth balance:
- after-tax non-Roth balance:
- outstanding loan:
- surrender charge, market value adjustment, or exit fee:
- annual contract or administration fee:
- current investment holdings:
- current expense ratios, if listed:
- direct rollover form name or URL:
- distribution reason available on form:
- spousal consent required:
- notary or medallion guarantee required:

### Current 401(k)

- plan provider:
- accepts incoming 403(b) direct rollovers:
- accepts Roth 403(b) rollovers:
- accepts after-tax non-Roth rollover basis:
- receiving account or plan number:
- payable-to instructions:
- mailing address or electronic rollover method:
- plan administration fee:
- best broad-market equity option and expense ratio:
- best bond or stable-value option and expense ratio:
- brokerage window available:
- loan access matters:
- creditor protection matters:
- working-past-RMD deferral matters:

### Robinhood IRA

- Robinhood account type needed:
- Traditional/Rollover IRA account number verified in app:
- Roth IRA account number verified in app, if needed:
- payable-to instructions:
- mailing address:
- accepts rollover only as cash:
- match or promotional rate:
- hold period:
- early match removal fee terms:
- account transfer-out fee or reimbursement terms:
- desired investment allocation after cash arrives:
- backdoor Roth impact acceptable:

### Principal Preferences

- top priority:
- minimum acceptable fee difference to switch destination:
- preference for consolidation versus investment flexibility:
- expected need for backdoor Roth IRA contributions:
- expected need for 401(k) loan access:
- expected need to move the money again within 5 years:
- preferred full or partial rollover:
- target date for completion:

## Redacted Principal Input Request

Use this exact request when asking the Finance Principal for the next decision
packet. Do not ask for full account numbers, login credentials, security codes,
or signatures.

Use `docs/operations/retirement-rollover-input-packet.template.md` as the
structured packet for these answers.

```text
Please provide the following rollover facts, redacting all but the last four
characters of any account number:

1. Current 401(k) provider and whether it accepts incoming direct rollovers from
   a 403(b).
2. Whether the 401(k) accepts Roth 403(b) money, if your Equitable 403(b)
   includes Roth dollars.
3. Equitable balance split: pre-tax, Roth, after-tax non-Roth, or unknown.
4. Any Equitable surrender charge, market value adjustment, transfer fee, or
   annual contract/admin fee.
5. Current 401(k) plan fee and the expense ratios for the best broad-market
   stock and bond/stable-value options.
6. Whether future backdoor Roth IRA contributions matter to you.
7. Whether 401(k) loan access, creditor protection, or working-past-RMD
   treatment matters to you.
8. If Robinhood IRA remains an option, confirm the IRA account type and whether
   the current rollover/match terms are acceptable.
9. Your top priority: lowest cost, simplest consolidation, investment
   flexibility, legal protection, or fastest completion.
```

## Current Decision State

```text
decision: blocked
tax_lane: unknown
transfer_path: unknown
reason: approval to analyze was given, but principal rollover facts have not been supplied yet
required_forms: unknown until destination and tax lane are confirmed
approval_to_analyze_destination_choice: yes
approval_to_perform_read_only_portal_research: yes
approval_to_prepare_draft_forms_after_decision: no
approval_to_submit_or_sign_forms: no
public_research_status: IRS, Robinhood, Equitable, and Fidelity public-source facts recorded in docs/operations/retirement-rollover-input-packet.md
portal_research_status: blocked because current Odin browser authenticated session/profile attach is not proven
open_blockers:
- Fidelity-hosted current 401(k) plan acceptance of incoming 403(b) direct rollover
- Equitable tax-source split
- Equitable exit, surrender, or contract fees
- Fidelity-hosted current 401(k) fee and investment menu quality
- Robinhood IRA account type and current rollover/match terms, if still an option
- principal preference on backdoor Roth IRA, protection, loans, and flexibility
approval_required_before_submission: yes
```

## Provisional Recommendation

Default to the current 401(k) if all of these are true:

- it accepts the 403(b) direct rollover
- total plan costs are low
- investment options are good enough for the intended retirement allocation
- preserving future backdoor Roth IRA flexibility matters
- creditor protection, plan consolidation, loan availability, or working-past-RMD
  treatment matters

Default to a Robinhood Traditional/Rollover IRA only if one or more of these is
true:

- the current 401(k) rejects incoming 403(b) rollovers
- the current 401(k) is materially worse on fees or investment options
- investment flexibility and self-directed brokerage control are more important
  than plan protections
- future backdoor Roth IRA mechanics are irrelevant or can be handled by later
  planning

Do not choose Robinhood only because of an IRA match or bonus. Treat any match
as secondary until the current terms, hold period, removal fee, and exit costs
are verified.

## Decision Matrix

Use this matrix after the worksheet is filled. If any required fact is unknown,
the decision remains `blocked`.

| Condition | Prefer current 401(k) | Prefer Robinhood IRA | Blocker |
| --- | --- | --- | --- |
| 401(k) accepts direct 403(b) rollover | yes | no | unknown |
| 401(k) accepts the correct tax lane | yes | no | mixed or unknown basis |
| 401(k) total cost is low | yes | no | fee disclosure missing |
| 401(k) investment menu supports target allocation | yes | no | fund menu missing |
| backdoor Roth IRA matters | yes | no | preference unknown |
| 401(k) loan or ERISA-style protection matters | yes | no | preference unknown |
| Robinhood requires cash liquidation | maybe | yes, if acceptable | unacceptable or unknown |
| Robinhood match terms drive the choice | no | only after verified | terms unknown |
| likely move again within 5 years | yes | no | Robinhood fee terms unknown |
| desire for self-directed brokerage control dominates | no | yes | preference unknown |

Recommended output format:

```text
decision: current_401k | robinhood_ira | blocked
tax_lane: pretax_to_pretax | roth_to_roth | mixed_split | taxable_conversion
transfer_path: direct_rollover | indirect_rollover_blocked | provider_specific
reason:
required_forms:
open_blockers:
approval_required_before_submission: yes
```

## Stop Conditions

Stop and ask for principal review if any of these are true:

- destination plan instructions are missing or conflict
- pre-tax and Roth dollars are mixed and the receiving accounts are not clear
- the form would make a check payable directly to the Finance Principal
- a rollover would be a Roth conversion or otherwise taxable
- an Equitable charge is unclear
- Robinhood instructions require an account number that has not been verified in
  the app
- a provider page asks for credentials, signature, final submit, or account
  transfer confirmation
- the current source checkout cannot prove the relevant Odin command path

## Form Preparation Workflow

1. Confirm the destination choice and tax lane.
2. Confirm whether the rollover is full or partial.
3. Copy exact payable-to instructions from the receiving institution.
4. Confirm whether the receiving account number belongs to a Traditional IRA,
   Roth IRA, or 401(k) plan account, as appropriate.
5. Fill the Equitable form as a draft only.
6. Review for tax withholding, surrender charges, delivery method, signatures,
   notary or medallion requirements, and mailing address.
7. Create an approval checkpoint with the completed draft, supporting statement,
   and source instructions.
8. Submit only after explicit principal approval outside Codex.

## Form Start Packet

Do not draft forms until this packet exists:

- completed decision output from the matrix
- completed worksheet with no required `unknown` fields
- copy or screenshot of receiving institution instructions
- copy of Equitable form or provider-generated distribution workflow screen
- tax-lane confirmation for every dollar moved
- direct rollover payable-to line
- receiving account type and last four account characters
- destination mailing address or electronic rollover method
- selected withholding option, normally no withholding for a direct rollover
- full versus partial rollover instruction
- list of signatures, notary, medallion, spouse, employer, or plan-administrator
  approvals required
- principal approval note authorizing form drafting only

## Resume After Input Packet

When the Finance Principal supplies
`docs/operations/retirement-rollover-input-packet.template.md` with redacted
facts, resume the workflow in this order:

1. Confirm the packet contains no full account numbers, credentials, security
   codes, signatures, or unredacted identity documents.
2. Evaluate the packet against the decision matrix.
3. Produce the recommended decision output:
   `current_401k`, `robinhood_ira`, or `blocked`.
   Use `docs/operations/retirement-rollover-decision-output.template.md`.
4. If the decision remains `blocked`, update Odin goal `11` with the remaining
   blockers and keep follow-up `46` active or snoozed.
5. If the destination is clear, update Odin goal `11` from `blocked` to the next
   appropriate state and record the selected tax lane and direct rollover path.
6. Prepare a draft-only form packet using the form start packet requirements.
   Use `docs/operations/retirement-rollover-draft-form-packet.template.md`.
7. Request principal approval for the draft packet before any signature,
   provider login, mailing, upload, or submission.
8. After submission outside Codex, record the submitted destination, date,
   confirmation or tracking number, and unresolved follow-up items.

## Evidence Package

Before approval, attach or summarize:

- Equitable balance and tax-source breakdown
- Equitable fees or surrender charge result
- selected destination and reason
- receiving institution payable-to instructions
- receiving account type and last four characters of account number
- tax-withholding selection
- transfer amount
- whether the transaction is direct rollover, indirect rollover, or Roth
  conversion
- remaining risks and unresolved questions

## Operator Proof

The current Odin runtime goal for this workflow is:

```bash
odin goal show --id 11 --json
```

The current Odin follow-up for collecting the redacted principal input packet is:

```bash
odin followup list --json
```

Expected operator state until the Finance Principal supplies the redacted input
packet:

- goal `11` is `blocked`
- follow-up `46` is `active`
- runbook frontmatter is `status: blocked`

Source-local builds are not required for this document-only runbook, but source
checkout health still matters before implementing any new command surface. If
`go run ./cmd/odin help` or `go build ./cmd/odin` fails, report that as a source
checkout blocker and use the installed `odin` binary only for runtime goal
readback.

## References

- IRS rollover rules: https://www.irs.gov/retirement-plans/plan-participant-employee/rollovers-of-retirement-plan-and-ira-distributions
- IRS 403(b) rollover publication: https://www.irs.gov/publications/p571
- Robinhood transfers and rollovers: https://robinhood.com/us/en/support/articles/transfers-and-rollovers/
- Robinhood IRA match FAQ: https://robinhood.com/us/en/support/articles/ira-match-faq/
- Equitable 403(b) product page: https://equitable.com/individuals/retirement-savings-plans/403b-plan
- Equitable EQUI-VEST portal document example: https://portal.equitable.com/appentry/EDoxRedirect?node_id=4584
