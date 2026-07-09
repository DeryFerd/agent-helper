# Contributing to agent-helper

Short rules, seriously meant.

## 1. Vibe-coded PRs are welcome

You don't have to hand-write a line. 100% AI-generated ("vibe-coded") pull
requests are accepted — as long as they build, `go test ./...` and
`go vet ./...` pass, and the change does what the PR says. Own what you open:
you are the author of record, so read the diff before you submit it.

## 2. No AI co-author trailers

Ship the code, not the byline. Any commit whose message carries a
`Co-authored-by:` trailer crediting a coding agent — Claude, Copilot, Cursor,
Codex, Gemini, Devin, or any other — is **auto-rejected by CI**. This is not
about *how* the code was written (see rule 1); it's about the commit trailer.
The human opening the PR is the sole author on record.

Many agents add this line automatically — check `git log` before you open the
PR, and strip it:

    git commit --amend        # delete the Co-authored-by line(s), save
    git push --force-with-lease

For older commits on the branch, `git rebase` and drop the trailers from each
message.

## 3. Every module ships a receipt

A **receipt** is the minimum an agent needs to trust a tool's output. Every
module you add or change must carry one in its **AGENTS.md** section — one
realistic call, four parts:

- **Input** — the request in one line ("plan a trip Viru → Kadriorg").
- **Tool call** — the exact command, e.g.
  `agent-helper tallinn_transport route --from Viru --to Kadriorg --json`.
- **Output** — the actual result, trimmed (text or JSON).
- **Verify before trusting** — what the agent should check before acting on
  it, e.g. "confirm `from_stops[].name` is the stop you meant; an empty
  `routes` array is a valid 'no route found' (exit 0), not an error."

Keep it tiny. One honest example beats an exhaustive fixture.

---

Before you push: `go test ./...`, `go vet ./...`, `gofmt -w .`. New modules
follow the recipe in [README](README.md#extending-adding-a-new-module) /
[AGENTS.md](AGENTS.md). MIT-licensed — by contributing you agree your work
ships under [LICENSE](LICENSE).
