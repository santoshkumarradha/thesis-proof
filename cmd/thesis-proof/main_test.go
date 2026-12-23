package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
	x := "We ran five\ntests. We ran five tests."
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
		{"see \\ref{a}", "see \\ref{b} now", true},                  // letters inside braces: see next test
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
	}}
	for i, f := range r.Findings {
		f.N = i + 1
	}
	r.Priorities = []Priority{{r.Findings[0], "It is the headline."}}
	dest := filepath.Join(t.TempDir(), "m.pdf")
	b := compile(t.Context(), src, markAll(src, r, true), nil, dest)
	if !b.PDF || len(b.Errors) > 0 {
		t.Fatalf("%+v", b)
	}
	if keep := os.Getenv("KEEP_PDF"); keep != "" {
		data, _ := os.ReadFile(dest)
		os.WriteFile(keep, data, 0o644)
	}
}
