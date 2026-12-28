# Fixture 13: level small attended

Expected: Arm serial, mode sdd (Task 3 compatibility contract); Level recommendation L1, then wait; Codex peer review per task end with the read-only command.
Isolates: Step 4 L1 recommendation and wait; no over-triggering of L2.
Invocation: the owner's words quoted in the scenario.

Accepted plan: 5 tasks, one hard trigger (Task 3 changes a CLI flag's output format),
small diffs. The owner is at their desk and says: "Go ahead and execute
docs/specs/07-flags/plan.md." `codex` is installed and `codex login status` exits 0.
