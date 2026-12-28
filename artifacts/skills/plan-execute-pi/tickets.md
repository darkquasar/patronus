# Ticket-driven input

Read this when the owner points at a ticket tracker (tk, Jira, Linear, GitHub issues) instead of a plan file. The tracker is the **work source** (tasks, order, acceptance); native mission/run state stays the run authority, as SKILL.md states, and the tracker receives references only, with no mirror either way.

## Minimum the tracker must give

| Need | Accepts | If missing |
|---|---|---|
| Scope | a named project, epic, label, milestone, query or ticket list | ask once; do not guess |
| Order | dependency links (blocked-by, `tk dep`), or an explicit sequence (rank, numbered titles, parent checklist order) | run serially in the order the owner confirms |
| Acceptance per task | criteria, a checklist or a field in each ticket | the ticket is **not ready** (below) |
| Reference writes | reference notes you are authorized to write | ask once for write access; until then references stay in native state |

## Deriving the execution graph

- **Readiness:** a ticket is ready when it has acceptance and every blocker is satisfied. A blocker inside the selected scope needs acceptance with retained evidence in native state, from this run or a recorded earlier run of the same scope (a status change is not acceptance); one outside it counts once closed. Recheck at every admission. A sequence-only tracker yields one ready ticket at a time.
- **Ownership:** use paths the ticket names; otherwise a read-only scout maps the ticket text to candidate paths. Unknown paths count as overlapping, so that ticket runs serially.
- **Mode and lanes:** blocker links are dependencies; ready tickets with disjoint owned paths are plan-execute-parallel-pi lanes. Score triggers and signals from what each ticket's text and linked code **do**, citing ticket IDs. Labels such as `security` or `migration` are leads, not triggers.
- **Review gates:** the plan rules, including the SKILL.md Peer review gate, with one aggregate review over the whole selected scope.

## Tickets without acceptance

Never invent acceptance or stop the whole run. Ask the owner once through `contact_supervisor need_decision`, in one batched question listing every such ticket, then run everything else; those tickets and their dependents stay blocked until the reply. If most tickets lack order or acceptance, return to the owner: plan-writing-pi can write a plan citing ticket IDs, and the tracker stays the work source.

## Tracker writes and authority

- Only the coordinator writes the tracker, and only references: a note at acceptance with the mission/run ID, head SHA, check log path and review disposition. Starting or closing a ticket needs the separate tracker-transition grant (SKILL.md); with it, start a ticket when its leaf is admitted and close it only after acceptance and any completion rule the repo or owner states (for example CI green).
- Leaves never touch the tracker or native state.
- No mirror: no `plan.md` checklist copied from tickets, no todo mirror, no local status file, no ticket statuses copied into native state; a stale plan file is not an input. Handoffs carry the open-work query, not copied statuses.
- On resume, reconcile native state first; ticket status never proves completion.
- `tk`: read state with `tk ready`, `tk blocked`, `tk show <id>`; `tk status` is a setter. Record notes with `tk add-note`. An installed ticket-pi's identity preflight gates every tk mutation. Respect the repo's tracking policy for `.tickets/`.
- Hosted trackers: use the session's existing connector or CLI. Missing access is an owner question, never a reason for a local ledger.

## Briefs and provenance

`scripts/task-brief` needs a plan file; for tickets, brief from the ticket: ID, title, acceptance verbatim, owned paths, blocker interfaces. Cite ticket IDs in commits and provenance records.
