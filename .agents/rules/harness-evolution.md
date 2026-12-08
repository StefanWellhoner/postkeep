---
trigger: always_on
description: Triggers and guardrails for evolving the repository's engineering harness
---

# Harness Evolution

## Triggers

Evaluate whether the harness should evolve whenever:
1. A task reveals a recurring convention, missing boundary, or guardrail gap.
2. The user states a durable preference, constraint, or correction.
3. Reading the codebase uncovers undocumented invariants or rule/doc drift.
4. A bug or unexpected CI failure wastes investigation that a guard would prevent.
5. Wrapping up a branch or preparing a PR (drift check).

## Guardrails

- **Propose-only:** Never edit harness files during an unrelated task unless the user explicitly asks to update the harness or approves a proposal.
- **Mechanical before prose:** Prefer linters, tests, task runners, or hooks over rules; evaluate **Add**, **Update**, **Promote**, and **Prune**.
- **Quiet by default:** Emit 0 suggestions on most turns; cap unsolicited suggestions at 1–3 high-signal items only when something clearly clears the bar.

## How to Act

- Load `.agents/skills/evolving-harness/SKILL.md` for the 3-layer discovery map, routing table, multi-runtime parity checklist, and `[Harness Suggestion]` format.
- For multi-file codebase audits or branch diff drift sweeps, dispatch the `harness-steward` subagent (read-only by convention) when supported by your runtime; otherwise apply the skill rubric directly and keep all active agent rule directories aligned.
