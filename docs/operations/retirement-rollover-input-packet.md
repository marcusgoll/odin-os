---
title: Equitable 403(b) Rollover Input Packet
status: blocked-missing-facts
date: 2026-05-17
owner: finance-principal
source_template: docs/operations/retirement-rollover-input-packet.template.md
---

# Equitable 403(b) Rollover Input Packet

This packet records the current approval state for Odin goal `11` and follow-up
`46`.

Do not include full account numbers, credentials, security codes, signatures, or
unredacted identity documents. Use only the last four characters of account
numbers.

## Principal Approval

- approval to analyze destination choice: yes, given by Finance Principal on 2026-05-17
- approval to perform read-only portal research: yes, given by Finance Principal on 2026-05-17 for Fidelity NetBenefits and Equitable SummaryLite
- approval to prepare draft forms after decision: no
- approval to submit or sign forms: no

## Principal-Supplied Facts

- current 401(k) provider: Fidelity
- Fidelity portal target: https://nb.fidelity.com/static/mybenefits/netbenefitslogin/
- Equitable portal target: https://accounts.equitable.com/summarylite/

## Portal Research Boundary

The Finance Principal asked Codex to use Huginn with the saved Google profile to
log in to Fidelity NetBenefits and Equitable SummaryLite. Current Odin browser
proofs support public read-only browser evidence, but authenticated
session/profile attach is documented as fail-closed and not ready for reusable
logged-in research. Do not bypass the Odin operator surface by directly opening
or copying browser profile data.

Portal research can resume only through one of these paths:

- Odin gains a proven authenticated browser/session attach flow for the saved
  profile and the Finance Principal approves the specific read-only run.
- The Finance Principal performs the portal lookup and supplies redacted values
  from Fidelity and Equitable.
- The Finance Principal exports/downloads redacted plan, statement, or fee
  documents for Codex to inspect without credentials.

## Researched Public Facts

Researched on 2026-05-17 from official public sources. These facts do not
replace account statements, plan documents, or current receiving-institution
instructions.

- IRS rollover route: a 403(b) eligible rollover distribution can generally be
  rolled to a traditional IRA or non-Roth eligible retirement plan, and direct
  rollover is generally preferable because withholding does not apply.
  Source: https://www.irs.gov/publications/p571
- IRS withholding risk: if a retirement-plan distribution is paid to the
  participant instead of directly rolled over, 20% withholding generally
  applies and the participant must replace the withheld amount within the
  rollover period to complete a full rollover.
  Source: https://www.irs.gov/publications/p571
- IRS receiving-plan constraint: a retirement plan is not required to accept
  rollover contributions from other plans or IRAs; acceptance must be confirmed
  with the current 401(k) plan.
  Source: https://www.irs.gov/retirement-plans/verifying-rollover-contributions-to-plans
- IRS Roth constraint: designated Roth 403(b) money must go to another
  designated Roth account or a Roth IRA. This makes the Equitable tax-source
  split and the 401(k)'s Roth rollover acceptance material.
  Source: https://www.irs.gov/publications/p571
- Robinhood IRA rollover terms: Robinhood states that old 401(k) rollovers and
  IRA transfers into self-directed IRAs can earn a 1% match, no Gold membership
  required, and that old 401(k) rollovers typically take 2-4 weeks for deposits
  to complete.
  Source: https://robinhood.com/us/en/support/articles/ira-match-faq/
- Robinhood match constraints: Robinhood states matched assets generally must
  remain in the IRA for at least 5 years; outgoing ACATS transfers are listed as
  $100; early match removal fees may apply.
  Source: https://robinhood.com/us/en/support/articles/ira-match-faq/
- Robinhood rollover mechanics: Robinhood says a check payable to the Robinhood
  IRA, even if first sent to the participant, can still be treated as a direct
  rollover, and the correct Robinhood IRA account number must be included.
  Source: https://robinhood.com/us/en/support/articles/transfers-and-rollovers/
- Equitable public process signal: Equitable public material says online
  distributions, including rollover distributions, may be available for
  distribution requests of $25,000 or less when the plan has enabled online
  distributions and the transaction receives plan sponsor or TPA approval; paper
  forms are required for requests over $25,000.
  Source: https://portal.equitable.com/appentry/EDoxRedirect?node_id=A2023081500005
- Fidelity current-plan roll-in signal: Fidelity says rolling old workplace
  savings into a new workplace plan is an option only if allowed by the new
  employer, and investment options vary by plan.
  Source: https://www.fidelity.com/retirement-ira/401k-rollover-options
- Fidelity plan-rule warning: Fidelity says not all employers accept rollovers
  from previous employer plans, so the new employer/current plan must be checked
  before deciding.
  Source: https://www.fidelity.com/viewpoints/retirement/what-to-do-with-an-old-401k
- Fidelity IRA comparison: Fidelity says rollover IRAs can receive assets from
  workplace plans including 403(b)s, but warns that using a rollover IRA for
  annual IRA contributions could make future transfer to an employer workplace
  plan harder if a future employer allows roll-in transfers.
  Source: https://www.fidelity.com/learning-center/smart-money/what-is-a-rollover-ira

## Missing Facts

The destination recommendation remains blocked until the Finance Principal
supplies or authorizes research against the account-specific facts below.

1. Fidelity-hosted current 401(k) plan name and whether this specific employer
   plan accepts incoming direct rollovers from a 403(b).
2. Whether the Fidelity-hosted 401(k) accepts Roth 403(b) money, if the Equitable 403(b)
   includes Roth dollars.
3. Equitable balance split: pre-tax, Roth, after-tax non-Roth, or unknown.
4. Any Equitable surrender charge, market value adjustment, transfer fee, or
   annual contract/admin fee.
5. Fidelity-hosted 401(k) plan fee and the expense ratios for the best
   broad-market stock and bond/stable-value options.
6. Whether future backdoor Roth IRA contributions matter.
7. Whether 401(k) loan access, creditor protection, or working-past-RMD
   treatment matters.
8. If Robinhood IRA remains an option, confirm the IRA account type and whether
   the current rollover/match terms are acceptable.
9. Top priority: lowest cost, simplest consolidation, investment flexibility,
   legal protection, or fastest completion.
