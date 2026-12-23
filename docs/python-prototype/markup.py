"""Turn findings into a marked-up LaTeX copy and compile it.

Applied fixes appear as red strike-through plus blue replacement. Issues that need
a decision are coloured red, numbered, and explained in a box after the paragraph.

    python markup.py LATEX_DIR FINDINGS_JSON OUT_DIR
"""

from __future__ import annotations

import json
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

PREAMBLE = r"""
% --- proofreading markup ---
\makeatletter
\@ifpackageloaded{xcolor}{}{\usepackage{xcolor}}
\@ifpackageloaded{ulem}{}{\usepackage[normalem]{ulem}}
\makeatother
\definecolor{PRred}{RGB}{200,20,20}
\definecolor{PRblue}{RGB}{0,70,190}
\newcommand{\PRdel}[1]{{\color{PRred}\sout{#1}}}
\newcommand{\PRins}[1]{{\color{PRblue}#1}}
\newcommand{\PRmark}[1]{{\color{PRred}#1}}
\newcommand{\PRtag}[1]{\textsuperscript{\color{PRred}\sffamily\bfseries[#1]}}
\newcommand{\PRnote}[3]{\par\smallskip\noindent\fcolorbox{PRred}{PRred!4}{%
  \parbox{\dimexpr\linewidth-2\fboxsep-2\fboxrule\relax}{\footnotesize\sffamily\raggedright
  \textcolor{PRred}{\textbf{[#1] #2}} #3}}\par\smallskip}
"""

PROSE = {"document", "abstract", "quote", "quotation", "itemize", "enumerate", "description", "center",
         "flushleft", "theorem", "lemma", "proof", "definition", "remark", "example", "corollary", "proposition"}
# Commands that may not sit inside a coloured group.
BLOCKY = re.compile(r"\\(?:begin|end|item|chapter|(?:sub)*section|paragraph|input|include|par)\b|\n\s*\n")


def scan(text: str) -> tuple[list[bool], list[bool]]:
    """For every position: may inline markup go here? may a note box go here?"""
    n = len(text)
    inline, block = [False] * (n + 1), [False] * (n + 1)
    depth, math, envs, i = 0, None, [], 0
    is_main = "\\begin{document}" in text

    def here() -> tuple[bool, bool]:
        if depth or math or (is_main and "document" not in envs):
            return False, False
        return all(e in PROSE for e in envs), all(e in {"document", "abstract"} for e in envs)

    while i < n:
        inline[i], block[i] = here()
        c = text[i]
        if c == "%":
            j = text.find("\n", i)
            i = n if j < 0 else j
        elif c == "\\":
            m = re.compile(r"\\(?:[a-zA-Z@]+\*?|.)", re.S).match(text, i)
            cmd, j = (m[0], m.end()) if m else ("\\", i + 1)
            if cmd in {r"\verb", r"\verb*"} and j < n:
                k = text.find(text[j], j + 1)
                i = n if k < 0 else k + 1
                continue
            if cmd in {r"\(", r"\["}:
                math = {r"\(": r"\)", r"\[": r"\]"}[cmd]
            elif cmd == math:
                math = None
            env = re.compile(r"\s*\{([^}]*)\}").match(text, j) if cmd in {r"\begin", r"\end"} else None
            if env:
                j = env.end()
                if cmd == r"\begin":
                    envs.append(env[1])
                    if env[1] in {"verbatim", "lstlisting", "minted", "comment"}:
                        k = text.find(f"\\end{{{env[1]}}}", j)
                        j = n if k < 0 else k
                elif env[1] in envs:
                    while envs.pop() != env[1]:
                        pass
            elif not math:
                # Step over [..] and {..} arguments so nothing is inserted between them.
                while True:
                    a = re.compile(r"[ \t]*\n?[ \t]*(?=[\[{])").match(text, j)
                    if not a:
                        break
                    end = closing(text, a.end())
                    if end is None:
                        break
                    j = end
            i = j
        elif c == "$":
            tok = "$$" if text.startswith("$$", i) else "$"
            math = None if math == tok else (math or tok)
            i += len(tok)
        else:
            depth = max(0, depth + (c == "{") - (c == "}"))
            i += 1
    inline[n], block[n] = here()
    return inline, block


def closing(text: str, i: int) -> int | None:
    """Index just past the bracket that closes text[i]."""
    pair = {"{": "}", "[": "]"}[text[i]]
    depth, j = 0, i
    while j < len(text):
        c = text[j]
        if c == "\\":
            j += 2
            continue
        if c == "{":
            depth += 1
        elif c == "}":
            depth -= 1
        if c == pair and depth == (0 if pair == "}" else 0):
            return j + 1
        if depth < 0:
            return None
        j += 1
    return None


SPECIAL = {"\\": r"\textbackslash{}", "{": r"\{", "}": r"\}", "$": r"\$", "&": r"\&", "#": r"\#", "%": r"\%",
           "_": r"\_", "^": r"\textasciicircum{}", "~": r"\textasciitilde{}", "<": r"\textless{}",
           ">": r"\textgreater{}", "|": r"\textbar{}", "`": "'", '"': "''",
           "‘": "`", "’": "'", "“": "``", "”": "''", "–": "--", "—": "---", "…": "...", "→": "->",
           "×": "x", "≥": ">=", "≤": "<=", "≠": "!=", "≈": "approx. ", "−": "-", "λ": "lambda", "\u00a0": " "}


def esc(s: str) -> str:
    out = "".join(SPECIAL.get(c, c if c.isascii() or "À" <= c <= "ſ" else "?") for c in " ".join(s.split()))
    return out


def next_block(text: str, block: list[bool], pos: int) -> int | None:
    """First paragraph end at or after pos where a note box is legal."""
    for m in re.compile(r"\n[ \t]*\n|\\end\{document\}|\\(?:chapter|section|subsection)\b|\Z").finditer(text, pos):
        if block[m.start()]:
            return m.start()
    return None


def mark(text: str, findings: list[dict], inline_ok: bool = True) -> tuple[str, list[dict]]:
    """Return marked text and the findings that could not be placed."""
    inline, block = scan(text)
    inserts: dict[int, list[str]] = {}
    replaced: list[tuple[int, int, str]] = []
    taken: list[tuple[int, int]] = []
    unplaced = []

    def free(a, b):
        return all(b <= x or a >= y for x, y in taken)

    def add(pos, s):
        inserts.setdefault(pos, []).append(s)

    for f in sorted(findings, key=lambda f: (not f["applied"], f["span"][0], -f["span"][1])):
        a, b = f["span"]
        src = text[a:b]
        can = inline_ok and inline[a] and inline[b] and not BLOCKY.search(src) and free(a, b)
        if f["applied"]:
            new = f["replacement"]
            if can and not re.search(r"[\\{}$&#^_%]", src + new):
                # Strike only the words that changed.
                o, w = src.split(" "), new.split(" ")
                p = 0
                while p < min(len(o), len(w)) and o[p] == w[p]:
                    p += 1
                s = 0
                while s < min(len(o), len(w)) - p and o[-1 - s] == w[-1 - s]:
                    s += 1
                old, ins = " ".join(o[p:len(o) - s]), " ".join(w[p:len(w) - s])
                parts = [" ".join(o[:p]), (f"\\PRdel{{{old}}}" if old else "") + (" " if old and ins else "")
                         + (f"\\PRins{{{ins}}}" if ins else ""), " ".join(o[len(o) - s:]) if s else ""]
                replaced.append((a, b, " ".join(x for x in parts if x)))
            else:
                replaced.append((a, b, new))
            taken.append((a, b))
            continue
        where = ""
        if can:
            add(a, "{\\color{PRred}")
            add(b, f"}}\\PRtag{{{f['n']}}}")
            taken.append((a, b))
        elif inline_ok and inline[b] and free(b, b + 1) and free(b - 1, b):
            add(b, f"\\PRtag{{{f['n']}}}")
        else:
            where = f"\\textit{{At: {esc(src)[:160]}}} -- " if len(esc(src)) <= 160 else ""
        at = next_block(text, block, b)
        if at is None:
            unplaced.append(f)
            continue
        extra = " \\textit{(second reviewer unsure)}" if f.get("verdict") == "uncertain" else ""
        add(at, f"\n\\PRnote{{{f['n']}}}{{{f['pass']}}}{{{where}{esc(f['problem'])} "
                f"\\textbf{{Fix:}} {esc(f['suggestion'])}{extra}}}\n")

    out, pos = [], 0
    repl = {a: (b, s) for a, b, s in replaced}
    for p in sorted(set(inserts) | set(repl)):
        if p < pos:
            continue
        out.append(text[pos:p])
        # Close groups before opening the next one at the same position.
        out += sorted(inserts.get(p, []), key=lambda s: (s.startswith("{"), s.startswith("\n")))
        pos = p
        if p in repl:
            pos, s = repl[p]
            out.append(s)
    return "".join(out) + text[pos:], unplaced


def cover(findings: list[dict], unplaced: list[dict], failures: list[str]) -> str:
    fixed = sum(f["applied"] for f in findings)
    s = ("\n{\\thispagestyle{empty}\\noindent\\sffamily{\\Large\\bfseries Proofreading copy}\\par\\medskip\\noindent "
         f"{fixed} corrections already made, {len(findings) - fixed} points for you to decide.\\par\\medskip\\noindent "
         "\\PRdel{removed text} \\PRins{inserted text}\\par\\noindent "
         "\\PRmark{text with a comment}\\PRtag{1}, explained in the box numbered [1] below the paragraph\\par")
    if failures:
        s += "\\medskip\\noindent\\textbf{Not fully checked:} " + "; ".join(esc(x[:120]) for x in failures) + "\\par"
    for f in unplaced:
        s += f"\\PRnote{{{f['n']}}}{{{f['pass']}}}{{{esc(f['file'])}: {esc(f['problem'])} \\textbf{{Fix:}} {esc(f['suggestion'])}}}"
    return s + "\\clearpage\\setcounter{page}{1}}\n"


def engine(text: str) -> str:
    m = re.search(r"%\s*!TEX\s+(?:TS-)?program\s*=\s*(\w+)", text, re.I)
    name = m[1].lower() if m else ""
    if name == "xelatex":
        return "-xelatex"
    if name == "lualatex" or re.search(r"^[^%\n]*\\usepackage(?:\[[^\]]*\])?\{[^}]*(?:fontspec|unicode-math)", text, re.M):
        return "-lualatex"
    return "-pdf"


def compile_pdf(folder: Path, main: str, dest: Path) -> tuple[bool, str]:
    """Compile without shell escape or project rc files. Returns (clean, first error)."""
    path = folder / main
    with tempfile.TemporaryDirectory() as tmp:
        try:
            subprocess.run(["latexmk", "-norc", engine(path.read_text(errors="replace")), "-interaction=nonstopmode",
                            "-no-shell-escape", "-f", f"-outdir={tmp}", path.name],
                           cwd=path.parent, capture_output=True, timeout=300)
        except (OSError, subprocess.TimeoutExpired) as exc:
            return False, str(exc)
        log = Path(tmp, path.stem + ".log")
        errors = re.findall(r"^! .*", log.read_text(errors="replace"), re.M) if log.exists() else ["no log"]
        pdf = Path(tmp, path.stem + ".pdf")
        if not pdf.exists():
            return False, errors[0] if errors else "no PDF produced"
        shutil.copy(pdf, dest)
        return not errors, errors[0] if errors else ""


def build(latex_dir: Path, files: dict[str, str], findings: list[dict], failures: list[str], out: Path) -> str:
    """Write out/marked and out/marked.pdf, falling back to plainer markup if LaTeX objects."""
    main = next(iter(files))
    n = 0
    for f in findings:
        f["n"] = 0
        if not f["applied"]:
            n += 1
            f["n"] = n
    note = ""
    for inline_ok in (True, False):
        dest = out / "marked"
        shutil.rmtree(dest, ignore_errors=True)
        shutil.copytree(latex_dir, dest, symlinks=True, ignore=shutil.ignore_patterns(".git"))
        unplaced, texts = [], {}
        for name, text in files.items():
            texts[name], un = mark(text, [f for f in findings if f["file"] == name], inline_ok)
            unplaced += un
        head, body = texts[main].split("\\begin{document}", 1)
        texts[main] = head + PREAMBLE + "\\begin{document}" + cover(findings, unplaced, failures) + body
        for name, text in texts.items():
            (dest / name).write_text(text, encoding="utf-8")
        clean, err = compile_pdf(dest, main, out / "marked.pdf")
        if clean:
            return note or "ok"
        note = f"inline marks disabled because LaTeX reported: {err}"
    return f"compiled with errors: {err}"


if __name__ == "__main__":
    import thesis_proof as tp
    src = tp.load(Path(sys.argv[1]))
    found = json.loads(Path(sys.argv[2]).read_text())["findings"]
    target = Path(sys.argv[3])
    target.mkdir(parents=True, exist_ok=True)
    print(build(src.root, src.files, found, [], target))
