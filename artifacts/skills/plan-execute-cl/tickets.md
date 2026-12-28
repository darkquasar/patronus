# Ticket-driven input

Read this when the owner points at a ticket tracker (tk, Jira, Linear, GitHub
issues or similar) instead of a written plan. The tracker is the work source **and**
the sole progress authority; no plan file is needed.

## Minimum the tracker must give

| Need | Accepts | If missing |
|---|---|---|
| Scope | a named project, epic, label, milestone, query or ticket list | ask once; do not guess |
| Order | dependency links (blocked-by, `tk dep`) or an explicit sequence (rank, numbered titles, parent checklist order) | run serially in the order the owner confirms |
| Acceptance per task | criteria, a checklist or a field in each ticket | that ticket is **not ready** (below) |
| A progress record | status transitions plus notes you are authorized to write | ask once for write access; meanwhile the handoff file is the interim authority |

Owned paths, risk labels and estimates are optional; read them when present.

## Deriving the execution graph

- **Readiness:** a ticket is ready when it has acceptance and every blocker is
  satisfied. A blocker inside the selected scope needs acceptance with retained
  evidence, from this run or a recorded earlier run of the same scope (a status
  change alone is not acceptance); one outside the scope counts once closed.
  Recheck at every admission. A sequence-only tracker yields one ready ticket at a
  time.
- **Ownership:** use paths the ticket names; otherwise a read-only scout maps the
  ticket text to candidate paths. Paths still unknown count as overlapping, so
  that ticket runs serially.
- **Arm and mode:** blocker links map to `start:` inputs; ready tickets with
  disjoint owned paths make the parallel-ready arm. Score triggers and signals from
  what each ticket's text and linked code **do**, citing ticket IDs. Labels such as
  `security` or `migration` are leads, not triggers.
- **Review gates:** the plan rules, with one aggregate review over the whole
  selected scope.

## Tickets without acceptance

Never invent acceptance or stop the whole run. Ask the owner once, in one
batched question listing every such ticket (with any write-access question), then
run everything else; those tickets and their dependents stay blocked until
answered. If most tickets lack order or acceptance, return to the owner:
plan-writing-cl can write a plan whose tasks cite ticket IDs, and the tracker stays
the authority.

## Progress authority

- Only the coordinator writes the tracker: start a ticket when its leaf is
  admitted, add a note with evidence references at acceptance (head SHA, check
  log path, review disposition), and close it only after acceptance and any
  completion rule the repo or owner states (for example remote CI green). Workers
  never touch it.
- **Write access pending:** the kickoff/handoff file is the interim authority and
  says so in its header, so a successor reads it first. Once access is granted,
  move its notes to the tracker; the handoff then stops carrying status.
- No mirrored ledger: no `plan.md` checklist copied from tickets, no todo mirror,
  no local status file; a stale plan file is not an input. Handoffs carry the
  open-work query, not copied statuses.
- `tk`: read with `tk ready`, `tk blocked`, `tk show <id>` (`tk status` is a
  setter); record notes with `tk add-note`; respect the repo's `.tickets/` policy.
- Hosted trackers: use the session's existing connector or CLI. A missing connector
  or failed auth is a missing-fact question for the owner, never a reason for a
  local ledger.

## Briefs and provenance

`scripts/task-brief` needs a plan file. For tickets, write the brief from the
ticket: ID, title, acceptance quoted verbatim, owned paths and blocker interfaces.
Cite ticket IDs in commit messages and PROVENANCE-GUIDE.md records.
