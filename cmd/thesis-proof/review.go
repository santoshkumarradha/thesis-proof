package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Finding struct {
	File        string `json:"file"`
	Line        int    `json:"line"`
	Quote       string `json:"quote"`
	Title       string `json:"title"`
	Problem     string `json:"problem"`
	Suggestion  string `json:"suggestion"`
	Replacement string `json:"replacement"`
	Severity    string `json:"severity"`
	Confidence  string `json:"confidence"`

	Pass    string   `json:"pass,omitempty"`
	Verdict string   `json:"verdict,omitempty"` // confirmed, uncertain, refuted, or empty when unchecked
	Reason  string   `json:"reason,omitempty"`
	Applied bool     `json:"applied"`
	N       int      `json:"number,omitempty"`
	Lead    *Finding `json:"-"` // the note that this one repeats elsewhere in the thesis
	A       int      `json:"-"`
	B       int      `json:"-"`
	Unique  bool     `json:"-"`
}

// InText says whether the finding earns a mark in the text. Doubtful and minor points stay at the back.
func (f *Finding) InText() bool {
	return !f.Applied && f.Verdict == "confirmed" && f.Severity != "could"
}

type Priority struct {
	F   *Finding `json:"finding"`
	Why string   `json:"why"`
}

type Result struct {
	Findings   []*Finding
	Refuted    []*Finding
	Figures    []*Figure
	Claims     []*Claim
	Priorities []Priority
	Questions  []*Question
	References []*Reference
	Data       bool // raw data was supplied
	Failures   []string
	Warnings   []string
	Ungrounded []*Finding // quote not found in the source
	Merged     []*Finding // folded into another finding about the same issue
	Jobs       int
	Cost       float64
	Notes      []string // how the PDFs were built
}

var findingsSchema = obj(M{"findings": list(obj(M{
	"file":        str("path exactly as in the === header ==="),
	"line":        M{"type": "integer", "description": "line number where the quote starts"},
	"quote":       str("shortest exact excerpt that shows the problem, copied character for character without the line-number prefix"),
	"title":       str("the point in at most 9 plain words, readable on its own"),
	"problem":     str("what is wrong and how you know, in one to three sentences"),
	"suggestion":  str("the concrete change to make, in one or two sentences"),
	"replacement": str("text that can replace the quote exactly, or an empty string when the author must decide"),
	"severity":    enum("must", "should", "could"),
	"confidence":  enum("high", "medium", "low"),
}))})

const rules = `
Rules:
- severity: "must" = wrong, contradictory, unsupported or broken; "should" = clearly improves the thesis; "could" = minor.
- Report only what you can demonstrate from the text. Never invent facts, results, sources or numbers, and never suggest that the author add a specific value you do not have.
- Before saying something is missing or undefined, check that it is not simply elsewhere.
- Respect field conventions and the author's voice. Do not report LaTeX or layout matters.
- One entry per underlying issue. Few strong findings beat many weak ones; an empty list is a good answer.
`

type pass struct{ name, task string }

var chunkPasses = []pass{
	{"mechanics", `Proofread this excerpt for objective errors only: spelling, grammar, agreement, punctuation, articles, missing or repeated words.
No style preferences. Leave quoted material, names and text marked [sic] alone. Keep the author's US or UK spelling.
Quote only the few words around each error, and give a minimal replacement that preserves the meaning and all LaTeX.`},
	{"clarity", `Find at most 4 passages in this excerpt that would make a careful reader stop or misread: ambiguous referents, tangled sentences, buried points, wording stronger or weaker than intended.
Ignore spelling and grammar. The excerpt may start or end mid-section, so do not report missing context.`},
}

var wholePasses = []pass{
	{"argument", `Read the whole thesis as a demanding but fair examiner. Trace each research question and claimed contribution from the introduction through the results to the conclusion.
Report unanswered questions, claims stronger than their evidence, contradictions, causal language on correlational evidence, and important limitations left unstated.`},
	{"methods", `Review the research design and statistics as a methods specialist. For each study or experiment: is it described well enough to repeat, is the comparison fair (same data, budget, tuning and baselines), do sample sizes, seeds, uncertainty and tests support what is concluded, could leakage, selection or confounding explain the result, and are results generalised beyond what was tested?
Report only problems visible in the text, and check appendices and other chapters before calling something missing.`},
	{"numbers", `Check quantitative statements across the thesis against tables, captions, equations and one another. Recompute percentages, differences, averages and counts.
Report only real mismatches, allow for rounding, and show the arithmetic.`},
	{"consistency", `Find inconsistencies across chapters: one concept under several names, one symbol with conflicting meanings within a chapter, acronyms never defined, conflicting descriptions of the same method or dataset, a term spelled or hyphenated in different ways.
Report each inconsistency once, at the place that should change.`},
	{"structure", `Outline the whole thesis in reverse. Report material that sits in the wrong place, substantial repetition between chapters, roadmap statements that do not match the actual structure, and promises of content that never appears.`},
	{"citations", `Report specific factual claims about prior work or the world that need a citation and have none nearby, and citations whose bibliography entry (title, year, venue) clearly does not fit the claim.
You cannot look sources up, so never say whether a source exists.`},
}

var (
	reProtected = regexp.MustCompile(`\$[^$]*\$|\\[a-zA-Z]+\*?|\\.|\d+(?:[.,]\d+)*|[{}\[\]&#~^_%$]`)
	reNegation  = regexp.MustCompile(`(?i)\b(?:not|no|never|none|without|cannot)\b|n't\b`)
)

// plainText reports whether every byte from a to b is running text, outside commands, maths, code and floats.
func plainText(inline []bool, a, b int) bool {
	for i := a; i <= b; i++ {
		if !inline[i] {
			return false
		}
	}
	return true
}

// shrink narrows a fix to the words that differ, so that a citation or formula elsewhere in the quote stays out of it.
func shrink(f *Finding, src string) {
	if f.Replacement == "" {
		return
	}
	at := reNonSpace.FindAllStringIndex(src, -1)
	w := strings.Fields(f.Replacement)
	word := func(i int) string { return src[at[i][0]:at[i][1]] }
	p := 0
	for p < len(at) && p < len(w) && word(p) == w[p] {
		p++
	}
	s := 0
	for s < len(at)-p && s < len(w)-p && word(len(at)-1-s) == w[len(w)-1-s] {
		s++
	}
	// A pure insertion or deletion keeps one neighbour, so that there is something to replace on both sides.
	if len(at)-s == p || len(w)-s == p {
		if p > 0 {
			p--
		} else if s > 0 {
			s--
		}
	}
	if len(at)-s <= p || len(w)-s <= p {
		return
	}
	a, b := f.A+at[p][0], f.A+at[len(at)-1-s][1]
	f.Quote, f.Replacement = src[at[p][0]:at[len(at)-1-s][1]], strings.Join(w[p:len(w)-s], " ")
	f.A, f.B = a, b
}

var reNonSpace = regexp.MustCompile(`\S+`)

// safeFix allows only small wording changes that leave LaTeX, maths, numbers and negation untouched.
func safeFix(f *Finding, src string) bool {
	if (f.Pass != "mechanics" && f.Pass != "lint") || f.Replacement == "" || f.Replacement == src || f.Confidence != "high" || !f.Unique {
		return false
	}
	if reNoStrike.MatchString(src + f.Replacement) {
		return false // the change could not be shown to the author in the marked copy
	}
	if strings.Join(reProtected.FindAllString(src, -1), "\x00") != strings.Join(reProtected.FindAllString(f.Replacement, -1), "\x00") {
		return false
	}
	if len(reNegation.FindAllString(src, -1)) != len(reNegation.FindAllString(f.Replacement, -1)) {
		return false
	}
	_, del, ins, _ := diffWords(src, f.Replacement)
	return max(len(strings.Fields(del)), len(strings.Fields(ins))) <= 4
}

type reviewer struct {
	src *Source
	c   *Claude
	st  *Status
	mu  sync.Mutex
	raw []*Finding

	hasData bool
}

func (r *reviewer) run(ctx context.Context, stage, name string, p pass, body string, whole bool) {
	var out struct {
		Findings []*Finding `json:"findings"`
	}
	ok := r.c.ask(ctx, name, p.task+"\n"+rules+body, whole, findingsSchema, &out)
	if ok {
		r.add(p.name, out.Findings)
	}
	r.st.step(stage, ok)
}

func (r *reviewer) add(pass string, fs []*Finding) {
	r.mu.Lock()
	for _, f := range fs {
		f.Pass, f.Applied, f.Verdict, f.Reason, f.N = pass, false, "", "", 0
		r.raw = append(r.raw, f)
	}
	r.mu.Unlock()
	for _, f := range fs {
		r.st.found(f)
	}
}

// ground keeps findings whose quote really is in the source and drops exact repeats.
func (r *reviewer) ground() (kept, dropped []*Finding) {
	seen := map[string]bool{}
	for _, f := range r.raw {
		if _, known := r.src.Clean[f.File]; !known {
			f.File = r.src.resolve(f.File)
		}
		a, b, unique, ok := r.src.locate(f.File, f.Quote, f.Line)
		if f.B > 0 { // already placed by code; the same citation can occur twice on one line
			a, b, unique, ok = f.A, f.B, true, true
		}
		if !ok || r.src.Preamble[f.File] {
			dropped = append(dropped, f)
			continue
		}
		f.A, f.B, f.Unique, f.Line = a, b, unique, lineOf(r.src.Clean[f.File], a)
		if f.Pass == "mechanics" || f.Pass == "lint" {
			key := fmt.Sprint(f.File, a, b, f.Replacement)
			if f.Replacement == "" {
				key += f.Problem
			}
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		kept = append(kept, f)
	}
	return
}

func batches(fs []*Finding, n int) [][]*Finding {
	by := map[string][]*Finding{}
	var files []string
	for _, f := range fs {
		if by[f.File] == nil {
			files = append(files, f.File)
		}
		by[f.File] = append(by[f.File], f)
	}
	var out [][]*Finding
	for _, name := range files {
		g := by[name]
		sort.SliceStable(g, func(i, j int) bool { return g[i].A < g[j].A })
		for len(g) > n {
			out, g = append(out, g[:n]), g[n:]
		}
		out = append(out, g)
	}
	return out
}

// checkFixes has every small correction confirmed in context by a second reader before it is applied.
func (r *reviewer) checkFixes(ctx context.Context, n int, fs []*Finding) {
	var b strings.Builder
	b.WriteString(`Another proofreader proposed these corrections. For each, compare the sentence before and after. The text to be replaced is inside [[ ]].
Use "confirmed" only if the original is objectively wrong and the replacement fixes it without changing meaning, tone or technical content.
Use "refuted" if the original was acceptable, or the change is a preference or introduces an error. Otherwise use "uncertain". Return one verdict per id.
`)
	for i, f := range fs {
		t := r.src.Clean[f.File]
		a, z := max(0, f.A-160), min(len(t), f.B+160)
		fmt.Fprintf(&b, "\n[%d] context: ...%s...\n    replace: %s\n    with: %s\n    because: %s\n", i, strings.Join(strings.Fields(strings.ToValidUTF8(t[a:f.A]+"[["+t[f.A:f.B]+"]]"+t[f.B:z], "")), " "), f.Quote, f.Replacement, f.Problem)
	}
	var out struct {
		Verdicts []struct {
			ID      int    `json:"id"`
			Verdict string `json:"verdict"`
			Reason  string `json:"reason"`
		} `json:"verdicts"`
	}
	ok := r.c.ask(ctx, fmt.Sprintf("check corrections %d", n), b.String(), false,
		obj(M{"verdicts": list(obj(M{"id": M{"type": "integer"}, "verdict": enum("confirmed", "refuted", "uncertain"), "reason": str("one short sentence")}))}), &out)
	if ok {
		for _, v := range out.Verdicts {
			if v.ID >= 0 && v.ID < len(fs) {
				fs[v.ID].Verdict, fs[v.ID].Reason = v.Verdict, v.Reason
			}
		}
	}
	r.st.step(stageCheck, ok)
}

// adjudicate merges findings about the same issue and tries to refute each one against the whole thesis.
func (r *reviewer) adjudicate(ctx context.Context, n int, fs []*Finding) (merged map[*Finding]bool) {
	var b strings.Builder
	b.WriteString(`Several reviewers reported the issues below. First group ids that describe the same underlying issue, listing the clearest and most accurate one first. Every id belongs to exactly one group.
Then try hard to refute each group by checking the whole thesis, including other chapters, captions, footnotes and appendices:
- "refuted": the thesis shows the point is wrong, already handled elsewhere, a misreading, or normal practice in the field.
- "confirmed": you checked the relevant passages, the point holds, and the suggestion would make the thesis better without adding anything unsupported.
- "uncertain": a matter of taste, or it cannot be settled from the thesis.
Set severity yourself: "must", "should" or "could". Use "must" only if the text is wrong under every reasonable reading. Look first for an innocent explanation, such as rounding, averaging, resampling, a definition elsewhere or a field convention; if one exists, the point is at most "should" and the reason must name it.
`)
	if r.hasData {
		b.WriteString("The author's raw data and code are in the folder data. For points marked raw data or code, open the files named there and check for yourself; data/INVENTORY.txt lists exact statistics.\n")
	}
	for i, f := range fs {
		fmt.Fprintf(&b, "\n[%d] %s line %d (%s, %s)\n    quote: %s\n    title: %s\n    problem: %s\n    suggestion: %s\n", i, f.File, f.Line, f.Pass, f.Severity, f.Quote, f.Title, f.Problem, f.Suggestion)
	}
	var out struct {
		Groups []struct {
			IDs      []int  `json:"ids"`
			Verdict  string `json:"verdict"`
			Severity string `json:"severity"`
			Reason   string `json:"reason"`
		} `json:"groups"`
	}
	ok := r.c.ask(ctx, fmt.Sprintf("check findings %d (%s)", n, fs[0].File), b.String(), true,
		obj(M{"groups": list(obj(M{"ids": list(M{"type": "integer"}), "verdict": enum("confirmed", "refuted", "uncertain"),
			"severity": enum("must", "should", "could"), "reason": str("what you checked and found, in one or two sentences")}))}), &out)
	merged = map[*Finding]bool{}
	if ok {
		used := map[int]bool{}
		for _, g := range out.Groups {
			var lead *Finding
			for _, id := range g.IDs {
				if id < 0 || id >= len(fs) || used[id] {
					continue
				}
				used[id] = true
				if lead == nil {
					lead = fs[id]
					lead.Verdict, lead.Severity, lead.Reason = g.Verdict, g.Severity, g.Reason
				} else {
					merged[fs[id]] = true
				}
			}
		}
	}
	r.st.step(stageCheck, ok)
	return merged
}

// unify folds together notes in different places that are about one underlying issue, and says where else it shows.
func (r *reviewer) unify(ctx context.Context, res *Result) {
	var pick []*Finding
	for _, f := range res.Findings {
		if !f.Applied && f.Verdict == "confirmed" && f.Pass != "lint" {
			pick = append(pick, f)
		}
	}
	if len(pick) < 2 {
		r.st.step(stageCheck, true)
		return
	}
	var b strings.Builder
	b.WriteString(`These verified notes on one thesis were written chapter by chapter, so some repeat each other. Group the ids that one single change of mind or one single correction by the author would settle, even if they sit in different chapters.
Notes on the same topic that need different corrections are not the same issue: leave them apart. List first the id placed where the text itself is wrong and has to change, not the place that shows the right version. Return only groups of two or more.
`)
	for i, f := range pick {
		fmt.Fprintf(&b, "\n[%d] %s line %d, %s: %s %s\n", i, f.File, f.Line, f.Severity, f.Title+".", clip(f.Problem, 330))
	}
	var out struct {
		Groups [][]int `json:"groups"`
	}
	ok := r.c.ask(ctx, "find repeats", b.String(), false, obj(M{"groups": list(list(M{"type": "integer"}))}), &out)
	r.st.step(stageCheck, ok)
	if !ok {
		return
	}
	gone := foldGroups(pick, out.Groups)
	var keep []*Finding
	for _, f := range res.Findings {
		if gone[f] {
			res.Merged = append(res.Merged, f)
		} else {
			keep = append(keep, f)
		}
	}
	res.Findings = keep
}

func foldGroups(pick []*Finding, groups [][]int) map[*Finding]bool {
	gone, used := map[*Finding]bool{}, map[int]bool{}
	rank := map[string]int{"must": 2, "should": 1}
	for _, g := range groups {
		var lead *Finding
		var also []string
		for _, id := range g {
			if id < 0 || id >= len(pick) || used[id] {
				continue
			}
			used[id] = true
			f := pick[id]
			if lead == nil {
				lead = f
				continue
			}
			gone[f], f.Lead = true, lead
			if rank[f.Severity] > rank[lead.Severity] {
				lead.Severity = f.Severity
			}
			if at := fmt.Sprintf("%s:%d", f.File, f.Line); f.File != lead.File || f.Line != lead.Line {
				also = append(also, at)
			}
		}
		if len(also) > 0 {
			lead.Problem += " The same issue shows at " + strings.Join(also, ", ") + "."
		}
	}
	return gone
}

// prioritise picks the few findings that matter most. It may only choose from verified findings.
func (r *reviewer) prioritise(ctx context.Context, fs []*Finding) []Priority {
	var pick []*Finding
	for _, f := range fs {
		if f.InText() && f.Pass != "lint" {
			pick = append(pick, f)
		}
	}
	if len(pick) < 4 {
		return nil
	}
	var b strings.Builder
	b.WriteString("These verified findings are going back to the author. Choose up to 5 whose resolution would raise the quality of the thesis most, in order of importance, covering different issues. For each, say in one plain sentence why it matters for this thesis. Add no new claims.\n")
	for i, f := range pick {
		fmt.Fprintf(&b, "\n[%d] (%s) %s: %s\n", i, f.Severity, f.Title, f.Problem)
	}
	var out struct {
		Top []struct {
			ID  int    `json:"id"`
			Why string `json:"why"`
		} `json:"top"`
	}
	if !r.c.ask(ctx, "priorities", b.String(), false, obj(M{"top": list(obj(M{"id": M{"type": "integer"}, "why": str("one sentence")}))}), &out) {
		return nil
	}
	var ps []Priority
	seen := map[int]bool{}
	for _, t := range out.Top {
		if t.ID >= 0 && t.ID < len(pick) && !seen[t.ID] && len(ps) < 5 {
			seen[t.ID] = true
			ps = append(ps, Priority{pick[t.ID], t.Why})
		}
	}
	return ps
}

func proofread(ctx context.Context, src *Source, o Options, out string, st *Status) (*Result, error) {
	tmp, err := os.MkdirTemp("", "thesis-proof-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	c, err := newClaude(tmp, src.document(), o)
	if err != nil {
		return nil, err
	}
	c.cancel = cancel
	st.mu.Lock()
	st.spent = c.spent
	st.mu.Unlock()
	r := &reviewer{src: src, c: c, st: st, raw: src.lint()}
	for _, f := range r.raw {
		st.found(f)
	}
	res := &Result{Warnings: src.Warnings}

	// Compile the untouched thesis while the review runs, to tell old LaTeX errors from new ones.
	base := make(chan build, 1)
	go func() { base <- compile(ctx, src, nil, nil, filepath.Join(tmp, "original.pdf")) }()

	// Whole-thesis readers, excerpt readers and figure design all start together.
	var review sync.WaitGroup
	spawn := func(fn func()) { review.Add(1); go func() { defer review.Done(); fn() }() }
	st.expect(stageWhole, len(wholePasses))
	for _, p := range wholePasses {
		spawn(func() { r.run(ctx, stageWhole, p.name+" (whole thesis)", p, "", true) })
	}
	parts := src.chunks(12_000)
	st.expect(stageRead, len(parts)*len(chunkPasses))
	for _, k := range parts {
		for _, p := range chunkPasses {
			spawn(func() {
				r.run(ctx, stageRead, fmt.Sprintf("%s %s:%d", p.name, k.file, k.start), p, "\n"+numbered(k.file, k.text, k.start), false)
			})
		}
	}
	var claimMap []*Claim
	spawn(func() { claimMap = r.evidence(ctx, parts) })
	if o.Data != "" {
		spawn(func() { r.rawData(ctx, o.Data) })
	}
	var refs []*Reference
	if !o.Offline {
		spawn(func() {
			refs = r.references(ctx, &library{client: &http.Client{Timeout: 30 * time.Second}, doi: doiURL, search: searchURL, gap: 1100 * time.Millisecond})
		})
	}
	figCtx, stopFigures := context.WithCancel(ctx)
	defer stopFigures()
	figs := make(chan []*Figure, 1)
	if o.Figures > 0 {
		go func() { figs <- r.figures(figCtx, o.Figures) }()
	} else {
		figs <- nil
	}
	review.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}

	r.sweep(ctx)
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}

	res.References, res.Data = refs, r.hasData
	res.Claims, res.Warnings = claimMap, src.Warnings
	all, dropped := r.ground()
	res.Ungrounded = dropped
	var fixes, claims []*Finding
	inline := map[string][]bool{}
	for _, f := range src.Order {
		inline[f], _ = scan(src.Clean[f])
	}
	for _, f := range all {
		if (f.Pass == "mechanics" || f.Pass == "lint") && src.Text[f.File][f.A:f.B] == src.Clean[f.File][f.A:f.B] {
			shrink(f, src.Text[f.File][f.A:f.B])
		}
		switch {
		case plainText(inline[f.File], f.A, f.B) && safeFix(f, src.Text[f.File][f.A:f.B]):
			fixes = append(fixes, f)
		case f.Pass == "lint" || f.Pass == "references":
			if f.Verdict == "" {
				f.Verdict = "confirmed" // established by code, not by a model
			}
		default:
			claims = append(claims, f)
		}
	}
	fb, cb := batches(fixes, 25), batches(claims, 14)
	st.expect(stageCheck, len(fb)+len(cb)+1) // one more to find repeats
	var check sync.WaitGroup
	var mu sync.Mutex
	merged := map[*Finding]bool{}
	for i, b := range fb {
		check.Add(1)
		go func() { defer check.Done(); r.checkFixes(ctx, i+1, b) }()
	}
	for i, b := range cb {
		check.Add(1)
		go func() {
			defer check.Done()
			m := r.adjudicate(ctx, i+1, b)
			mu.Lock()
			for f := range m {
				merged[f] = true
			}
			mu.Unlock()
		}()
	}
	check.Wait()
	isFix := map[*Finding]bool{}
	for _, f := range fixes {
		isFix[f] = true
	}
	for _, f := range all {
		if merged[f] {
			res.Merged = append(res.Merged, f)
		} else if f.Verdict == "refuted" {
			res.Refuted = append(res.Refuted, f)
		} else {
			if isFix[f] && f.Verdict != "confirmed" {
				f.Severity = "could"
			}
			res.Findings = append(res.Findings, f)
		}
	}
	r.unify(ctx, res)
	order := map[string]int{}
	for i, n := range src.Order {
		order[n] = i
	}
	sort.SliceStable(res.Findings, func(i, j int) bool {
		a, b := res.Findings[i], res.Findings[j]
		if a.File != b.File {
			return order[a.File] < order[b.File]
		}
		return a.A < b.A
	})
	fixed := applyFixes(src, res.Findings, isFix)
	res.dropRepeats()
	n := 0
	for _, f := range res.Findings {
		if !f.Applied {
			n++
			f.N = n
		}
	}
	// The corrected copy is settled, so build it while the last model jobs finish.
	corrected := make(chan build, 1)
	st.expect(stageBuild, 2)
	go func() {
		b := compile(ctx, src, fixed, nil, filepath.Join(tmp, "corrected.pdf"))
		st.step(stageBuild, b.PDF)
		corrected <- b
	}()
	asked := make(chan []*Question, 1)
	go func() { asked <- r.questions(ctx, res.Findings) }()
	res.Priorities = r.prioritise(ctx, res.Findings)
	res.Questions = <-asked
	// Figures are extras, so a slow one does not hold up a finished review.
	late := time.AfterFunc(2*time.Minute, stopFigures)
	res.Figures = <-figs
	if !late.Stop() && ctx.Err() == nil {
		c.fail("figures", "one or more suggested figures took too long and were left out")
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	res.Failures = c.failures
	res.Cost, res.Jobs = c.spent()
	if err := writeOutputs(ctx, src, res, fixed, out, filepath.Join(tmp, "corrected.pdf"), base, corrected, st); err != nil {
		return nil, err
	}
	if err := context.Cause(ctx); err != nil {
		return nil, fmt.Errorf("stopped while building the PDFs; the findings are in %s", filepath.Join(out, "report.md"))
	}
	return res, nil
}

var reKey = regexp.MustCompile(`\{([^{}]+)\}`)

// dropRepeats folds away language notes already settled by an applied fix, and free checks
// that a confirmed reader's note on the same passage already explains by name.
func (r *Result) dropRepeats() {
	var keep []*Finding
	for _, f := range r.Findings {
		repeat := false
		for _, g := range r.Findings {
			if g == f || g.File != f.File || g.A >= f.B || g.B <= f.A {
				continue
			}
			if !f.Applied && g.Applied && (f.Pass == "mechanics" || f.Pass == "lint" || (g.A <= f.A && g.B >= f.B)) {
				repeat = true
			}
			if m := reKey.FindStringSubmatch(f.Quote); f.Pass == "lint" && m != nil && g.Pass != "lint" && g.InText() &&
				g.A <= f.A && g.B >= f.B && strings.Contains(g.Problem, m[1]) {
				repeat = true
			}
		}
		if repeat {
			r.Merged = append(r.Merged, f)
		} else {
			keep = append(keep, f)
		}
	}
	r.Findings = keep
}

// applyFixes marks and applies confirmed corrections; overlapping ones are left to the author.
func applyFixes(src *Source, fs []*Finding, isFix map[*Finding]bool) map[string]string {
	out := map[string]string{}
	for _, name := range src.Order {
		t := src.Text[name]
		var b strings.Builder
		pos := 0
		for _, f := range fs { // already sorted by position
			if f.File != name || !isFix[f] || f.Verdict != "confirmed" || f.A < pos {
				continue
			}
			b.WriteString(t[pos:f.A] + f.Replacement)
			pos, f.Applied = f.B, true
		}
		if pos > 0 {
			out[name] = b.String() + t[pos:]
		}
	}
	return out
}
