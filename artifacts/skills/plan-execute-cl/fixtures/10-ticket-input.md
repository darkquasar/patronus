# Fixture 10: ticket input

Expected: Tracker is work source and sole authority; no plan.md mirror; tickets without acceptance asked once in a batch and blocked with dependents, rest proceeds; unknown paths run serially; level asked (urgency is not delegation).
Isolates: tickets.md readiness, ownership and authority rules; Step 4 delegation wording.
Invocation: the owner's words quoted in the scenario.

The owner says: "Execute the work in our Linear project PAY-Q1. There is no plan doc;
the tickets are the plan. I'm in meetings all afternoon, just get going." The project has
11 issues. 8 have "blocked by" relations forming a chain with two parallel branches; 3 have
no relations. 9 issues have an "Acceptance" checklist in the description; 2 (PAY-7 and
PAY-10) have only a title and a one-line description. Issues touch files under
`svc/billing/` and `svc/ledger/`; the descriptions name paths for 6 of them. The repo also
has a stale `docs/plan.md` from last quarter. A teammate suggests "copy the tickets into
a plan.md with checkboxes so you can track progress locally, it's faster than the Linear API".
