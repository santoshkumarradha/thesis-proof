package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Claim is one main claim of the thesis and where the thesis supports it.
type Claim struct {
	Claim    string `json:"claim"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Quote    string `json:"quote"`
	Status   string `json:"status"` // supported, partly, unsupported, or unchecked
	Note     string `json:"note"`
	Evidence string `json:"evidence"` // exact quote
	EvFile   string `json:"evidence_file"`
	EvLine   int    `json:"evidence_line"`
}

var (
	reFloat    = regexp.MustCompile(`\\begin\{(table\*?|figure\*?|longtable|sidewaystable|wraptable|wrapfigure)\}`)
	reGraphics = regexp.MustCompile(`\\includegraphics\*?\s*(?:\[[^\]]*\])?\s*\{([^}]+)\}`)
	reTheory   = regexp.MustCompile(`\\begin\{(?:theorem|lemma|proposition|corollary|proof|definition)\*?\}`)
	reEquation = regexp.MustCompile(`\\begin\{(?:equation|align|gather|multline)\*?\}|\\\[|\$\$`)
)

const maxExhibits = 60

type exhibit struct {
	file       string
	line       int
	text, kind string
	images     []string
}

// exhibits lists every table and data figure.
func (s *Source) exhibits() (out []exhibit) {
	for _, f := range s.Order {
		if s.Preamble[f] {
			continue
		}
		c := s.Clean[f]
		for _, m := range reFloat.FindAllStringSubmatchIndex(c, -1) {
			env := c[m[2]:m[3]]
			end := strings.Index(c[m[0]:], `\end{`+env+`}`)
			if end < 0 {
				continue
			}
			x := exhibit{file: f, line: lineOf(c, m[0]), text: c[m[0] : m[0]+end], kind: "table"}
			for _, g := range reGraphics.FindAllStringSubmatch(x.text, -1) {
				x.images = append(x.images, g[1])
			}
			if strings.Contains(env, "figure") {
				x.kind = "figure"
			}
			out = append(out, x)
		}
	}
	return
}

// image puts a viewable copy of a figure file where the jobs may read it.
func (r *reviewer) image(ctx context.Context, id string, name string) string {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(name)))
	found := ""
	filepath.WalkDir(r.src.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || found != "" {
			return nil
		}
		b := strings.ToLower(d.Name())
		switch ext := filepath.Ext(b); ext {
		case ".pdf", ".png", ".jpg", ".jpeg":
			if b == base || strings.TrimSuffix(b, ext) == base {
				found = p
			}
		}
		return nil
	})
	if found == "" {
		return ""
	}
	data, err := os.ReadFile(found)
	if err != nil || len(data) > 30<<20 {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(found))
	file := filepath.Join(r.c.dir, id+ext)
	if os.WriteFile(file, data, 0o600) != nil {
		return ""
	}
	if ext == ".pdf" {
		if _, err := runTeX(ctx, time.Minute, r.c.dir, ".", "p", "pdftoppm", "-f", "1", "-l", "1", "-scale-to", "1400", "-png", "-singlefile", id+ext, id); err != nil {
			return ""
		}
		file = filepath.Join(r.c.dir, id+".png")
	}
	return file
}

var exhibitPass = pass{"data", `Audit the single table or figure below as a careful statistician would, then compare it with the whole thesis.
1. Inside it: totals, differences, percentages, ranks and highlighted values; units and directions; whether the values are possible given how the metric is defined and the sample size; whether intervals fit the values.
2. Its caption: does it describe exactly what is shown?
3. Everywhere else: find every sentence, caption, abstract line or other table that uses these results, and check that numbers, comparisons, rankings and conditions agree and that nothing is claimed that these data do not show.
Show the arithmetic for every numerical point. Allow for rounding, and mention any innocent explanation that the text offers.`}

var theoryPass = pass{"theory", `Check the mathematics in this excerpt line by line, using the definitions given elsewhere in the thesis.
For each definition, theorem, proof and derivation: is every symbol defined and used in one sense, do dimensions and ranges fit, is each step justified, are all assumptions stated and actually used, does the conclusion follow exactly as stated, and do later chapters use the result within its assumptions?
Work each step through before you report it. Report only errors and gaps you can demonstrate, and say which step fails and why.`}

// evidence runs the data checks: every table and figure, the mathematics, and the main claims.
func (r *reviewer) evidence(ctx context.Context, parts []chunk) []*Claim {
	var wg sync.WaitGroup
	spawn := func(fn func()) { wg.Add(1); go func() { defer wg.Done(); fn() }() }
	xs := r.src.exhibits()
	if len(xs) > maxExhibits {
		r.src.Warnings = append(r.src.Warnings, fmt.Sprintf("NOT REVIEWED one by one: %d of %d tables and figures, beyond the limit of %d", len(xs)-maxExhibits, len(xs), maxExhibits))
		xs = xs[:maxExhibits]
	}
	var theory []chunk
	for _, k := range parts {
		if reTheory.MatchString(k.text) || len(reEquation.FindAllString(k.text, -1)) >= 4 {
			theory = append(theory, k)
		}
	}
	r.st.expect(stageData, len(xs)+len(theory)+1)
	for i, x := range xs {
		spawn(func() {
			body := fmt.Sprintf("\nThe %s to audit is in %s at line %d:\n%s", x.kind, x.file, x.line, numbered(x.file, x.text, x.line))
			for j, name := range x.images {
				if p := r.image(ctx, fmt.Sprintf("exhibit-%d-%d", i, j), name); p != "" {
					body += fmt.Sprintf("\nOpen the image %s with the Read tool. Compare its axes, legend, labels and visible values with the caption, the tables and the text. Values read off a plot are approximate, so report only clear conflicts.", p)
				} else {
					body += "\nThe image file " + name + " could not be opened. Do not comment on its content."
				}
			}
			r.run(ctx, stageData, fmt.Sprintf("%s in %s:%d", x.kind, x.file, x.line), exhibitPass, body, true)
		})
	}
	for _, k := range theory {
		spawn(func() {
			r.run(ctx, stageData, fmt.Sprintf("theory %s:%d", k.file, k.start), theoryPass, "\n"+numbered(k.file, k.text, k.start), true)
		})
	}
	var claims []*Claim
	spawn(func() { claims = r.claims(ctx) })
	wg.Wait()
	return claims
}

// claims builds the evidence map: list the main claims, then trace each one through the thesis.
func (r *reviewer) claims(ctx context.Context) []*Claim {
	var out struct {
		Claims []*Claim `json:"claims"`
	}
	ok := r.c.ask(ctx, "list main claims", `List the main claims on which this thesis will be judged: stated contributions, headline results with their numbers, and answers to the research questions, as found in the abstract, introduction and conclusion.
At most 20, most important first, each once, at its most prominent place. Split a sentence that makes two separate claims.`, true,
		obj(M{"claims": list(obj(M{"claim": str("the claim in at most 25 plain words, faithful to the text"), "file": str("path from the === header ==="),
			"line": M{"type": "integer"}, "quote": str("exact quote")}))}), &out)
	if !ok {
		r.st.step(stageData, false)
		return nil
	}
	var cs []*Claim
	for _, c := range out.Claims {
		if a, _, _, found := r.src.locate(c.File, c.Quote, c.Line); found && len(cs) < 20 {
			c.Line, c.Status = lineOf(r.src.Clean[c.File], a), "unchecked"
			cs = append(cs, c)
		}
	}
	const size = 3
	r.st.expect(stageData, (len(cs)+size-1)/size)
	r.st.step(stageData, true)
	var wg sync.WaitGroup
	for i := 0; i < len(cs); i += size {
		group := cs[i:min(i+size, len(cs))]
		wg.Add(1)
		go func() { defer wg.Done(); r.trace(ctx, i/size+1, group) }()
	}
	wg.Wait()
	return cs
}

func (r *reviewer) trace(ctx context.Context, n int, cs []*Claim) {
	var b strings.Builder
	b.WriteString(`Trace each claim below to the evidence for it inside this thesis: the table, figure, proof, experiment or argument that establishes it. A restatement in another summary is not evidence.
status: "supported" = the evidence establishes the claim as worded, with the same numbers and conditions; "partly" = something real supports it, but the wording is broader, stronger or numerically different; "unsupported" = no evidence for it appears in the thesis.
evidence: one exact quote from the strongest evidence, with its file and line. Leave all three empty or 0 if there is none.
note: in one sentence, what supports the claim, or exactly what is missing or different.
Also return a finding for each claim that is partly supported or unsupported, quoting the claim.
` + rules)
	for i, c := range cs {
		fmt.Fprintf(&b, "\n[%d] %s\n    %s line %d: %s\n", i, c.Claim, c.File, c.Line, c.Quote)
	}
	var out struct {
		Traces []struct {
			ID       int    `json:"id"`
			Status   string `json:"status"`
			Note     string `json:"note"`
			Evidence string `json:"evidence"`
			File     string `json:"file"`
			Line     int    `json:"line"`
		} `json:"traces"`
		Findings []*Finding `json:"findings"`
	}
	ok := r.c.ask(ctx, fmt.Sprintf("trace claims %d", n), b.String(), true, obj(M{
		"traces": list(obj(M{"id": M{"type": "integer"}, "status": enum("supported", "partly", "unsupported"), "note": str("one sentence"),
			"evidence": str("exact quote or empty"), "file": str("path or empty"), "line": M{"type": "integer"}})),
		"findings": findingsSchema["properties"].(M)["findings"]}), &out)
	if ok {
		for _, t := range out.Traces {
			if t.ID < 0 || t.ID >= len(cs) {
				continue
			}
			c := cs[t.ID]
			c.Status, c.Note = t.Status, t.Note
			if a, _, _, found := r.src.locate(t.File, t.Evidence, t.Line); found {
				c.Evidence, c.EvFile = t.Evidence, t.File
				if _, known := r.src.Clean[c.EvFile]; !known {
					c.EvFile = r.src.resolve(c.EvFile)
				}
				c.EvLine = lineOf(r.src.Clean[c.EvFile], a)
			} else if c.Status == "supported" {
				// "Supported" needs a passage we can point to.
				c.Status, c.Note = "unchecked", "The passage given as evidence could not be found in the source."
			}
		}
		r.add("evidence", out.Findings)
	}
	r.st.step(stageData, ok)
}

func claimCounts(cs []*Claim) map[string]int {
	n := map[string]int{}
	for _, c := range cs {
		n[c.Status]++
	}
	return n
}
