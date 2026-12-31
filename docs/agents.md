# AI agents

[← Back to the README](../README.md) · [All docs](README.md)

Agent skills shipped in [`skills/`](../skills) and how agents authenticate.
For MCP clients (Claude Desktop, Claude Code, Cursor, ...) there is also an
MCP server with tools to list, get, create, update, confirm and delete transactions:
see [MCP server](mcp.md).

[`skills/expensetrackr-api/`](../skills/expensetrackr-api/SKILL.md) is an agent
skill (the `SKILL.md` convention used by Claude Agent Skills, Cursor and
similar tools) that teaches an LLM agent to use this API: login and CSRF
rules, looking up balance/category uids, logging expenses, income, transfers
(incl. cross-currency), asset purchases, returns on investment, asset sales and debt repayments, bulk statement imports, editing with `If-Match`, error
handling and safety rules. Details are in its
[`reference.md`](../skills/expensetrackr-api/reference.md); the helper
[`scripts/etr.sh`](../skills/expensetrackr-api/scripts/etr.sh) wraps curl with a
cookie jar, auto-login from `EXPENSETRACKR_USERNAME` / `EXPENSETRACKR_PASSWORD`
and GET → PUT edits with conflict retry. For recording a single expense,
income, transfer or asset purchase with a Bearer API token, see the focused
[`skills/expensetrackr-log-transaction/`](../skills/expensetrackr-log-transaction/SKILL.md)
skill. To start a local server first,
[`skills/expensetrackr-run-server/`](../skills/expensetrackr-run-server/SKILL.md)
runs it from the `Dockerfile` with Docker Compose; its
[`scripts/run-server.sh`](../skills/expensetrackr-run-server/scripts/run-server.sh)
checks Docker and the port, waits until the server is healthy and reports
whether an account exists (`up`, `status`, `logs`, `down`, `reset --yes`).
Copy or symlink the folders into your agent's skills directory (e.g.
`~/.claude/skills/` or `.cursor/skills/`).

In this repo, `.claude/skills` is a symlink to `skills/`, so Claude Code loads
every folder in it as a project skill, and a new one needs no extra step. On
Windows, turn on Git's `core.symlinks` before cloning, or the link is checked out
as a plain text file.

`ui-reviewer` works only in Claude Code: it starts the agent in
`.claude/agents/ui-reviewer.md`, so don't copy it to other tools.

A skill's `allowed-tools` run without a prompt while it is active, and the Go
skills allow all `git` commands and, in a few, `gh` or `curl`.
[`.claude/settings.json`](../.claude/settings.json) overrides that: it blocks
`git push --force` and `gh pr merge`, and asks before `curl`. Check
`allowed-tools` before adding a skill to `skills/`.

`skills/golang-*/` are general Go-development skills vendored from
[samber/cc-skills-golang](https://github.com/samber/cc-skills-golang)
(commit `545e9d9`, MIT, see
[`LICENSE-cc-skills-golang`](../skills/LICENSE-cc-skills-golang)): code style,
error handling, concurrency, testing, security, performance, database,
observability and more. To update them, copy that repo's `skills/` folders
over these.

They are general advice, not this project's rules. Tests here use the standard
`testing` package, not testify, and a skill recommending a library (samber,
cobra, wire, gRPC and so on) is not a reason to add it.

[`skills/typescript-expert/`](../skills/typescript-expert/SKILL.md) is a general
TypeScript skill (compiler errors, strict mode, tooling) copied from
[buildwithclaude.com](https://buildwithclaude.com/skill/typescript-expert);
its source is
[sickn33/agentic-awesome-skills](https://github.com/sickn33/agentic-awesome-skills).
Only `SKILL.md` is included, not the upstream repo's supporting files.

[`skills/code-review-skill/`](../skills/code-review-skill/SKILL.md) is a general
code review skill (review process, severity labels, per-language guides)
vendored from
[awesome-skills/code-review-skill](https://github.com/awesome-skills/code-review-skill)
(commit `4850184`, MIT, see its
[`LICENSE`](../skills/code-review-skill/LICENSE)). Some of its guides are partly
in Chinese. To update it, copy `SKILL.md`, `LICENSE`, `assets/`, `reference/` and
`scripts/pr-analyzer.py` over these, then narrow `allowed-tools` again: upstream
allows all of `Bash` and `WebFetch`, and here only `git diff`, `git log` and
`git show` run without a prompt.

Its guides are general advice too: where one differs from this project's
conventions (see
[`backend-developer.md`](../.claude/agents/backend-developer.md)), the project
wins. For example, `reference/go.md` uses a `switch` without a tag where this
repo prefers `if`/`else if`. The optional diff summary in its `SKILL.md` asks
before it runs; from the repo root, the command is:

```sh
git diff main...HEAD | python3 skills/code-review-skill/scripts/pr-analyzer.py
```

**API tokens** are the simpler option for agents: create one in
**Settings → API tokens** (e.g. named "Expense agent", scope `read` or
`write`), copy it once, and send it as a Bearer header — no login, cookie jar
or `Origin` header needed:

```sh
curl -H "Authorization: Bearer $EXPENSE_TOKEN" http://127.0.0.1:8080/api/transactions
```

Tokens can't manage tokens, change the password or log out (403
`session_required`); a `read` token gets 403 `insufficient_scope` on writes.
See [docs/auth.md](auth.md#api-tokens).
