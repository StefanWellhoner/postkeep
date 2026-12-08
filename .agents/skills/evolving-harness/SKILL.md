---
name: evolving-harness
description: Use when a task, user correction, surprise failure, codebase read, or branch diff reveals a recurring convention, harness drift, or a guardrail candidate in the current repository.
---

# Evolving the Repository Harness

## Core Rules

- **Four operations:** Evaluate **Add**, **Update** (fix drift), **Promote** (prose → mechanical guard), and **Prune** (remove stale/redundant rules).
- **Propose-only:** Never edit harness files during an unrelated task unless the user explicitly asked to update the harness or approved a proposal.
- **Mechanical first:** Prefer linters, typechecks, tests, task runners, or hooks over prose.
- **Quiet by default:** Cap unsolicited suggestions at **1–3 high-signal items** per turn; say nothing (or `No harness changes warranted.` during audits) if nothing clears the bar.

## Discover the 3-Layer Harness

Inspect the workspace root first before proposing:

1. **Layer 1 — Mechanical *(prefer first)*:** Linters, typecheckers, formatters, task runners (`Makefile`, `package.json`, `justfile`), CI workflows, invariant/conformance tests, lifecycle hooks (`.agents/hooks.json`).
2. **Layer 2 — Context & workflows:** Active agent configs present (`AGENTS.md`, `GEMINI.md`, `CLAUDE.md`, `.agents/`, `.cursor/rules/`, `.claude/`, `.github/copilot-instructions.md`).
3. **Layer 3 — Durable memory:** ADRs (`docs/adr/`), `CONTRIBUTING.md`, dev docs, example configs, commit/PR conventions.

## Routing

| Signal | Operation & Target |
| :--- | :--- |
| Import boundary, lint, type, format | **Add/Promote** in linter/compiler/CI config; **Prune** prose |
| Cross-module or deploy invariant | **Add** test in repo test suite |
| Multi-step workflow (3+ steps) | **Add/Update** `.agents/skills/<verb-ing>/SKILL.md` |
| Non-automatable rule / repo map | **Add/Update** rule across active Layer 2 runtimes (or `AGENTS.md`) |
| Stale rule, help text, or doc | **Update** or **Prune** drifted file(s) |
| Architectural trade-off | **Add** ADR + update its index |
| Deterministic tool-call guard | **Add** lifecycle hook |

## Reject List

- One-off fixes or ticket-specific details unlikely to recur.
- Generic language or framework advice.
- Anything already in discovered Layer 1–3 files (inspect first).
- Unverified guesses without file or command evidence.

## Audit Dispatch

- **Antigravity:** Invoke `harness-steward` (`invoke_subagent`, `TypeName: "harness-steward"`, read-only by convention) for multi-file audits or branch diff sweeps. Handle single-rule directives inline.
- **Other runtimes:** Apply this rubric directly.

## Proposal Format

```markdown
[Harness Suggestion]
- Operation: Add | Update | Promote | Prune
- Target: Layer <1|2|3> — <exact file path(s)>
- Evidence: <file:line, command output, or user directive>
- Change: <one-sentence concrete edit>
- Sync: <parity note across discovered Layer 2 runtimes, or "N/A (repo-wide mechanical)">
```

## Applying Approved Changes

1. Make the smallest diff; prune superseded prose when promoting to Layer 1.
2. Keep discovered Layer 2 runtimes aligned on rule edits.
3. Run discovered lint, config, and test checks, and follow repo commit conventions.

## Red Flags

- Fixing a boundary or lint leak without proposing a Layer 1 promotion.
- Merely "remembering" a user directive instead of proposing a harness update.
- Updating one agent runtime while ignoring other discovered runtimes.
- Editing harness files unapproved on an unrelated branch.
