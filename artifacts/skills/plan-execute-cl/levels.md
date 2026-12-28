# Execution levels, guardrails and the L2 relay

Read this before recommending L2, before any unattended run, and when a
coordinator nears its handoff line. Facts about Claude Code below were checked
against its docs for CLI 2.1.319. **L2 check:** before recommending L2, confirm
`claude --help` lists `--bg` and `-n`, and that this session has the `SendMessage`
and `ListAgents` tools; record the version. Anything missing means L2 is
unavailable: recommend L1 with manual handoffs instead.

```
  L1                                   L2
  +-------------+                      +--------+  claude --bg   +---------------+
  | coordinator | => subagent leaves   | master | =============> | coordinator N |
  +-------------+                      | (thin) | <~ idle notice | (one active)  |
        | handoff file ~> owner        +--------+                +---------------+
        v   starts successor               ^  reads kickoff-N+1         | => leaves
                                           +~~~~~~~~~~~~~~~~~~~~~~~~~~~~+
```

## Guardrails for both levels

| Setting | Default | Notes |
|---|---|---|
| Coordinator handoff line | auto-compact window minus 60k | about 340k on the ~400k default for 1M-context models, 140k on 200k windows; the owner's number wins |
| Writer brief target | "aim under ~150k tokens" | at ~60% of target with work left: commit what is green or save a WIP patch, write the handoff note, return PARTIAL |
| Writer nudge / stop | nudge at ~180k (SendMessage), stop at ~250k (TaskStop) | writers overshoot; keep the brief target well below the stop; preserve partial evidence |
| Writer steps | one numbered step per writer | expect a fresh writer every 2-3 steps on large tasks |
| Building lanes | 2 at most; 1 heavy job (full suite, integration build) at a time | serialize heavy jobs under one lock (`flock`); read-only reviews may run in parallel |
| Disk floor | larger of 15% free or 20 GiB | check before each launch and before composed checks; give each lane its own build cache or serialize builds; clean only caches this run created, under the lock |
| Test runs | always under `timeout` | a hung test holding the lock stalls every lane |
| Handoff cap M (L2) | 4 coordinator handoffs | the master's own successor kickoffs do not count; raising M is an owner decision |
| Active coordinators | exactly 1 | the master launches the next only after the previous is idle or done |

- **In writer modes (sdd, parallel-ready), coordinators delegate all task work.**
  They read short reports (about 30 lines; detail goes in a handoff note),
  `git status`/`git log`, and the tail of check logs, not source, plans or long
  logs beyond what a decision needs. In solo the coordinator implements, and
  still reads only short check output and log tails.
- **Exit codes:** `cmd > log 2>&1; echo "EXIT $?" >> log`, then read the `EXIT`
  line. Never infer green from text; a wrapper can print success over FAIL lines.
- **Waiters:** wait on the harness notification, a result file, a lock or a
  session state. Never loop on `pgrep -f '<pattern>'` where the pattern matches
  the waiting shell's own command line: it never exits.
- **Make first steps hard.** A step the brief calls "advised" gets skipped; name
  it as step 1 and require it in the report.
- **L1 handoff:** at the handoff line, settle workers, record results in the
  progress authority, write a kickoff file (schema below), and give the owner the
  one-line command to start the successor. Do not launch it yourself.

## L2 roles

- **Master:** a main interactive or background session (only a main session can
  subscribe to idle notices). It does no task work and reads only kickoff and
  handoff files, the progress authority's summary and the last lines of a
  session. It stays under ~200k tokens. At that line it writes a master kickoff
  (the active coordinator's name, its subscription state, the run directory),
  launches its successor master with the same launch line it was started with
  (`claude --bg -n <run>-m<k> --permission-mode <same mode>` plus the same tool
  restrictions), and stops; the successor re-subscribes to the active coordinator. Master relays do not count as
  coordinator handoffs.
- **Owner questions while the owner is away** wait in the master session and as
  open items in the progress authority. Work they do not block continues.
- **Coordinator N:** runs this skill at L1 over the next ready work, inheriting
  the whole-plan arm/mode record from its kickoff. It never launches its
  successor: at its handoff line it stops admitting, settles workers, records
  results, writes `kickoff-<N+1>.md`, replies `HANDOFF kickoff-<N+1> ready` and
  stops. At handoff k = M it writes a final report instead. Whoever accepts the
  last task runs the one aggregate review for the whole plan.
- **Leaves:** unchanged. Leaves never message the master.

## L2 launch and watch (Claude)

1. Create a run directory outside the checkout, not committed: kickoff files,
   logs, a `STOP` file location.
2. Write `kickoff-1.md`, then launch:
   `claude --bg -n <run>-c1 --permission-mode <mode> "Read <run-dir>/kickoff-1.md and follow it. You are coordinator 1, handoff 0 of <M>."`
3. Subscribe: `SendMessage` to `<run>-c1` with `notify_when_idle: true`. A
   subscription fires once and expires after 12 hours, and a busy coordinator can
   outlive it, so also run one background heartbeat loop: it polls
   `claude agents --json --all` every 15 minutes or more and exits when the
   coordinator's `state` changes, a `STOP` file appears, or 6 hours pass. On every
   wake, re-subscribe and restart the heartbeat. A new kickoff file alone is not a
   handoff: the coordinator may still be settling.
4. On every wake, read `claude logs <run>-cN | tail -n 40` and the run directory,
   then act on the first case that applies:
   - a `STOP` file: run [Stopping safely](#stopping-safely).
   - `failed`, `stopped`, or `blocked` on a permission prompt: tell the owner; do
     not relaunch.
   - a blocking question for the owner: relay it verbatim, answer only within
     existing grants, and launch nothing while it is open.
   - a final report: relay it to the owner and stop.
   - idle, last reply `HANDOFF kickoff-<N+1> ready`, and that kickoff says no live
     workers: check k < M and the disk floor, launch coordinator N+1 with the same
     launch line, and add a progress note "coordinator N+1 launched, handoff k of M".
   - idle without that reply while work remains: tell the owner; do not relaunch.
   - working, but no new progress note or commit for 3 hours: tell the owner; do
     not intervene.
   - otherwise still working: wait for the next wake.
5. Never send input to a finished session. One coordinator is active at a time:
   launch N+1 only after N is idle or done and reported no live workers.

## Permission mode

Child coordinators and successor masters run in the master's own mode or a
narrower one, launched with the same `--permission-mode` and tool restrictions the
master runs with; they inherit the owner's grants, never more. If the launch line
cannot reproduce them, do not relay. Installed mode names: `manual` (the default),
`acceptEdits`, `plan`, `auto`, `dontAsk`, `bypassPermissions`. A `manual` session
stalls on its first prompt, so for unattended runs the docs recommend `auto`, or
`dontAsk` with an allow list. `--permission-prompts none` works only with `-p`, not
with `--bg`. `bypassPermissions` (`--dangerously-skip-permissions`) only when the
owner names it and the host is a container or VM running as non-root. A denied
action blocks that lane and becomes an owner item in the handoff.

## Kickoff file

```
# Kickoff: <run> coordinator <N> (handoff <k> of <M>)
Written <date> by <coordinator N-1 | master>.
Overrides (newest first): <dated lines; settings changed mid-run go here>
## Owner rules (binding; pass on verbatim)
## Authority and records: progress authority + query for open work; level/arm/mode record; run dir
## State: root, branch, base, head; unreviewed range since the last peer review;
   live workers: none; retained evidence paths; residual findings and dispositions
## Next: ordered ready items, each with why it is ready
## Open owner items (non-blocking unless marked)
## Facts and machine lessons
## Settings: permission mode, handoff line, writer budgets, handoff cap M, disk floor,
   building lanes, peer reviewer availability
```

State is a pointer (head SHA, tracker query, record path), not a second status
list. A mid-run setting change is prepended to the active kickoff's overrides and
sent to the live coordinator by message, so a coordinator resuming after
compaction sees it.

## Stopping safely

The owner says stop, or a `STOP` file appears in the run directory: the master
messages the active coordinator "stop: settle and hand off". The coordinator stops
admitting, settles its leaves (TaskStop after a grace period, partial evidence
kept), writes a kickoff marked "stopped by owner" and exits. The master launches
nothing more. Use `claude stop <name>` only when a coordinator does not answer
within 30 minutes, and record its state as unknown, so the next run inspects
actual source before trusting the handoff.

## Owner decisions (never automatic)

Changing the level or permission mode; raising the handoff cap or budgets;
unresolved Critical/Major after the one correction; accepting Medium residuals;
interface or invariant changes; push, PR, merge, tag or release; destructive
cleanup (branches, worktrees, caches the run did not create); installs, logins
and auth; a coordinator that stopped without a kickoff; a stuck session.
