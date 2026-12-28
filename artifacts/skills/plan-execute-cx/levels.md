# Execution levels, guardrails and the L2 relay (Codex)

Read this before recommending a level, before any unattended run, and when a
coordinator nears its handoff line. Codex facts were checked against codex-cli
0.167.0 help. **L2 check:** confirm that `codex exec --help` lists `--json` and
`-o` and that `command -v tmux` succeeds; record `codex --version`. Anything
missing means L2 is unavailable: recommend L1 with manual handoffs instead.

## Recommend the level

Estimate this coordinator's context, replacing defaults with numbers measured on
this repo (prior runs' `turn.completed` usage, or the first task). Count writer
steps, not tasks: a task expected to exceed the writer target is several steps.

```
40k base + 15k per writer step (brief, short report, inspection, progress note)
  + 8k per peer review + 30k per review/correction cycle
```

- **L1** when the estimate fits under the handoff line, or the owner is present
  and at most one manual handoff is expected.
- **L2** when two or more handoffs are expected, or one falls in an unattended run,
  and the L2 check passes; propose a handoff cap of expected handoffs plus one, at
  least 4. When L2 is unavailable, recommend L1 with manual handoffs and say why.
- If the sandbox or approval policy would stall an unattended run, say so; changing
  them is the owner's choice.

```
Level recommendation: L2
Size: 20 writer steps, 3 review cycles, peer review per task end: ~550k vs 340k, 2 handoffs
Why: at L1 the run stops at the first handoff with nobody to start the successor
Settings: sandbox workspace-write, approval_policy never, handoff cap 4, writer
  target 150k, 2 lanes, disk floor 20 GiB, Claude peer review per task end (available)
Reply "L1" or "L2", with any setting change. Waiting.
```

## Guardrails for both levels

| Setting | Default | Notes |
|---|---|---|
| Coordinator handoff line | `model_auto_compact_token_limit` minus 60k | when that limit is unset, the owner's number, else 140k |
| Writer brief target | "aim under ~150k tokens" | at ~60% of target with work left: commit what is green or save a WIP patch, write the handoff note, return PARTIAL |
| Writer nudge / stop | nudge at ~180k (`send_input`), stop at ~250k (`close_agent`) | before admission, confirm the session exposes both tools, else bind nudge and stop to the messaging and interrupt controls it does expose; after a stop, verify the writer settled; keep the brief target well below the stop; preserve partial evidence |
| Native threads | `agents.max_concurrent_threads_per_session` (default 6), `agents.max_depth` (default 1) | scouts, writers and review-runners share the limit; leaves cannot spawn |
| Building lanes | 2 at most; 1 heavy job (full suite, integration build) at a time | serialize heavy jobs under one lock (`flock`); read-only reviews may run in parallel |
| Disk floor | larger of 15% free or 20 GiB | check before each launch and before composed checks; clean only caches this run created, under the lock |
| Test runs | always under `timeout` | a hung test holding the lock stalls every lane |
| Sandbox and approvals | the master's own `-s` or narrower, never broader, and `-c approval_policy="never"` | execution failures return to the model instead of waiting on a prompt; subagents inherit both; `danger-full-access` only when the owner names it, in a container or VM running as non-root; a denied action blocks its lane and becomes an owner item |
| Handoff cap M (L2) | 4 coordinator handoffs | master relays do not count; raising M is an owner decision |
| Active coordinators | exactly 1 | the master launches the next only after the previous process ended |

- **In sdd and parallel-ready runs (writer modes) coordinators delegate all task
  work** and read short reports (about 30 lines), `git status`/`git log` and
  check-log tails, not source or long logs. In serial lead mode the coordinator
  implements, but still reads only short check output. The L2 master stays thin.
- **Exit codes:** `cmd > log 2>&1; echo "EXIT $?" >> log`; read the `EXIT` line,
  never infer green from text. Wait with `wait_agent`, a result file or a lock,
  never `pgrep -f` on a pattern that matches the waiting shell itself.
- **Make first steps hard:** name a required step as step 1 and require it in the
  report. Leaves never contact the master.
- **L1 handoff:** at the handoff line, settle workers, record results in the
  progress authority, write a kickoff file (schema below) and give the owner the
  one-line command to start the successor. Do not launch it yourself.

## L2 roles

- **Master:** a Codex session that does no task work and reads only kickoff and
  handoff files, the progress authority's summary and output tails. At ~200k tokens
  it writes a master kickoff (active coordinator, run directory), launches its
  successor master the same way as a coordinator, and stops.
- **Coordinator N:** runs this skill at L1 over the next ready work, inheriting the
  whole-plan arm/mode record from its kickoff, and never launches its successor. At
  its handoff line it stops admitting, settles workers, records results, writes
  `kickoff-<N+1>.md`, ends with `HANDOFF kickoff-<N+1> ready` and exits; at handoff
  k = M it writes `final.md` instead. Whoever accepts the last task runs the one
  aggregate review. No message reaches a running session, so before each admission
  it re-reads `<run-dir>/overrides.md` and checks for `<run-dir>/STOP`.
- **Owner questions** become open items in the progress authority and the
  coordinator's last message; unblocked work continues. A question blocking all
  remaining work ends the coordinator through a normal handoff.

## L2 launch and watch (Codex)

1. In a run directory outside the checkout (kickoffs, logs, `overrides.md`, the
   `STOP` location), write `kickoff-<N>.md` and `c<N>.sh`, then start it detached:
   `tmux new-session -d -s <run>-c<N> "sh <run-dir>/c<N>.sh"`. The child writes
   its kickoff and report in the run directory, so `--add-dir` grants exactly that
   directory; it must lie within the owner-approved writable scope.

```
codex exec -C <root> -s <sandbox> --add-dir <run-dir> -c approval_policy="never" \
  --json -o <run-dir>/c<N>-last.md \
  "Read <run-dir>/kickoff-<N>.md and follow it. You are coordinator <N>, handoff <k> of <M>." \
  < /dev/null > <run-dir>/c<N>.jsonl 2> <run-dir>/c<N>.err
echo "EXIT $?" > <run-dir>/c<N>.exit
```

2. Watch with one bounded poll, re-run while work remains:
   `timeout 50m sh -c 'until [ -e <run-dir>/c<N>.exit ]; do sleep 300; done'`,
   or a `notify` program on agent-turn-complete (JSON argument) that touches a marker.
3. On every wake or poll timeout, read `c<N>.exit` (if present), `c<N>-last.md`,
   the last `turn.completed` usage in `c<N>.jsonl` and the run directory, then take
   the first case that matches, in this order:
   - a `STOP` file: launch nothing more; follow "Stopping safely".
   - a non-zero exit, or no `c<N>.exit` while `tmux has-session -t <run>-c<N>`
     fails (wrapper or session gone): tell the owner; do not relaunch.
   - an owner question that blocks all remaining work: relay it verbatim and wait;
     put the answer in the next kickoff's overrides; answer only within existing grants.
   - unknown worker state in the kickoff or the last message: tell the owner; do
     not relaunch.
   - still running with no progress note or commit for 3 hours: tell the owner;
     do not intervene.
   - `final.md` after exit 0: relay it to the owner and stop.
   - exit 0, the last message is `HANDOFF kickoff-<N+1> ready` and that kickoff
     says no live workers: check k < M and the disk floor, launch coordinator N+1,
     note "coordinator N+1 launched, handoff k of M"; relay any non-blocking owner
     question with that note.
   - otherwise (still running, or exited without a matching handoff): keep polling
     if the session is alive, else tell the owner.

## Kickoff file

```
# Kickoff: <run> coordinator <N> (handoff <k> of <M>)
Written <date> by <coordinator N-1 | master>.
Overrides (newest first): <dated lines; mid-run changes go here and in overrides.md>
## Owner rules (binding; pass on verbatim)
## Authority and records: progress authority + query for open work (or "interim
   progress authority: this handoff" while tracker write access is pending); level/arm/mode record; run dir
## State: root, branch, base, head; per lane, the last peer-reviewed base, head and patch identity;
   live workers: none; retained evidence paths; residual findings and dispositions
## Next: ordered ready items, each with why it is ready
## Open owner items (non-blocking unless marked)
## Facts and machine lessons
## Settings: sandbox, approvals, handoff line, budgets, cap M, disk floor, lanes, peer reviewer
```

State is a pointer (head SHA, tracker query, record path), not a status list,
except while the handoff is the interim progress authority (see tickets.md).

## Stopping safely

The owner says stop, or a `STOP` file appears: the coordinator sees it at its next
admission check, stops admitting, settles its leaves (`close_agent` after a grace
period, partial evidence kept), writes a kickoff marked "stopped by owner" and
exits. The master launches nothing more. Use `tmux kill-session -t <run>-c<N>` only
when a coordinator has not exited 30 minutes after the STOP file; record its state
as unknown, so the next run inspects actual source before trusting the handoff.

## Owner decisions (never automatic)

Changing the level, sandbox or approval policy; raising the handoff cap or budgets;
unresolved Critical/Major after the one correction; accepting Medium residuals;
interface or invariant changes; push, PR, merge, tag or release; destructive
cleanup (branches, worktrees, caches the run did not create); installs, logins
and auth; a coordinator that stopped without a kickoff; a stuck session.
