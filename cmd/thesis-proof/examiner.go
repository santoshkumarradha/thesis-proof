package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// Question is one that an examiner is likely to ask at the defence.
type Question struct {
	Question string `json:"question"`
	Why      string `json:"why"`
	Answered string `json:"answered"` // yes, partly, no
	Answer   string `json:"answer"`
	Quote    string `json:"quote"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

var secondLook = pass{"second look", `Several reviewers have already read this excerpt. Their findings are listed below. Assume they were careful but missed the most important problem, and look for it.
Work through the excerpt claim by claim. For each one ask: what would have to be true for this, does the thesis show it, and does any other chapter say otherwise? Look especially for problems that need two distant passages to be read together, unstated assumptions, results that are silently dropped, conditions that change between chapters, and definitions that a later use breaks.
Do not repeat, rephrase or extend a listed finding. At most 4 new findings, and none at all if the reviewers caught everything that matters.`}

// sweep reads every part again, knowing what was found, to catch what was missed.
func (r *reviewer) sweep(ctx context.Context) {
	parts := r.src.chunks(45_000)
	r.st.expect(stageAgain, len(parts))
	r.mu.Lock()
	known := append([]*Finding(nil), r.raw...)
	r.mu.Unlock()
	var wg sync.WaitGroup
	for _, k := range parts {
		var b strings.Builder
		b.WriteString("\nAlready found:\n")
		end := k.start + strings.Count(k.text, "\n")
		for _, f := range known {
			if f.File == k.file && f.Line >= k.start && f.Line <= end && f.Pass != "mechanics" {
				fmt.Fprintf(&b, "- line %d: %s. %s\n", f.Line, f.Title, clip(f.Problem, 200))
			}
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.run(ctx, stageAgain, fmt.Sprintf("second look %s:%d", k.file, k.start), secondLook, b.String()+"\nThe excerpt:\n"+numbered(k.file, k.text, k.start), true)
		}()
	}
	wg.Wait()
}

// questions prepares the author for the defence.
func (r *reviewer) questions(ctx context.Context, fs []*Finding) []*Question {
	var b strings.Builder
	b.WriteString(`Act as the external examiner at the defence of this thesis. Write the 8 questions you would most want answered, hardest first.
Each must be specific to this thesis: name its method, result, choice or assumption. No question that would fit any thesis. Cover contribution and novelty, method choices and alternatives, the evidence for the headline result, assumptions, limits, and what follows from the work.
answered: does the thesis itself already answer it? "yes", "partly" or "no".
answer: in at most two sentences, what the thesis says that the author can build on, or what is missing. Never invent an answer.
quote, file, line: one exact quote from the best passage to reread. Leave them empty or 0 if there is none.
`)
	n := 0
	for _, f := range fs {
		if f.InText() && f.Pass != "lint" && n < 40 {
			if n == 0 {
				b.WriteString("\nVerified weak points, for your information:\n")
			}
			n++
			fmt.Fprintf(&b, "- %s: %s\n", f.Title, clip(f.Problem, 160))
		}
	}
	var out struct {
		Questions []*Question `json:"questions"`
	}
	if !r.c.ask(ctx, "defence questions", b.String(), true, obj(M{"questions": list(obj(M{
		"question": str("the question in at most 40 words, as the examiner would say it"), "why": str("what the examiner is testing, in at most 15 words"),
		"answered": enum("yes", "partly", "no"), "answer": str("at most two sentences"),
		"quote": str("exact quote or empty"), "file": str("path or empty"), "line": M{"type": "integer"}}))}), &out) {
		return nil
	}
	for _, q := range out.Questions {
		a, _, _, ok := r.src.locate(q.File, q.Quote, q.Line)
		if !ok {
			q.Quote, q.File, q.Line = "", "", 0
			continue
		}
		if _, known := r.src.Clean[q.File]; !known {
			q.File = r.src.resolve(q.File)
		}
		q.Line = lineOf(r.src.Clean[q.File], a)
	}
	if len(out.Questions) > 8 {
		out.Questions = out.Questions[:8]
	}
	return out.Questions
}
