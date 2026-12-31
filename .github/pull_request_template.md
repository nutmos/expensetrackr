## Related Issue

<!-- Replace #XXXX with the issue number. Leave it unchanged if there is no issue. -->
#XXXX

## Description

<!-- What problem does this solve? Explain what changed and why. -->
<!-- Note any migration steps or changes to the API or existing financial data. -->

## Type of Change

<!-- Check all that apply. -->

- [ ] Bug fix
- [ ] New feature
- [ ] Breaking change
- [ ] Refactor
- [ ] Cosmetic change
- [ ] Documentation
- [ ] Workflow

## Test Procedure

<!-- List commands or steps a reviewer can repeat, along with expected and actual results.
Mention any checks you skipped and why. What could regress? -->

## Pre-flight Checklist

<!-- Check the items that apply. -->

- [ ] I reviewed the diff for secrets and personal financial data.
- [ ] I added or updated tests for changed behavior.
- [ ] I ran `make check` with Postgres available (`make db-up`).
- [ ] I ran the relevant `make e2e` tests for changes to user flows.
- [ ] I updated the affected documentation.
