# thesis-proof

**Give it your LaTeX thesis. Get back a marked-up PDF, checked from every word to every claim.**

| Before | After |
|---|---|
| ![A page of a thesis draft](docs/images/before.png) | ![The same page with corrections and comments marked](docs/images/after.png) |

Small language errors are fixed for you. Everything else is marked and explained, and you decide. Your own files are never changed.

It also suggests figures where a picture would explain more than the text. This one was drawn from a real 118-page thesis:

![A suggested diagram showing how the metrics of a thesis relate](docs/images/suggested-figure.png)

## Run it

You need [Docker](https://docs.docker.com/get-docker/), running, and [Claude Code](https://code.claude.com/docs), signed in.

**macOS and Linux**

```bash
git clone https://github.com/santoshkumarradha/thesis-proof
cd thesis-proof
./thesis-proof path/to/latex-folder
```

**Windows (PowerShell)**

```powershell
git clone https://github.com/santoshkumarradha/thesis-proof
cd thesis-proof
.\thesis-proof.ps1 path\to\latex-folder
```

There is nothing else to install. The first run sets up LaTeX in Docker, which takes a few minutes and about 5 GB.

<details>
<summary>No Claude Code on this computer?</summary>

Set `CLAUDE_CODE_OAUTH_TOKEN` (create one with `claude setup-token` on any computer that has Claude Code) or `ANTHROPIC_API_KEY`. Claude Code then runs inside the container too.
</details>

## What you get

A new folder next to your thesis:

| | |
|---|---|
| `marked.pdf` | **Start here.** Your thesis with corrections, comments and a map of where each main claim is supported |
| `corrected/` | Your LaTeX with only the small, double-checked language fixes applied |
| `figures/` | Suggested diagrams as editable TikZ |
| `report.md` | Every comment in full, including the ones rejected on a second look |

## What it checks

| Level | Checks |
|---|---|
| Words and sentences | Spelling, grammar, clarity |
| Tables and figures | Arithmetic, captions, plots, and every place the numbers are used |
| Mathematics | Definitions, proofs and derivations, step by step |
| Claims | Each main claim traced to its evidence |
| Whole thesis | Argument, methods, consistency, structure, citations |

Each comment must quote your text exactly, and a second reader then tries to prove it wrong.

## Options

Put these before the folder:

| | |
|---|---|
| `--dry-run` | Show the plan and the free checks, without using Claude |
| `--max-usd 20` | Start no new work past this cost (default 60) |
| `--figures 0` | Do not suggest figures |
| `--main thesis.tex` | Name the main file, if it is not found automatically |

## Before you rely on it

- It cannot tell whether a cited source exists or supports your claim, and it does not see your raw data or code.
- Your thesis text is sent to Anthropic. Check your university's rules on AI use and on confidential or unpublished work.

Built on the [AgentField](https://github.com/Agent-Field/agentfield) Go SDK. The suggested figure above is based on [Evaluating and Improving the Robustness of Large Language Models to Input Sequence Variations](https://arxiv.org/abs/2610.02432) by Narek Maloyan ([CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)).
