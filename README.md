# thesis-proof

Give it a LaTeX thesis. It reads the whole thing with many Claude Code jobs at once and gives back:

| File | What it is |
|---|---|
| `marked.pdf` | Your thesis with corrections and comments marked in colour. Read this first. |
| `corrected/`, `corrected.pdf` | A copy with only the small, double-checked language fixes applied |
| `figures/` | Suggested diagrams as editable TikZ |
| `report.md`, `findings.json` | Every finding, including the rejected ones and why |

Your own folder is only ever read.

## Run it

Create a token once, on any machine where you use Claude Code:

```bash
claude setup-token
```

Put it in `CLAUDE_CODE_OAUTH_TOKEN` (or set `ANTHROPIC_API_KEY`), then:

```bash
./proof path/to/latex-folder
```

The first run builds the Docker image, which includes LaTeX and Claude Code. To run without Docker you need Go, LaTeX, Poppler and a signed-in Claude Code:

```bash
go build -o thesis-proof . && ./thesis-proof path/to/latex-folder
```

`--dry-run` shows the plan and the free checks without calling a model. `--help` lists the options.

## How it works

1. **Free checks in Go:** broken references, missing citations, repeated words, draft markers, unused figures.
2. **Reading, all in parallel:** two jobs per section (language, clarity) and five over the whole thesis (argument, numbers, consistency, structure, citations). Figure ideas start at the same time.
3. **Grounding:** a finding is dropped unless its quote is really in the source.
4. **Second check:** a separate job merges repeats and tries to refute each finding against the whole thesis. Small fixes are checked too, and code blocks any fix that touches maths, numbers, commands or negation.
5. **Figures:** every supporting quote must exist, the drawing must compile, and a job looks at the rendered image. Three attempts, then the idea is dropped.
6. **Build:** if the project rejects the inline marks, it falls back to notes between paragraphs.

Jobs run through `agent.Harness` in the [AgentField](https://github.com/Agent-Field/agentfield) Go SDK, with no control plane. Each job can read and write only a temporary folder and has no shell or network tools. Your thesis text is sent to Anthropic; check your university's rules on AI use and on unpublished or confidential data first.

## What it cannot tell you

Whether a cited source exists or says what you claim, whether your data and proofs are right, or what is inside your image files.

`prototype/` holds the first Python version.
