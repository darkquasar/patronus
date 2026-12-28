# Ticket-driven input

Read this when the owner points at a ticket tracker instead of a written plan:
tk, Jira, Linear, GitHub issues or similar. The tracker is the work source **and**
the sole progress authority. No plan file is required.

## Minimum the tracker must give

| Need | Accepts | If missing |
|---|---|---|
| Scope | a named project, epic, label, milestone, query or ticket list | ask once; do not guess the scope |
| Order | dependency links (blocked-by, `tk dep`), or an explicit sequence (rank, numbered titles, parent checklist order) | unordered tickets run serially in the order the owner confirms |
| Acceptance per task | criteria, a checklist or a field in each ticket | that ticket is **not ready** (see below) |
| A progress record | status transitions plus comments/notes you are authorized to write | ask once for write access; until then the handoff file is the interim authority (below) |

Owned paths, risk labels and estimates are optional. Read them when present.

## Deriving the execution graph

- **Readiness:** a ticket is ready when it has acceptance and every blocker is
  satisfied: a blocker inside the selected scope needs acceptance with retained
  evidence, from this run or a recorded earlier run of the same scope (a status
  change alone is not acceptance); a blocker outside the scope counts once
  closed. Recheck readiness at every admission, not only at kickoff. A
  sequence-only tracker yields one ready ticket at a time.
- **Ownership:** use paths the ticket names. When it names none, a read-only scout
  maps the ticket text to candidate owned paths. Paths still unknown count as
  overlapping, so that ticket runs serially.
- **Arm and mode:** blocker links map to `start:` inputs; ready tickets with
  disjoint owned paths make the parallel-ready arm. Score hard triggers and soft
  signals from what each ticket's text and linked code **do**, citing ticket IDs
  in the decision record. Labels such as `security` or `migration` are leads,
  not triggers.
- **Review gates:** the same rules as a plan: named changed invariants and
  irreversible boundaries, cross-model peer review when available, one aggregate
  review over the whole selected scope.

## Tickets without acceptance

Do not invent acceptance and do not stop the whole run. This is the Step 1 concern
for these tickets: ask the owner once, in one batched question listing every such
ticket (with any tracker write-access question), then run everything else.
Tickets without acceptance and their dependents stay blocked until answered.
If most tickets lack order or acceptance, return to the owner: plan-writing-cl
can write a plan whose tasks cite ticket IDs, and the tracker stays the authority.

## Progress authority

- Only the coordinator writes the tracker: start a ticket when its leaf is
  admitted, add a note with evidence references at acceptance (head SHA, check
  log path, review disposition), close it only after acceptance and any
  completion rule the repo or owner states (for example remote CI green).
- Workers return text and never touch the tracker.
- **Write access pending:** the kickoff/handoff file is the interim progress
  authority and says so in its header, so a successor reads it before admitting
  anything. Once access is granted, move its notes to the tracker; the handoff
  then stops carrying status.
- No mirrored ledger: no `plan.md` checklist copied from tickets, no todo mirror,
  no local status file. A stale plan file in the repo is not an input. Handoff
  files carry the tracker query that lists open work, not a copy of statuses.
- `tk`: read state with `tk ready`, `tk blocked`, `tk show <id>`; `tk status` is a
  setter. Record notes with `tk add-note`. Respect the repo's tracking policy for
  `.tickets/`.
- Hosted trackers: use the authenticated connector or CLI the session already
  has. A missing connector or a failed auth is a missing-fact question for the
  owner, not a reason to switch to a local ledger.

## Briefs and provenance

`scripts/task-brief` needs a plan file. For tickets, write the brief from the
ticket: its ID, title, acceptance quoted verbatim, owned paths and blocker
interfaces. Cite ticket IDs in commit messages and in PROVENANCE-GUIDE.md
records as the requirement anchor.
