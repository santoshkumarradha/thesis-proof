package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Environments in which ordinary running text appears.
var proseEnvs = map[string]bool{"document": true, "abstract": true, "quote": true, "quotation": true, "itemize": true, "enumerate": true,
	"description": true, "center": true, "flushleft": true, "theorem": true, "lemma": true, "proof": true, "definition": true,
	"remark": true, "example": true, "corollary": true, "proposition": true}

var listEnvs = map[string]bool{"itemize": true, "enumerate": true, "description": true}

var verbatimEnvs = map[string]bool{"verbatim": true, "lstlisting": true, "minted": true, "comment": true, "Verbatim": true}

// scan reports, for every byte offset, whether inline markup may be inserted
// there and whether a note between paragraphs may be.
func scan(t string) (inline, block []bool) {
	n := len(t)
	inline, block = make([]bool, n+1), make([]bool, n+1)
	isMain := strings.Contains(t, `\begin{document}`)
	depth, math := 0, ""
	var envs []string
	items := []bool{} // for each open environment: has an \item been seen?
	set := func(i int) {
		if depth > 0 || math != "" {
			return
		}
		in, bl, doc := true, true, !isMain
		for k, e := range envs {
			in = in && proseEnvs[e]
			bl = bl && (e == "document" || e == "abstract" || (listEnvs[e] && items[k]))
			doc = doc || e == "document"
		}
		inline[i], block[i] = in && doc, bl && doc
	}
	isLetter := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '@' }
	for i := 0; i < n; {
		set(i)
		switch c := t[i]; {
		case c == '%':
			for i < n && t[i] != '\n' {
				i++
			}
		case c == '\\' && i+1 < n:
			j := i + 1
			if isLetter(t[j]) {
				for j < n && isLetter(t[j]) {
					j++
				}
				if j < n && t[j] == '*' {
					j++
				}
			} else {
				j++
			}
			cmd := t[i:j]
			switch {
			case strings.TrimSuffix(cmd, "*") == `\verb` && j < n:
				if k := strings.IndexByte(t[j+1:], t[j]); k >= 0 {
					j += k + 2
				}
			case cmd == `\(`:
				math = `\)`
			case cmd == `\[`:
				math = `\]`
			case cmd == math:
				math = ""
			case cmd == `\begin` || cmd == `\end`:
				if j < n && t[j] == '{' {
					if k := strings.IndexByte(t[j:], '}'); k > 0 {
						name := t[j+1 : j+k]
						j += k + 1
						if cmd == `\begin` {
							envs, items = append(envs, name), append(items, false)
							if verbatimEnvs[name] {
								if e := strings.Index(t[j:], `\end{`+name+`}`); e >= 0 {
									j += e
								}
							} else {
								j = skipArgs(t, j)
							}
						} else {
							for k := len(envs) - 1; k >= 0; k-- {
								if envs[k] == name {
									envs, items = envs[:k], items[:k]
									break
								}
							}
						}
					}
				}
			case cmd == `\iffalse`:
				if e := matchingFi(t, j); e > 0 {
					j = e
				}
			case math == "":
				if cmd == `\item` && len(items) > 0 {
					items[len(items)-1] = true
				}
				j = skipArgs(t, j)
			}
			i = j
		case c == '$':
			tok := "$"
			if strings.HasPrefix(t[i:], "$$") && math != "$" {
				tok = "$$"
			}
			if math == tok {
				math = ""
			} else if math == "" {
				math = tok
			}
			i += len(tok)
		default:
			if c == '{' {
				depth++
			} else if c == '}' && depth > 0 {
				depth--
			}
			i++
		}
	}
	set(n)
	return
}

// skipArgs steps over the [..] and {..} arguments that follow a command.
func skipArgs(t string, j int) int {
	for {
		k, nl := j, 0
		for k < len(t) && (t[k] == ' ' || t[k] == '\t' || t[k] == '\n') {
			if t[k] == '\n' {
				nl++
			}
			k++
		}
		if nl > 1 || k >= len(t) || (t[k] != '{' && t[k] != '[') {
			return j
		}
		end := closing(t, k)
		if end < 0 {
			return j
		}
		j = end
	}
}

func closing(t string, i int) int {
	want := byte('}')
	if t[i] == '[' {
		want = ']'
	}
	depth := 0
	for j := i; j < len(t); j++ {
		switch t[j] {
		case '\\':
			j++
			continue
		case '{':
			depth++
		case '}':
			depth--
		}
		if depth < 0 {
			return -1
		}
		if j > i && t[j] == want && depth == 0 {
			return j + 1
		}
	}
	return -1
}

var texEsc = map[rune]string{'\\': `\textbackslash{}`, '{': `\{`, '}': `\}`, '$': `\$`, '&': `\&`, '#': `\#`, '%': `\%`, '_': `\_`,
	'^': `\textasciicircum{}`, '~': `\textasciitilde{}`, '<': `\textless{}`, '>': `\textgreater{}`, '|': `\textbar{}`, '`': `'`,
	'‘': "`", '’': "'", '“': "``", '”': "''", '–': "--", '—': "---", '…': "...", '→': `\ensuremath{\rightarrow}`, '×': `\ensuremath{\times}`, '≥': `\ensuremath{\ge}`, '≤': `\ensuremath{\le}`, '≠': `\ensuremath{\ne}`,
	'≈': `\ensuremath{\approx}`, '−': "-", '\u00a0': " ", 'α': `\ensuremath{\alpha}`, 'β': `\ensuremath{\beta}`, 'γ': `\ensuremath{\gamma}`, 'δ': `\ensuremath{\delta}`, 'ε': `\ensuremath{\epsilon}`, 'θ': `\ensuremath{\theta}`,
	'λ': `\ensuremath{\lambda}`, 'μ': `\ensuremath{\mu}`, 'π': `\ensuremath{\pi}`, 'σ': `\ensuremath{\sigma}`, 'τ': `\ensuremath{\tau}`, 'φ': `\ensuremath{\phi}`, 'Δ': `\ensuremath{\Delta}`, 'Σ': `\ensuremath{\Sigma}`, '²': "2", '±': `\ensuremath{\pm}`, '•': "-",
	'ℬ': "B", 'ℰ': "E", 'ℱ': "F", 'ℋ': "H", 'ℐ': "I", 'ℒ': "L", 'ℳ': "M", 'ℛ': "R", 'ℝ': "R", 'ℕ': "N", '𝟙': "1", 'ℓ': "l",
	'ρ': `\ensuremath{\rho}`, 'η': `\ensuremath{\eta}`, 'ω': `\ensuremath{\omega}`, 'Φ': `\ensuremath{\Phi}`, 'Ω': `\ensuremath{\Omega}`,
	'∈': `\ensuremath{\in}`, '∞': `\ensuremath{\infty}`, '∘': `\ensuremath{\circ}`, '⇒': `\ensuremath{\Rightarrow}`, '√': "sqrt ", '₀': "0", '₁': "1", '₂': "2", '‑': "-"}

// esc makes arbitrary text safe to typeset with any LaTeX engine.
func esc(s string) string {
	var b strings.Builder
	open := false
	for _, r := range strings.Join(strings.Fields(s), " ") {
		if r == '"' {
			if open = !open; open {
				b.WriteString("``")
			} else {
				b.WriteString("''")
			}
		} else if e, ok := texEsc[r]; ok {
			b.WriteString(e)
		} else if r < 128 || (r >= 'À' && r <= 'ſ' && r != '÷') {
			b.WriteRune(r)
		} else if r >= 0x1D400 && r <= 0x1D6A3 { // styled maths letters: print the plain letter
			b.WriteByte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"[(r-0x1D400)%52])
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

const markupPreamble = `
% --- added by thesis-proof ---
\makeatletter
\@ifpackageloaded{xcolor}{}{\usepackage{xcolor}}
\@ifpackageloaded{ulem}{}{\usepackage[normalem]{ulem}}
\@ifpackageloaded{graphicx}{}{\usepackage{graphicx}}
\AtBeginDocument{\@ifpackageloaded{hyperref}%
  {\def\PRlink#1#2{{\hypersetup{pdfborder={0 0 0}}\hyperlink{#1}{#2}}}\def\PRtarget#1{\raisebox{2ex}[0pt][0pt]{\hypertarget{#1}{}}}}%
  {\def\PRlink#1#2{#2}\def\PRtarget#1{}}}
\makeatother
\definecolor{PRmust}{RGB}{196,30,30}
\definecolor{PRshould}{RGB}{176,98,0}
\definecolor{PRcould}{RGB}{96,96,104}
\definecolor{PRnew}{RGB}{0,84,180}
\definecolor{PRok}{RGB}{20,122,70}
\newcommand{\PRclaim}[5]{\par\vskip 5pt\noindent\begin{minipage}[t]{0.17\linewidth}\footnotesize\sffamily\bfseries
  \raisebox{0.15ex}{\color{#1}\rule{5pt}{5pt}}\enspace\textcolor{#1}{#2}\end{minipage}\hfill
  \begin{minipage}[t]{0.81\linewidth}\footnotesize\sffamily\raggedright{\bfseries #3}\par #4\par{\scriptsize\color{PRcould}#5\par}\end{minipage}\par}
\newcommand{\PRdel}[1]{\leavevmode{\color{PRmust}\sout{#1}}}
\newcommand{\PRins}[1]{\leavevmode{\color{PRnew}#1}}
\newcommand{\PRtag}[2]{\textsuperscript{\normalfont\sffamily\bfseries\color{#1}\PRlink{PRd:#2}{#2}}}
\newcommand{\PRrule}[2]{\par\noindent{\color{#1}\vrule width 1.4pt}\hspace{7pt}%
  \parbox{\dimexpr\linewidth-9pt\relax}{\normalfont\footnotesize\sffamily\raggedright #2}\par}
\newcommand{\PRnote}[3]{\par\nobreak\vskip 2pt\PRrule{#1}{{\bfseries\color{#1}\PRlink{PRd:#2}{#2}}\enspace #3}\vskip 4pt}
\newcommand{\PRdetail}[5]{\par\vskip 7pt\PRrule{#1}{\PRtarget{PRd:#2}{\bfseries\color{#1}#2\enspace #3}\hfill{\color{PRcould}#4}\\[1pt]#5}}
`

var (
	reBlocky   = regexp.MustCompile(`\\(?:begin|end|item|chapter|(?:sub)*section|paragraph|input|include|par|label|footnote)\b|\n[ \t]*\n`)
	reNoStrike = regexp.MustCompile(`[\\{}$&#^_%]`)
	reParaEnd  = regexp.MustCompile(`\n[ \t]*\r?\n|\\end\{(?:document|abstract|itemize|enumerate|description)\}|\\(?:chapter|section|subsection|item)\b|$`)
)

// diffWords trims the words shared at both ends of a replacement.
func diffWords(old, new string) (pre, del, ins, post string) {
	o, w := strings.Fields(old), strings.Fields(new)
	p := 0
	for p < len(o) && p < len(w) && o[p] == w[p] {
		p++
	}
	s := 0
	for s < len(o)-p && s < len(w)-p && o[len(o)-1-s] == w[len(w)-1-s] {
		s++
	}
	j := func(x []string) string { return strings.Join(x, " ") }
	return j(o[:p]), j(o[p : len(o)-s]), j(w[p : len(w)-s]), j(o[len(o)-s:])
}

var (
	rePlainCmd = regexp.MustCompile(`\\(?:chapter|(?:sub)*section|(?:sub)?paragraph|caption|emph|text\w*|mathrm|mathbf|mathit|mbox|underline)\*?\s*\{([^{}]*)\}`)
	rePlainRef = regexp.MustCompile(`~?\\(?:\w*ref|\w*cite\w*)\*?(?:\[[^\]]*\])*\{([^{}]*)\}`)
	rePlainEsc = regexp.MustCompile(`\\([%&#_$])`)
)

var greek = map[string]string{"alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ε", "varepsilon": "ε", "theta": "θ",
	"lambda": "λ", "mu": "μ", "pi": "π", "sigma": "σ", "tau": "τ", "phi": "φ", "Delta": "Δ", "Sigma": "Σ", "times": "×", "leq": "≤", "le": "≤",
	"geq": "≥", "ge": "≥", "neq": "≠", "approx": "≈", "pm": "±", "to": "→", "rightarrow": "→", "ldots": "…", "dots": "…"}

var reGreek = func() *regexp.Regexp {
	var names []string
	for k := range greek {
		names = append(names, k)
	}
	return regexp.MustCompile(`\\(?:` + strings.Join(names, "|") + `)\b`)
}()

// plain turns a source excerpt into something pleasant to read in a note.
func plain(s string) string {
	for range 3 {
		s = rePlainCmd.ReplaceAllString(s, "$1")
	}
	s = reGreek.ReplaceAllStringFunc(s, func(m string) string { return greek[m[1:]] })
	s = rePlainRef.ReplaceAllString(s, " [$1]")
	s = strings.NewReplacer("``", "“", "''", "”", "---", "—", "--", "–", "~", " ", `\,`, " ").Replace(s)
	s = strings.ReplaceAll(strings.ReplaceAll(s, `\$`, "\x00"), "$", "")
	return strings.ReplaceAll(rePlainEsc.ReplaceAllString(s, "$1"), "\x00", "$")
}

type insert struct {
	pos, rank, end int // rank orders insertions at one position; end>0 replaces text up to end
	s              string
}

var (
	reHolder   = regexp.MustCompile(`\\(caption|chapter|(?:sub)*section|(?:sub)?paragraph)(\*?)\s*`)
	reOwnLabel = regexp.MustCompile(`\\label\s*\{[^{}]*\}`)
)

// place is a caption or heading that can show a note's number.
type place struct {
	open, close int // its braces
	short       int // where to add a short form without the number, for the contents pages; -1 if not needed
	heading     bool
}

// group returns the position of the bracket that closes the one at i.
func group(s string, i int, open, shut byte) int {
	depth, braces := 0, 0
	for j := i; j < len(s); j++ {
		switch {
		case s[j] == '\\':
			j++
		case s[j] == open && (open == '{' || braces == 0):
			depth++
		case s[j] == shut && (open == '{' || braces == 0):
			if depth--; depth == 0 {
				return j
			}
		case s[j] == '{':
			braces++
		case s[j] == '}':
			braces--
		}
	}
	return -1
}

// holder finds the caption or heading around a position, or the caption of the table or figure around it.
func holder(clean string, pos int) (place, bool) {
	from, to := -1, -1
	for _, m := range reFloat.FindAllStringSubmatchIndex(clean, -1) {
		if end := strings.Index(clean[m[0]:], `\end{`+clean[m[2]:m[3]]+`}`); end >= 0 && m[0] <= pos && pos < m[0]+end {
			from, to = m[0], m[0]+end
		}
	}
	for _, m := range reHolder.FindAllStringSubmatchIndex(clean, -1) {
		i, short := m[1], m[1]
		if m[4] != m[5] {
			short = -1
		}
		if i < len(clean) && clean[i] == '[' {
			if i = group(clean, i, '[', ']'); i < 0 {
				continue
			}
			for i++; i < len(clean) && (clean[i] == ' ' || clean[i] == '\n'); i++ {
			}
			short = -1
		}
		if i >= len(clean) || clean[i] != '{' {
			continue
		}
		end := group(clean, i, '{', '}')
		if end < 0 {
			continue
		}
		caption := clean[m[2]:m[3]] == "caption"
		if (m[0] <= pos && pos <= end) || (caption && m[0] >= from && end <= to) {
			return place{i, end, short, !caption}, true
		}
	}
	return place{}, false
}

// near finds the closest safe place for a number when the quoted text cannot be coloured: right after it,
// or for a displayed formula at the end of the words before it. It returns -1 if the paragraph has none.
func near(clean string, inline []bool, fixed [][2]int, f *Finding) int {
	ok := func(i int) bool {
		if i <= 0 || i >= len(clean) || !inline[i] {
			return false
		}
		if i != f.B && (!inline[i-1] || unicode.IsSpace(rune(clean[i-1])) || !unicode.IsSpace(rune(clean[i])) && !strings.ContainsRune(".,;:)", rune(clean[i]))) {
			return false
		}
		for _, x := range fixed {
			if i > x[0] && i < x[1] {
				return false
			}
		}
		return true
	}
	for i := f.B; i < len(clean) && i < f.B+80 && !strings.HasPrefix(clean[i:], "\n\n") && !strings.HasPrefix(clean[i:], `\end`) && !strings.HasPrefix(clean[i:], `\]`) && !strings.HasPrefix(clean[i:], "$$"); i++ {
		if ok(i) {
			return i
		}
	}
	for i := f.A; i > 0 && i > f.A-600 && !strings.HasPrefix(clean[i:], "\n\n"); i-- {
		if ok(i) {
			return i
		}
	}
	return -1
}

// markFile writes the markup for one file. With inline=false only notes are added.
func markFile(clean, orig string, fs []*Finding, figs []*Figure, inlineOK bool) string {
	inline, block := scan(clean)
	var ins []insert
	var taken [][2]int
	var fixed [][2]int
	for _, f := range fs {
		if f.Applied {
			fixed = append(fixed, [2]int{f.A, f.B})
		}
	}
	named, held := map[int]bool{}, map[int]bool{}
	free := func(a, b int) bool {
		for _, t := range taken {
			if a < t[1] && b > t[0] {
				return false
			}
		}
		return true
	}
	fs = append([]*Finding(nil), fs...)
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].Applied != fs[j].Applied {
			return fs[i].Applied
		}
		if fs[i].A != fs[j].A {
			return fs[i].A < fs[j].A
		}
		return fs[i].B > fs[j].B
	})
	noteAt := func(pos int) int {
		for _, m := range reParaEnd.FindAllStringIndex(clean[pos:], -1) {
			if block[pos+m[0]] {
				return pos + m[0]
			}
		}
		return -1
	}
	for _, f := range fs {
		src := orig[f.A:f.B]
		can := inlineOK && inline[f.A] && inline[f.B] && !reBlocky.MatchString(src) && free(f.A, f.B)
		if f.Applied {
			s := f.Replacement
			if can && !reNoStrike.MatchString(src+s) {
				pre, del, in, post := diffWords(src, s)
				var parts []string
				for _, p := range [][2]string{{"", pre}, {`\PRdel`, del}, {`\PRins`, in}, {"", post}} {
					if p[1] != "" && p[0] != "" {
						parts = append(parts, p[0]+"{"+p[1]+"}")
					} else if p[1] != "" {
						parts = append(parts, p[1])
					}
				}
				s = strings.Join(parts, " ")
			}
			ins = append(ins, insert{f.A, 4, f.B, s})
			taken = append(taken, [2]int{f.A, f.B})
			continue
		}
		if !f.InText() {
			continue
		}
		// Every note's number must be visible at the place it is about.
		tag := func(pos, rank int, robust bool) {
			s := fmt.Sprintf(`\PRtag{%s}{%d}`, "PR"+f.Severity, f.N)
			if robust {
				s = `\protect` + s
			}
			if held[pos] && robust {
				s = `\protect\textsuperscript{,\,}` + s
			} else if held[pos] {
				s = `\textsuperscript{,\,}` + s
			}
			held[pos] = true
			ins = append(ins, insert{pos, rank, 0, s})
		}
		color := "PR" + f.Severity
		note := esc(f.Title)
		switch {
		case can:
			ins = append(ins, insert{f.A, 3, 0, `\leavevmode{\color{` + color + `}`}, insert{f.B, 0, 0, "}"})
			tag(f.B, 1, false)
			taken = append(taken, [2]int{f.A, f.B})
		default:
			// Captions and headings carry the number at their end, and a table or figure in its caption.
			h, ok := holder(clean, f.A)
			placed := false
			if ok && inlineOK {
				if h.short >= 0 && !named[h.short] {
					named[h.short] = true
					ins = append(ins, insert{h.short, 0, 0, "[{" + reOwnLabel.ReplaceAllString(orig[h.open+1:h.close], "") + "}]"})
				}
				tag(h.close, 1, true)
				placed = h.heading
			} else if at := near(clean, inline, fixed, f); inlineOK && at >= 0 {
				tag(at, 1, false)
				placed = true
			}
			if !placed { // a table or figure may float away from its note, so say what the note is about
				note = "{\\itshape " + esc(clip(strings.TrimRight(plain(f.Quote), ` .:;,\`), 60)) + "}: " + note
			}
		}
		if at := noteAt(f.B); at >= 0 {
			ins = append(ins, insert{at, 2, 0, fmt.Sprintf("\n\\PRnote{%s}{%d}{%s}\n", color, f.N, note)})
		}
	}
	for _, g := range figs {
		if at := noteAt(g.B); at >= 0 {
			ins = append(ins, insert{at, 2, 0, fmt.Sprintf("\n\\PRnote{PRnew}{F%d}{Suggested figure: %s (shown at the back)}\n", g.N, esc(g.Title))})
		}
	}
	sort.SliceStable(ins, func(i, j int) bool {
		if ins[i].pos != ins[j].pos {
			return ins[i].pos < ins[j].pos
		}
		return ins[i].rank < ins[j].rank
	})
	var b strings.Builder
	pos := 0
	for _, x := range ins {
		if x.pos < pos {
			continue
		}
		b.WriteString(orig[pos:x.pos])
		b.WriteString(x.s)
		pos = max(x.pos, x.end)
	}
	b.WriteString(orig[pos:])
	return b.String()
}

func frontPage(r *Result) string {
	var b strings.Builder
	n := r.counts()
	b.WriteString("\n{\\normalfont\\thispagestyle{empty}\\setlength{\\parindent}{0pt}\\setlength{\\parskip}{0pt}\\sffamily\\raggedright\n{\\Large\\bfseries Proofreading copy}\\par\\vskip 10pt\n")
	fmt.Fprintf(&b, "{\\color{PRmust}\\bfseries %d} to fix\\quad{\\color{PRshould}\\bfseries %d} to consider\\quad{\\color{PRcould}\\bfseries %d} minor\\quad%d to judge\\quad{\\color{PRnew}\\bfseries %d} corrected\\par\n", n["must"], n["should"], n["could"], n["judge"], n["fixed"])
	b.WriteString("\\vskip 16pt{\\bfseries How to read this copy}\\par\\vskip 4pt{\\small\\PRdel{removed} \\PRins{added}: a correction already made\\par\\vskip 2pt{\\color{PRmust}Red text}: fix this\\quad{\\color{PRshould}Amber text}: consider this\\par\\vskip 2pt A short note follows the paragraph. The same number at the back gives the full explanation.\\par}\n")
	if n := claimCounts(r.Claims); len(r.Claims) > 0 {
		fmt.Fprintf(&b, "\\vskip 16pt{\\bfseries Main claims}\\par\\vskip 4pt{\\small Of %d main claims, {\\color{PRok}\\bfseries %d} are supported as worded, {\\color{PRshould}\\bfseries %d} partly and {\\color{PRmust}\\bfseries %d} not at all.", len(r.Claims), n["supported"], n["partly"], n["unsupported"])
		if n["unchecked"] > 0 {
			fmt.Fprintf(&b, " %d could not be checked.", n["unchecked"])
		}
		b.WriteString(" The map is at the back.\\par}\n")
	}
	if len(r.References) > 0 {
		ok, wrong, unknown := refCounts(r.References)
		fmt.Fprintf(&b, "\\vskip 16pt{\\bfseries References}\\par\\vskip 4pt{\\small {\\color{PRok}\\bfseries %d} found, {\\color{PRmust}\\bfseries %d} with a problem, %d could not be found. Details are at the back.\\par}\n", ok, wrong, unknown)
	}
	if len(r.Priorities) > 0 {
		b.WriteString("\\vskip 16pt{\\bfseries Start here}\\par\n")
		for _, p := range r.Priorities {
			fmt.Fprintf(&b, "\\PRdetail{PR%s}{%d}{%s}{}{%s}\n", p.F.Severity, p.F.N, esc(p.F.Title), esc(p.Why))
		}
	}
	for _, w := range r.Warnings {
		if strings.HasPrefix(w, "NOT REVIEWED") {
			fmt.Fprintf(&b, "\\vskip 6pt{\\small\\color{PRmust}%s\\par}\n", esc(w))
		}
	}
	if len(r.Failures) > 0 {
		fmt.Fprintf(&b, "\\vskip 16pt{\\bfseries Incomplete}\\par\\vskip 4pt{\\small %d checks did not finish, so parts of this thesis were not fully reviewed. See report.md.\\par}\n", len(r.Failures))
	}
	b.WriteString("\\clearpage\\setcounter{page}{1}}\n")
	return b.String()
}

func backPages(r *Result, src *Source) string {
	var b strings.Builder
	b.WriteString("\n\\clearpage\\markboth{Proofreading notes}{Proofreading notes}\n{\\normalfont\\setlength{\\parindent}{0pt}\\setlength{\\parskip}{0pt}\\sffamily\\raggedright\n")
	if len(r.Figures) > 0 {
		b.WriteString("{\\Large\\bfseries Suggested figures}\\par\\vskip 4pt{\\small Drafts for you to accept, change or ignore. They are not part of your thesis. Editable TikZ sources are in the figures folder.\\par}\n")
		for _, g := range r.Figures {
			fmt.Fprintf(&b, "\\vskip 14pt\\begin{minipage}{\\linewidth}\\PRtarget{PRd:F%d}{\\bfseries\\color{PRnew}F%d\\enspace %s}\\par\\vskip 6pt{\\centering\\includegraphics[width=0.92\\linewidth,height=0.38\\textheight,keepaspectratio]{proof-figure-%d.pdf}\\par}\\vskip 5pt{\\footnotesize %s\\par\\vskip 2pt{\\color{PRcould}For %s, line %d. %s}\\par}\\end{minipage}\\par\n",
				g.N, g.N, esc(g.Title), g.N, esc(g.Caption), esc(g.File), g.Line, esc(g.Why))
		}
		b.WriteString("\\clearpage\n")
	}
	if len(r.Claims) > 0 {
		b.WriteString("{\\Large\\bfseries Where your main claims are supported}\\par\\vskip 4pt{\\small Each claim was traced to the strongest evidence inside the thesis.\\par}\\vskip 6pt\n")
		look := map[string][2]string{"supported": {"PRok", "Supported"}, "partly": {"PRshould", "Partly"}, "unsupported": {"PRmust", "No evidence"}, "unchecked": {"PRcould", "Not checked"}}
		for _, c := range r.Claims {
			ev := "no evidence found in the thesis"
			if c.EvFile != "" {
				ev = fmt.Sprintf("evidence: %s, line %d", c.EvFile, c.EvLine)
			}
			l := look[c.Status]
			fmt.Fprintf(&b, "\\PRclaim{%s}{%s}{%s}{%s}{%s, line %d; %s}\n", l[0], l[1], esc(plain(c.Claim)), esc(plain(c.Note)), esc(c.File), c.Line, esc(ev))
		}
		b.WriteString("\\clearpage\n")
	}
	if len(r.Questions) > 0 {
		b.WriteString("{\\Large\\bfseries Questions to prepare for}\\par\\vskip 4pt{\\small What an examiner is likely to ask, hardest first, and what your thesis already says.\\par}\\vskip 6pt\n")
		look := map[string][2]string{"yes": {"PRok", "Answered"}, "partly": {"PRshould", "Partly"}, "no": {"PRmust", "Open"}}
		for _, q := range r.Questions {
			at := "Tests: " + strings.TrimRight(q.Why, ". ") + "."
			if q.File != "" {
				at += fmt.Sprintf(" Reread %s, line %d.", q.File, q.Line)
			}
			l := look[q.Answered]
			fmt.Fprintf(&b, "\\PRclaim{%s}{%s}{%s}{%s}{%s}\n", l[0], l[1], esc(plain(q.Question)), esc(plain(q.Answer)), esc(plain(at)))
		}
		b.WriteString("\\clearpage\n")
	}
	started := false
	for _, x := range r.References {
		if x.Status != "not-found" && x.Status != "unchecked" {
			continue
		}
		if !started {
			b.WriteString("{\\Large\\bfseries Sources that could not be found}\\par\\vskip 4pt{\\small Neither public registries nor a web search turned these up. That is common for theses, reports and older books, so check them yourself.\\par}\\vskip 8pt\n")
			started = true
		}
		fmt.Fprintf(&b, "{\\footnotesize\\hangindent=12pt\\hangafter=1 {\\bfseries %s}\\enspace %s\\par}\\vskip 4pt\n", esc(x.Key), esc(plain(x.Entry)))
	}
	if started {
		b.WriteString("\\clearpage\n")
	}
	b.WriteString("{\\Large\\bfseries Notes in detail}\\par\n")
	section := func(head, intro string, keep func(*Finding) bool) {
		started := false
		for _, name := range src.Order {
			fileShown := false
			for _, f := range r.Findings {
				if f.File != name || f.Applied || !keep(f) {
					continue
				}
				if !started && head != "" {
					fmt.Fprintf(&b, "\\par\\ifdim\\dimexpr\\pagegoal-\\pagetotal\\relax<110pt\\clearpage\\fi\\vskip 22pt{\\large\\bfseries %s}\\par\\nobreak\\vskip 3pt{\\small %s\\par}\n", head, intro)
				}
				started = true
				if !fileShown {
					fmt.Fprintf(&b, "\\vskip 12pt{\\small\\bfseries\\color{PRcould}%s\\par}\\nobreak\n", esc(name))
					fileShown = true
				}
				body := ""
				body = "{\\itshape " + esc(clip(plain(f.Quote), 220)) + "}\\\\[2pt]" + esc(plain(f.Problem))
				if f.Suggestion != "" {
					body += "\\\\[2pt]{\\bfseries Suggestion:} " + esc(plain(f.Suggestion))
				}
				if f.Verdict == "uncertain" && f.Reason != "" {
					body += "\\\\[2pt]{\\color{PRcould}Why uncertain: " + esc(f.Reason) + "}"
				}
				fmt.Fprintf(&b, "\\PRdetail{PR%s}{%d}{%s}{line %d}{%s}\n", f.Severity, f.N, esc(f.Title), f.Line, body)
			}
		}
	}
	section("", "", func(f *Finding) bool { return f.InText() })
	section("Minor points", "Not marked in the text.", func(f *Finding) bool { return !f.InText() && f.Verdict != "uncertain" && f.Verdict != "" })
	section("Your judgement needed", "The second check could not settle these from the thesis alone, or did not run.", func(f *Finding) bool {
		return !f.InText() && (f.Verdict == "uncertain" || f.Verdict == "")
	})
	shown := false
	for _, f := range r.Findings {
		if !f.Applied {
			continue
		}
		if !shown {
			b.WriteString("\\vskip 22pt{\\large\\bfseries Corrections already made}\\par\\vskip 6pt\n")
			shown = true
		}
		fmt.Fprintf(&b, "{\\footnotesize\\PRdel{%s} \\PRins{%s}\\quad{\\color{PRcould}%s, line %d}\\par}\\vskip 2pt\n", esc(f.Quote), esc(f.Replacement), esc(f.File), f.Line)
	}
	b.WriteString("}\n")
	return b.String()
}

// markAll returns the marked text of every reviewed file.
func markAll(src *Source, r *Result, inlineOK bool) map[string]string {
	out := map[string]string{}
	for _, name := range src.Order {
		if src.Preamble[name] {
			continue
		}
		var fs []*Finding
		for _, f := range r.Findings {
			if f.File == name {
				fs = append(fs, f)
			}
		}
		// A repeat of an issue keeps its mark, under the number of the note that explains it.
		for _, f := range r.Merged {
			l := f.Lead
			if l == nil || f.File != name || (l.File == name && l.A < f.B+300 && f.A < l.B+300) {
				continue
			}
			again := *f
			again.N, again.Severity, again.Verdict = l.N, l.Severity, l.Verdict
			again.Title = "Same issue: " + l.Title
			fs = append(fs, &again)
		}
		var gs []*Figure
		for _, g := range r.Figures {
			if g.File == name {
				gs = append(gs, g)
			}
		}
		out[name] = markFile(src.Clean[name], src.Text[name], fs, gs, inlineOK)
	}
	main := src.Order[0]
	t := out[main]
	c := blankComments(t)
	if i := strings.LastIndex(c, `\end{document}`); i >= 0 {
		t = t[:i] + backPages(r, src) + t[i:]
	}
	if i := strings.Index(c, `\begin{document}`); i >= 0 {
		j := i + len(`\begin{document}`)
		t = t[:i] + markupPreamble + t[i:j] + frontPage(r) + t[j:]
	}
	out[main] = t
	return out
}
