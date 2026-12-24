<div align="center">

# thesis-proof

**Give it your LaTeX thesis. Get back a marked-up PDF, checked from every word to every claim.**

<img src="docs/images/hero.png" alt="A thesis page before and after proofreading, with numbered comments, and a diagram suggested for a real thesis" width="100%">

</div>

Small language errors are fixed for you. Everything else is marked, numbered and explained at the back, and you decide. Your own files are never changed.

## Run it

You need two things on your computer:

1. [Docker](https://docs.docker.com/get-docker/), running
2. [Claude Code](https://code.claude.com/docs), signed in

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

That is all. It uses the Claude Code you are already signed in to, so there is no token to create or copy into Docker. The first run also sets up LaTeX inside Docker, which takes a few minutes.

A real 118-page thesis with 169 references took 14 minutes and about $32 of Claude usage at API prices. Use `--max-usd` to set a limit.

To try it on the example first:

```bash
./thesis-proof --data examples/sample-data examples/sample-thesis
```

## What you get

A new folder next to your thesis:

| | |
|---|---|
| `marked.pdf` | **Start here.** Your thesis with every correction and comment marked |
| `corrected/` | Your LaTeX with only the small, double-checked language fixes applied |
| `figures/` | Suggested diagrams as editable TikZ |
| `report.md` | Every comment in full, including those rejected on a second look |

At the back of `marked.pdf` you also get a map of where each main claim is supported, and the questions an examiner is likely to ask.

## What it checks

| | |
|---|---|
| **Language** | Spelling, grammar, clarity |
| **Data** | Arithmetic, tables, plots, captions, and every place the numbers are used |
| **Mathematics** | Definitions, proofs and derivations, step by step |
| **Sources** | Searches the web for each cited work: does it exist, and does it say what you cite it for? |
| **Claims** | Each main claim traced to its evidence |
| **Whole thesis** | Argument, methods, consistency, structure |
| **Your data and code** | With `--data`: do the tables match the raw files, and does the code do what the text says? |

Every comment must quote your text exactly, and a second reader then tries to prove it wrong. Sources it cannot find are listed for you to check.

## Options

Put these before the folder:

| | |
|---|---|
| `--data path/to/folder` | Also check against your raw data and code |
| `--dry-run` | Show the plan and the free checks, without using Claude |
| `--max-usd 20` | Start no new work past this cost (default 60) |
| `--figures 0` | Do not suggest figures |
| `--offline` | Do not look up sources on the web |
| `--main thesis.tex` | Name the main file, if it is not found automatically |

<details>
<summary>No Claude Code on this computer, for example on a server?</summary>

Set `CLAUDE_CODE_OAUTH_TOKEN` (create one with `claude setup-token` on a computer that has Claude Code) or `ANTHROPIC_API_KEY`, then run the same command. Claude Code then runs inside the container too.
</details>

---

Licensed under [Apache 2.0](LICENSE). Built on the [AgentField](https://github.com/Agent-Field/agentfield) Go SDK. The diagram in the picture was suggested for [Evaluating and Improving the Robustness of Large Language Models to Input Sequence Variations](https://arxiv.org/abs/2610.02432) by Narek Maloyan ([CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)).
