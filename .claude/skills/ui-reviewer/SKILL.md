---
name: ui-reviewer
description: Review the expensetrackr web page and return ranked UI, accessibility and phone-layout findings.
argument-hint: "[page, branch or PR; empty = whole app]"
disable-model-invocation: true
context: fork
agent: ui-reviewer
---

Review the expensetrackr web interface and return your ranked findings.

Scope: $ARGUMENTS

If the scope is empty, review the whole app.
