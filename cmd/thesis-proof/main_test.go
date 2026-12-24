package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func at(t string, sub string) int { return strings.Index(t, sub) }

func TestScanKeepsMarkupOutOfUnsafePlaces(t *testing.T) {
	src := "Plain words \\cite[p. 3]{key} and $x + y$ more.\n\n\\begin{table}\ninside table\n\\end{table}\n\n\\section{A heading}\nLast \\verb|a {b| end % note\n\n"
	inline, block := scan(src)
	for _, ok := range []string{"Plain", "words", "more.", "Last", "end %"} {
		if !inline[at(src, ok)] {
			t.Errorf("%q should allow markup", ok)
		}
	}
	for _, bad := range []string{"p. 3", "key", "x + y", "inside table", "heading", "b| end", "note"} {
		if inline[at(src, bad)] {
			t.Errorf("%q must not allow markup", bad)
		}
	}
	if block[at(src, "inside table")] {
		t.Error("notes must not go inside a table")
	}
}

func TestLocateNeedsTheExactQuote(t *testing.T) {
	x := "We ran five\ntests.\n\n\nWe ran five tests."
	s := &Source{Clean: map[string]string{"a": x}}
	if a, _, unique, ok := s.locate("a", "ran five tests", 1); !ok || a != 3 || !unique {
		t.Error("should match across a line break, nearest the given line")
	}
	if _, _, _, ok := s.locate("a", "ran six tests", 1); ok {
		t.Error("an invented quote must be rejected")
	}
}

func TestSafeFix(t *testing.T) {
	cases := []struct {
		old, new string
		ok       bool
	}{
		{"models localy", "models locally", true},
		{"does effect accuracy", "does not affect accuracy", false}, // negation
		{"reduced by 42", "reduced by 24", false},                   // number
		{"see \\ref{a}", "see a", false},                            // command removed
		{"$x$ are", "$y$ are", false},                               // maths
		{"a b c d e f", "u v w x y z", false},                       // rewrite, not a fix
	}
	for _, c := range cases {
		f := &Finding{Pass: "mechanics", Quote: c.old, Replacement: c.new, Confidence: "high", Unique: true}
		if got := safeFix(f, c.old); got != c.ok {
			t.Errorf("%q -> %q: got %v", c.old, c.new, got)
		}
	}
}

func TestAuthorInputIsNeverChangedAndFixesLand(t *testing.T) {
	src, err := load("../../examples/sample-thesis", "")
	if err != nil {
		t.Fatal(err)
	}
	fs := src.lint()
	var rep *Finding
	titles := ""
	for _, f := range fs {
		titles += f.Title + "|"
		if f.Replacement != "" {
			rep = f
		}
	}
	for _, want := range []string{"Reference points to nothing", "Citation missing", "Repeated word"} {
		if !strings.Contains(titles, want) {
			t.Errorf("lint missed %q", want)
		}
	}
	if strings.Contains(titles, "draft") {
		t.Error("a TODO in a comment must not be reported")
	}
	rep.A, rep.B, _, _ = src.locate(rep.File, rep.Quote, rep.Line)
	rep.Verdict = "confirmed"
	out := applyFixes(src, []*Finding{rep}, map[*Finding]bool{rep: true})
	if !strings.Contains(out[rep.File], "\nThe remainder") {
		t.Error("the repeated word was not fixed")
	}
	if !strings.Contains(src.Text[rep.File], "The the remainder") {
		t.Error("the source text changed")
	}
}

func TestQuotesNeverMatchPartOfAWord(t *testing.T) {
	s := &Source{Order: []string{"a"}, Clean: map[string]string{"a": "The data effect. It had a effect, to me and to you."}}
	if a, _, _, ok := s.locate("a", "a effect", 1); !ok || s.Clean["a"][:a] != "The data effect. It had " {
		t.Error("matched inside a word")
	}
	if _, _, unique, _ := s.locate("a", "to", 1); unique {
		t.Error("two hits on one line are not unique")
	}
}

func TestOnlyRunningTextIsFixed(t *testing.T) {
	x := "See \\label{sec:experiements} the experiements. \\begin{equation} experiements \\end{equation}"
	inline, _ := scan(x)
	var ok []bool
	for i := 0; ; {
		j := strings.Index(x[i:], "experiements")
		if j < 0 {
			break
		}
		ok = append(ok, plainText(inline, i+j, i+j+12))
		i += j + 12
	}
	if len(ok) != 3 || ok[0] || !ok[1] || ok[2] {
		t.Errorf("got %v, want only the middle one", ok)
	}
}

func TestLoadAwkwardProjects(t *testing.T) {
	dir := t.TempDir()
	write := func(n, s string) { os.WriteFile(filepath.Join(dir, n), []byte(s), 0o644) }
	write("main.tex", "\\documentclass{article}\n\\setcitestyle{authoryear,round}\n\\input{abs}\n\\begin{document}\n\\input{gr}\\input{la}\n"+
		"See \\url{a.org/x%20y} for more. % gone\n\\cite{here,gone1,gone2}\n\\begin{thebibliography}{1}\\bibitem{here} X\\end{thebibliography}\n\\end{document}")
	write("abs.tex", strings.Repeat("This abstract holds real sentences. ", 30))
	write("gr.tex", strings.Repeat("Αυτή είναι μια πρόταση. ", 10))
	write("la.tex", "Un caf\xe9 noir. "+strings.Repeat("Encore du texte. ", 10))
	write("refs.bib", "@book{other, title={T}}")
	s, err := load(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if c := s.Clean["main.tex"]; !strings.Contains(c, "x%20y} for more.") || strings.Contains(c, "gone\n") {
		t.Error("comment handling is wrong around \\url")
	}
	var got []string
	for _, f := range s.lint() {
		got = append(got, f.Problem)
	}
	if all := strings.Join(got, "|"); len(got) != 2 || !strings.Contains(all, "gone1") || !strings.Contains(all, "gone2") {
		t.Errorf("lint: %v", got)
	}
	files := map[string]bool{}
	for _, c := range s.chunks(12000) {
		files[c.file] = true
	}
	if !files["gr.tex"] || !files["la.tex"] {
		t.Errorf("not every language is read: %v", files)
	}
	if !strings.Contains(strings.Join(s.Warnings, "|"), "NOT REVIEWED: abs.tex") {
		t.Errorf("skipped text must be admitted: %v", s.Warnings)
	}
	if !strings.Contains(s.Text["la.tex"], "café") || !strings.Contains(string(s.encode("la.tex", s.Text["la.tex"])), "caf\xe9") {
		t.Error("Latin-1 must survive the round trip")
	}
}

func TestShrinkKeepsCitationsOutOfAFix(t *testing.T) {
	for _, c := range [][4]string{
		{`We train localy \cite{a}`, `We train locally \cite{a}`, "localy", "locally"},
		{"The the remainder", "The remainder", "The the", "The"},
		{"it is result", "it is a result", "is", "is a"},
	} {
		f := &Finding{Replacement: c[1], A: 0, B: len(c[0])}
		shrink(f, c[0])
		if f.Quote != c[2] || f.Replacement != c[3] || c[0][:f.A]+f.Replacement+c[0][f.B:] != c[1] {
			t.Errorf("%q: %q -> %q", c[0], f.Quote, f.Replacement)
		}
	}
}

func TestNotesStayNearAndOutOfDeadText(t *testing.T) {
	x := "\\begin{itemize}\n\n\\item One bad thing.\n\\item Two.\n\\end{itemize}\n\nText \\iffalse hidden\n\nmore \\fi end.\n\n"
	_, block := scan(blankComments(x))
	if block[at(x, "\n\n\\item")] || !block[at(x, "\\item Two")] || block[at(x, "hidden")+6] {
		t.Error("wrong places for notes in lists or disabled text")
	}
}

func TestStandaloneChaptersAndCustomRefs(t *testing.T) {
	dir := t.TempDir()
	write := func(n, s string) { os.WriteFile(filepath.Join(dir, n), []byte(s), 0o644) }
	write("main.tex", "\\documentclass{book}\\begin{document}\\input{ch}\\figref{fig:a} \\iffalse \\ref{dead} \\fi\\end{document}")
	write("ch.tex", "\\documentclass{standalone}\\begin{document}\\label{fig:a}\\end{document}")
	s, err := load(dir, "")
	if err != nil || s.Order[0] != "main.tex" {
		t.Fatal(err, s)
	}
	if fs := s.lint(); len(fs) != 0 {
		t.Errorf("false alarm: %s", fs[0].Problem)
	}
}

func TestRepeatsAreFolded(t *testing.T) {
	r := &Result{Findings: []*Finding{
		{File: "a", A: 0, B: 10, Pass: "mechanics", Applied: true},
		{File: "a", A: 4, B: 10, Pass: "mechanics", Title: "same typo"},
		{File: "a", A: 0, B: 30, Pass: "argument", Severity: "must", Verdict: "confirmed", Problem: "jones is missing", Title: "keep"},
		{File: "a", A: 20, B: 28, Pass: "lint", Quote: `\cite{jones}`, Title: "same citation"},
		{File: "a", A: 12, B: 18, Pass: "lint", Quote: `\cite{smith}`, Title: "keep"},
	}}
	r.dropRepeats()
	if len(r.Findings) != 3 || len(r.Merged) != 2 {
		t.Errorf("kept %d, folded %d", len(r.Findings), len(r.Merged))
	}
}

func TestExhibitsAreAllFound(t *testing.T) {
	src, err := load("../../examples/sample-thesis", "")
	if err != nil {
		t.Fatal(err)
	}
	xs := src.exhibits()
	if len(xs) != 1 || xs[0].kind != "table" || xs[0].line != 4 || !strings.Contains(xs[0].text, "Speech & 200 & 150") {
		t.Errorf("%+v", xs)
	}
}

func TestReferencesAreCompared(t *testing.T) {
	bib := map[string]string{}
	parseBbl(`\begin{thebibliography}{9}
\bibitem[M\"uller et~al.(2017)M\"uller]{good}
J\"org M\"uller. \newblock Towards {Deep} learning models. \newblock \emph{X}, 2017. \newblock \url{https://arxiv.org/abs/1706.06083}.
\bibitem{swapped} A. Smith. \newblock Caching at the edge, 2020. doi: 10.1000/other.
\bibitem{gone} A. Smith. \newblock Quantum caching for beginners, 2020. doi: 10.1000/none.
\bibitem{authors} Z. Nobody. \newblock Towards deep learning models. arXiv:1706.06083
\bibitem{renamed} J. Muller and K. Weiss. \newblock Quite another first title for it. arXiv:1706.06084
\bibitem{book} Knuth. \newblock The art of something obscure, Press, 1968.
\bibitem{down} Someone. \newblock Anything at all about a broken registry. doi: 10.1000/down.
\end{thebibliography}`, bib)
	if len(bib) != 7 || !strings.Contains(bib["good"], "Jorg Muller. Towards Deep learning models.") {
		t.Fatalf("%q", bib)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch {
		case strings.Contains(q.URL.Path, "1706.06083"):
			fmt.Fprint(w, `{"title":"Towards Deep Learning Models","author":[{"family":"Müller"}]}`)
		case strings.Contains(q.URL.Path, "1706.06084"):
			fmt.Fprint(w, `{"title":"Towards Deep Learning Models","author":[{"family":"Müller"},{"family":"Weiss"},{"family":"Adler"}]}`)
		case strings.HasSuffix(q.URL.Path, "/other"):
			fmt.Fprint(w, `{"title":"Migration patterns of arctic terns","author":[{"family":"Smith"}]}`)
		case strings.HasSuffix(q.URL.Path, "/works"):
			fmt.Fprint(w, `{"message":{"items":[{"title":["The art of computer programming"],"author":[{"family":"Knuth"}]}]}}`)
		case strings.HasSuffix(q.URL.Path, "/down"):
			w.WriteHeader(503)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	l := &library{client: srv.Client(), doi: srv.URL + "/", search: srv.URL + "/works", gap: time.Millisecond}
	for key, want := range map[string]string{"good": "exists", "swapped": "wrong-id", "gone": "no-such-id", "authors": "differs", "renamed": "exists", "book": "not-found", "down": "not-found"} {
		x := &Reference{Key: key, Entry: bib[key]}
		l.check(t.Context(), x)
		if x.Status != want {
			t.Errorf("%s: %+v, want %s", key, x, want)
		}
	}
	srv.Close()
	x := &Reference{Entry: bib["book"]}
	if l.check(t.Context(), x); x.Status != "unchecked" {
		t.Errorf("an unreachable registry must not count against a reference: %+v", x)
	}
}

func TestTeXSeesNoCredentials(t *testing.T) {
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "secret")
	t.Setenv("ANTHROPIC_API_KEY", "secret")
	out, err := runTeX(t.Context(), 5*time.Second, t.TempDir(), ".", "p", "env")
	if err != nil || strings.Contains(string(out), "secret") {
		t.Error("credentials reached a LaTeX process")
	}
	start := time.Now()
	if _, err := runTeX(t.Context(), 300*time.Millisecond, t.TempDir(), ".", "p", "sh", "-c", "sleep 30 & sleep 30"); err == nil || time.Since(start) > 4*time.Second {
		t.Error("the time limit must stop child processes too")
	}
}

func TestUnsafeDrawingCodeIsRefused(t *testing.T) {
	for _, bad := range []string{`\input{/etc/passwd}`, `\write18{ls}`, `\directlua{x}`, `^^5cinput`, `\csname input\endcsname`} {
		if !reUnsafeTeX.MatchString(bad) {
			t.Errorf("accepted %s", bad)
		}
	}
	if reUnsafeTeX.MatchString(`\node[draw=line] (a) {Inputs}; \draw (a) -- (b);`) {
		t.Error("refused harmless code")
	}
}

// Builds the marked PDF from fixed findings, including awkward text and a mark inside a caption.
func TestMarkedCopyCompiles(t *testing.T) {
	if _, err := exec.LookPath("latexmk"); err != nil {
		t.Skip("no LaTeX here")
	}
	src, err := load("../../examples/sample-thesis", "")
	if err != nil {
		t.Fatal(err)
	}
	mk := func(file, quote, repl, sev, verdict string) *Finding {
		a, b, _, ok := src.locate(file, quote, 0)
		if !ok {
			t.Fatalf("missing %q", quote)
		}
		return &Finding{File: file, Quote: quote, Replacement: repl, Applied: repl != "", Severity: sev, Verdict: verdict, A: a, B: b,
			Title: `Odd _text_ & 50% "quoted" λ`, Problem: `See \ref{x} and $y$ {`, Suggestion: "Use ~ or ^ → 日本"}
	}
	r := &Result{Findings: []*Finding{
		mk("main.tex", "reduces median latency by 42\\% on three workloads", "", "must", "confirmed"),
		mk("chapters/intro.tex", "localy", "locally", "should", "confirmed"),
		mk("chapters/results.tex", "Median latency for four workloads.", "", "must", "confirmed"),
		mk("chapters/results.tex", "Users of AdaCache returned more often", "", "should", "confirmed"),
		mk("chapters/results.tex", "although users chose", "", "should", "uncertain"),
		mk("chapters/results.tex", "Speech & 200 & 150", "", "must", "confirmed"),
		mk("chapters/results.tex", "This improves on LRU, as argued by \\cite{jones2019}", "", "should", "confirmed"),
		mk("chapters/results.tex", "as argued by \\cite{jones2019}", "", "must", "confirmed"),
		mk("chapters/method.tex", "h = 1 - e^{-\\lambda k}.", "", "should", "confirmed"),
		mk("chapters/results.tex", `\section{Conclusion}`, "", "should", "confirmed"),
	}}
	for i, f := range r.Findings {
		f.N = i + 1
	}
	r.Claims = []*Claim{{Claim: "It is 42% faster", File: "main.tex", Status: "partly", Note: "λ & 28%", EvFile: "chapters/results.tex", EvLine: 9},
		{Claim: "Saves energy", File: "main.tex", Status: "unsupported", Note: "Nothing measured."}, {Claim: "x", Status: "supported"}, {Claim: "y", Status: "unchecked"}}
	r.Questions = []*Question{{Question: "Why λ = 0.1 & not 0.2?", Why: "tuning", Answered: "no", Answer: "Not stated."}, {Question: "Is it 42%?", Answered: "yes", File: "main.tex", Line: 5}}
	r.References = []*Reference{{Key: "a", Status: "exists"}, {Key: "b", Status: "wrong-id"}, {Key: "c_d", Status: "not-found", Entry: "title: Lost & found 100%"}}
	r.Priorities = []Priority{{r.Findings[0], "It is the headline."}}
	dest := filepath.Join(t.TempDir(), "m.pdf")
	again := mk("chapters/results.tex", "latency and energy consumption", "", "should", "confirmed")
	again.Lead = r.Findings[0]
	r.Merged = []*Finding{again}
	marked := markAll(src, r, true)
	for _, f := range r.Findings {
		if f.InText() && !strings.Contains(marked[f.File], fmt.Sprintf(`\PRtag{PR%s}{%d}`, f.Severity, f.N)) {
			t.Errorf("note %d has no number in the text", f.N)
		}
	}
	for _, want := range []string{`\caption[{Median latency for four workloads.}]{Median latency for four workloads.\protect\PRtag{PRmust}{6}\protect\textsuperscript{,\,}\protect\PRtag{PRmust}{3}}`, `\section[{Conclusion}]{Conclusion\protect\PRtag{PRshould}{10}}`,
		`The hit ratio is\PRtag{PRshould}{9}`, `latency and energy consumption}\PRtag{PRmust}{1}`, `\PRtag{PRshould}{7}\textsuperscript{,\,}\PRtag{PRmust}{8}`} {
		if !strings.Contains(marked["chapters/results.tex"]+marked["chapters/method.tex"], want) {
			t.Errorf("missing %s in\n%s", want, marked["chapters/results.tex"])
		}
	}
	b := compile(t.Context(), src, marked, nil, dest)
	if !b.PDF || len(b.Errors) > 0 {
		t.Fatalf("%+v", b)
	}
	if keep := os.Getenv("KEEP_PDF"); keep != "" {
		data, _ := os.ReadFile(dest)
		os.WriteFile(keep, data, 0o644)
	}
}

func TestRawDataIsSummarisedExactly(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(from, "runs.csv"), []byte("system,load,ms\nlru,vision,120\nlru,vision,122\nada,vision,78\nada,text,60\n"), 0o600)
	os.WriteFile(filepath.Join(from, "train.py"), []byte("seed = 1\n"), 0o600)
	os.WriteFile(filepath.Join(from, ".env"), []byte("KEY=1"), 0o600)
	os.WriteFile(filepath.Join(from, "api_token.txt"), []byte("1"), 0o600)
	inv, tables, code, err := gather(from, to)
	if err != nil || tables != 1 || code != 1 {
		t.Fatal(tables, code, err)
	}
	for _, want := range []string{"4 rows", "ms: n=4 mean=95", "lru: 2 rows; ms n=2 mean=121 median=121 min=120 max=122 sd=1.41421", "lru / vision: 2 rows", "ada / text: 1 rows"} {
		if !strings.Contains(inv, want) {
			t.Errorf("missing %q in\n%s", want, inv)
		}
	}
	for _, name := range []string{".env", "api_token.txt"} {
		if _, err := os.Stat(filepath.Join(to, name)); err == nil || strings.Contains(inv, name) {
			t.Errorf("%s must not be copied", name)
		}
	}
}

func TestTheRightCitationIsMarked(t *testing.T) {
	text := "Ours follows \\cite{x} closely in design and scope. Earlier work showed the opposite of this~\\cite{x}. End.\n"
	s := &Source{Order: []string{"a.tex"}, Clean: map[string]string{"a.tex": text}, Text: map[string]string{"a.tex": text}, Preamble: map[string]bool{}}
	r := &reviewer{src: s, st: &Status{}}
	u := s.uses()["x"][1]
	r.cite(u.file, u.a, u.b, "t", "p", "s", "must", "confirmed", "")
	if kept, _ := r.ground(); len(kept) != 1 || text[kept[0].A:kept[0].B] != "Earlier work showed the opposite of this~\\cite{x}" {
		t.Errorf("%+v", kept)
	}
}

func TestCitingSentences(t *testing.T) {
	s := &Source{Order: []string{"a.tex"}, Clean: map[string]string{"a.tex": "First one here. Caching halves latency on every tested device \\citep[p.~2]{x, y}. Next.\n\n\\begin{itemize}\\item Other \\cite{x}."}}
	u := s.uses()
	if len(u["x"]) != 2 || len(u["y"]) != 1 || !strings.HasPrefix(u["y"][0].sentence, "Caching halves latency") || strings.Contains(u["y"][0].sentence, "Next") || !strings.HasPrefix(u["x"][1].sentence, "Other") {
		t.Errorf("%+v", u)
	}
}

func TestRepeatedIssuesBecomeOneNote(t *testing.T) {
	fs := []*Finding{{File: "a", Line: 1, Severity: "should", Problem: "P."}, {File: "b", Line: 9, Severity: "must"}, {File: "c", Line: 3, Severity: "should"}}
	gone := foldGroups(fs, [][]int{{0, 1, 7}, {1, 2}, {-1}})
	if len(gone) != 1 || !gone[fs[1]] || fs[0].Severity != "must" || fs[0].Problem != "P. The same issue shows at b:9." {
		t.Errorf("%v %+v", gone, fs[0])
	}
}
