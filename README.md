# thesis-proof

Proofreads a whole LaTeX thesis and gives you back a marked-up PDF. Your own files are never changed.

## Run it

You need [Docker](https://docs.docker.com/get-docker/), a Claude account, and [Claude Code](https://code.claude.com/docs) once, to create a token.

1. Get the tool:

   ```bash
   git clone https://github.com/santoshkumarradha/thesis-proof && cd thesis-proof
   ```

2. Create a token and copy what it prints:

   ```bash
   claude setup-token
   ```

3. Set it for this terminal:

   ```bash
   export CLAUDE_CODE_OAUTH_TOKEN=paste-it-here
   ```

4. Proofread your thesis:

   ```bash
   ./proof path/to/latex-folder
   ```

The first run also builds the Docker image, which takes a few minutes and about 5 GB. An `ANTHROPIC_API_KEY` works in place of the token.

## What you get

A new folder next to your thesis:

| | |
|---|---|
| `marked.pdf` | **Start here.** Corrections and comments, marked in colour |
| `corrected/` | Your LaTeX with only the small, double-checked language fixes applied |
| `figures/` | Suggested diagrams as editable TikZ |
| `report.md` | Every comment in full |

## Options

Put these before the folder name:

| | |
|---|---|
| `--dry-run` | Show the plan and the free checks, without using Claude |
| `--max-usd 20` | Start no new work past this cost (default 60) |
| `--figures 0` | Do not suggest figures |
| `--main thesis.tex` | Name the main file, if it is not found automatically |

## Before you rely on it

- It cannot tell whether a cited source exists or supports your claim, or whether your data and proofs are right.
- Your thesis text is sent to Anthropic. Check your university's rules on AI use and on confidential or unpublished work.

Built on the [AgentField](https://github.com/Agent-Field/agentfield) Go SDK. To build without Docker: `go build ./cmd/thesis-proof` (needs LaTeX, Poppler and Claude Code installed).
