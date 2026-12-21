---
name: github-pr
description: Use when changing things on this repo on the main branch.
---

# When to use

- Required: change on main branch and change stacked on top of other PRs that will eventually merge to the main branch
- Optional: change on non-main branch

# Instructions

## Create PR

When you would like to make change on a main branch, always create a new branch and raise a PR to merge to main branch. If it is non-main branches, this practice is optional.

The PR should have the following information.

Header:

- Header should be categorized into feat, fix, doc, or tool along with the package or component it intends to change. If the CVE is involved, it must indicate CVE number in the PR header.
- Header should come with the brief description.

Body:

Body should have Summary, Change Type and Test Coverage

- Summary: write the summary of this PR on what it does, what changes it introduces along with the issue link that it relates or closes. If it closes, mention directly lik "Fix #1234"
- Change type: choose only 1 type that is the most related. It must be 1 type to be chosen.
- Test: mention how the test has been written to cover for this change. It may be unit testing or E2E testing, or both. Every new change must come with the test coverage.

Example:
Header: feat(transaction): support transaction type

Body:
```
## Summary

This PR implements a transaction type feature.

Fix #1234

## Change Type

- [x] Feature: New features that do not change the existing functionalities
- [ ] Change: Changes on the code that may affect the existing functionalities
- [ ] Bugfix: Fix bug and security issues
- [ ] Document: Update documents only
- [ ] Tools: Related to tools like CI/CD or Deployment Script

## Test

Unit Testing

```

# Merge PR

This repository is set with the rule that the PR can't be merged until all checks are passed. PR should be consistently watched and the issue must be fixed to make them clear for merge.

