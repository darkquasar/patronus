# Ticket-driven input

Read this when the owner points at a ticket tracker (tk, Jira, Linear, GitHub issues) instead of a plan file. The tracker is the **work source**: tasks, order and acceptance. Native mission/run state stays the run authority; the tracker receives references only (mission/run IDs, heads, check logs), with no mirror either way.

## Minimum the tracker must give

| Need | Accepts | If missing |
|---|---|---|
| Scope | a named project, epic, label, milestone, query or ticket list | ask once; do not guess the scope |
| Order | dependency links (blocked-by, `tk dep`), or an explicit sequence (rank, numbered titles, parent checklist order) | unordered tickets run serially in the order the owner confirms |
| Acceptance per task | criteria, a checklist or a field in each ticket | the ticket is **not ready** (below) |
| Reference writes | reference notes you are authorized to write | ask once for write access; until then references stay in native state |

## Deriving the execution graph

- **Readiness:** a ticket is ready when it has acceptance and every blocker is satisfied: a blocker inside the selected scope counts when it was accepted with retained evidence in native state for this run or a recorded earlier run of the same scope (a status change is not acceptance); a blocker outside it counts when closed. Recheck readiness at every admission, not only at kickoff. A sequence-only tracker yields one ready ticket at a time.
- **Ownership:** use paths the ticket names. Otherwise a read-only scout maps the ticket text to candidate paths; unknown paths count as overlapping, so that ticket runs serially.
- **Mode and lanes:** blocker links are dependencies; ready tickets with disjoint owned paths are independent lanes for plan-execute-parallel-pi. Score triggers and signals from what each ticket's text and linked code **do**, citing ticket IDs in the mode record. Labels such as `security` or `migration` are leads, not triggers.
- **Review gates:** the same rules as a plan: named changed invariants and irreversible boundaries, cross-model peer review when available ([peer-review.md](peer-review.md)), one aggregate review over the whole selected scope.

## Tickets without acceptance

Do not invent acceptance or stop the whole run. Ask the owner once through `contact_supervisor need_decision`, in one batched question listing every such ticket, then run everything else. They and their dependents stay blocked until the reply. If most tickets lack order or acceptance, return to the owner: plan-writing-pi can write a plan citing ticket IDs, and the tracker stays the work source.

## Tracker writes and authority

- Only the coordinator writes the tracker, and only references: a note at acceptance with the mission/run ID, head SHA, check log path and review disposition. Starting or closing a ticket changes team-visible status and needs a separate explicit tracker-transition grant; with it, start a ticket when its leaf is admitted and close it only after acceptance and any completion rule the repo or owner states (for example CI green).
- Leaves never touch the tracker or native state.
- No mirror: no `plan.md` checklist copied from tickets, no todo mirror, no local status file, and no ticket statuses copied into native state. A stale plan file in the repo is not an input. Handoffs carry the tracker query that lists open work, not a copy of statuses.
- On resume, reconcile native state first; ticket status never proves completion.
- `tk`: read state with `tk ready`, `tk blocked`, `tk show <id>`; `tk status` is a setter. Record notes with `tk add-note`. When ticket-pi is installed, its delivered identity preflight gates every tk mutation. Respect the repo's tracking policy for `.tickets/`.
- Hosted trackers: use the connector or CLI the session already has. Missing access is a question for the owner, not a reason to switch to a local ledger.

## Briefs and provenance

`scripts/task-brief` needs a plan file; for tickets, brief from the ticket: ID, title, acceptance verbatim, owned paths, blocker interfaces. Cite ticket IDs in commits and provenance records.
