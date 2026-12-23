package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Figure is a suggested illustration. It never enters the author's text.
type Figure struct {
	Title    string   `json:"title"`
	Why      string   `json:"why"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Anchor   string   `json:"anchor"`
	Design   string   `json:"design"`
	Evidence []string `json:"evidence"`
	Caption  string   `json:"caption"`
	TikZ     string   `json:"tikz"`
	N        int      `json:"number"`
	PDF      string   `json:"-"`
	B        int      `json:"-"`
}

const figureHead = `\documentclass[border=6pt]{standalone}
\usepackage[T1]{fontenc}
\usepackage{helvet}\renewcommand{\familydefault}{\sfdefault}
\usepackage{amsmath,amssymb,tikz}
\usetikzlibrary{arrows.meta,positioning,calc,fit,backgrounds,shapes.geometric}
\definecolor{ink}{RGB}{38,44,54}\definecolor{accent}{RGB}{0,84,180}\definecolor{soft}{RGB}{232,239,249}\definecolor{line}{RGB}{140,150,165}
\begin{document}
`

// Drawing code comes from a model that has read an untrusted document, so file and code access is refused.
var reUnsafeTeX = regexp.MustCompile(`\\(?:input|include|openin|openout|read|write|immediate|special|catcode|csname|directlua|usepackage|documentclass|verbatiminput|includegraphics|pgfplotstableread|begin\s*\{document\}|end\s*\{document\})(?:[^a-zA-Z]|$)|\^\^`)

func (r *reviewer) figures(ctx context.Context, limit int) []*Figure {
	var plan struct {
		Figures []*Figure `json:"figures"`
	}
	st := r.st
	st.expect(stageFigures, 1)
	ok := r.c.ask(ctx, "figure ideas", fmt.Sprintf(`Decide whether this thesis would be clearly easier to understand with an extra conceptual diagram, such as an overview of how the chapters or contributions connect, the architecture of a proposed method, or a pipeline now explained only in prose.
Propose at most %d, best first, and only where no existing figure already does the job; check every figure environment and caption first. An empty list is a good answer.
Do not propose plots of data, decoration, or anything that needs facts beyond the thesis.
For each one, "evidence" must hold 3 to 8 exact quotes from the thesis that together support every box and arrow, and "design" must describe the elements (at most 9), their exact labels and the direction and meaning of each arrow.
"anchor" is a short exact quote from the paragraph the figure should follow, in "file" at "line".`, limit), true,
		obj(M{"figures": list(obj(M{"title": str("at most 8 words"), "why": str("what the reader gains, in one sentence"), "file": str("path from the === header ==="),
			"line": M{"type": "integer"}, "anchor": str("exact quote"), "design": str("elements, labels, arrows"), "evidence": list(str("exact quote"))}))}), &plan)
	st.step(stageFigures, ok)
	if !ok {
		return nil
	}
	var keep []*Figure
	for _, g := range plan.Figures {
		if len(keep) == limit {
			break
		}
		_, b, _, found := r.src.locate(g.File, g.Anchor, g.Line)
		if !found || r.src.Preamble[g.File] {
			continue
		}
		g.B, g.Line = b, lineOf(r.src.Clean[g.File], b)
		var real []string
		for _, q := range g.Evidence {
			for _, f := range r.src.Order {
				if _, _, _, ok := r.src.locate(f, q, 0); ok {
					real = append(real, q)
					break
				}
			}
		}
		// Every supporting quote must exist; a partly invented basis is not good enough.
		if len(real) >= 3 && len(real) == len(g.Evidence) {
			keep = append(keep, g)
		}
	}
	st.expect(stageFigures, len(keep))
	var wg sync.WaitGroup
	good := make([]bool, len(keep))
	for i, g := range keep {
		wg.Add(1)
		go func() {
			defer wg.Done()
			good[i] = r.draw(ctx, i+1, g)
			st.step(stageFigures, true)
		}()
	}
	wg.Wait()
	var out []*Figure
	for i, g := range keep {
		if good[i] {
			g.N = len(out) + 1
			out = append(out, g)
		}
	}
	return out
}

// draw writes the TikZ, compiles it, and has the rendered image inspected. Three attempts, then the idea is dropped.
func (r *reviewer) draw(ctx context.Context, id int, g *Figure) bool {
	feedback := ""
	for try := 1; try <= 3 && ctx.Err() == nil; try++ {
		var d struct {
			TikZ    string `json:"tikz"`
			Caption string `json:"caption"`
		}
		ok := r.c.ask(ctx, fmt.Sprintf("draw figure %d", id), fmt.Sprintf(`Draw this diagram for a thesis as one tikzpicture environment.

Title: %s
Design: %s
Supported by these passages:
- %s

Show only what the passages support. Style: calm and precise, like a figure in a good journal. White background, at most 9 nodes, short labels, one direction of flow, aligned on a grid with generous space.
Boxes: rounded corners=2pt, draw=line, fill=white or fill=soft, text=ink, inner sep=6pt, a fixed text width with align=center. Arrows: -{Stealth[length=5pt]}, draw=line, semithick. Use accent for the one element that matters most.
Place nodes with the positioning library (right=12mm of a). No text may overlap or touch a line, and arrow labels need clear space. Final width between 11 and 15 cm at normal font size.
Colours ink, accent, soft and line exist already, as do the libraries arrows.meta, positioning, calc, fit, backgrounds and shapes.geometric. Load nothing else. No title inside the drawing.
"tikz" is only the tikzpicture code. "caption" is one or two sentences in plain text that say what the figure shows, with no claim beyond the passages.
%s`, g.Title, g.Design, strings.Join(g.Evidence, "\n- "), feedback), true,
			obj(M{"tikz": str("tikzpicture environment"), "caption": str("plain text")}), &d)
		if !ok {
			return false
		}
		if reUnsafeTeX.MatchString(d.TikZ) || !strings.Contains(d.TikZ, `\begin{tikzpicture}`) {
			feedback = "\nYour last attempt used a command that is not allowed, or had no tikzpicture."
			continue
		}
		dir := filepath.Join(r.c.dir, fmt.Sprintf("figure-%d-%d", id, try))
		if os.MkdirAll(dir, 0o700) != nil {
			return false
		}
		tex := figureHead + d.TikZ + "\n\\end{document}\n"
		os.WriteFile(filepath.Join(dir, "figure.tex"), []byte(tex), 0o600)
		cmd := exec.CommandContext(ctx, "pdflatex", "-no-shell-escape", "-interaction=nonstopmode", "-halt-on-error", "figure.tex")
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "openin_any=p", "openout_any=p")
		if log, err := cmd.CombinedOutput(); err != nil {
			feedback = "\nYour last attempt did not compile:\n" + d.TikZ + "\n\nError:\n" + firstError(string(log))
			continue
		}
		png := exec.CommandContext(ctx, "pdftoppm", "-r", "130", "-png", "-singlefile", "figure.pdf", "figure")
		png.Dir = dir
		if err := png.Run(); err != nil {
			r.c.fail(fmt.Sprintf("figure %d", id), "could not render it for inspection: "+err.Error())
			return false
		}
		var v struct {
			Faithful bool   `json:"faithful"`
			Legible  bool   `json:"legible"`
			Useful   bool   `json:"useful"`
			Problems string `json:"problems"`
		}
		ok = r.c.ask(ctx, fmt.Sprintf("inspect figure %d", id), fmt.Sprintf(`Open the image %s with the Read tool and inspect it critically against the thesis.
faithful: every box, label and arrow, and the caption, is supported by the thesis, with nothing invented, reversed or misleadingly left out.
legible: no text overlaps, is cut off or touches a line; arrows go cleanly from one element to the next; spacing is even; it looks professional.
useful: it explains something the existing figures do not.
Caption: %s
List concrete problems, or leave that empty.`, filepath.Join(dir, "figure.png"), d.Caption), true,
			obj(M{"faithful": M{"type": "boolean"}, "legible": M{"type": "boolean"}, "useful": M{"type": "boolean"}, "problems": str("concrete problems")}), &v)
		if !ok || !v.Useful {
			return false
		}
		if v.Faithful && v.Legible {
			g.TikZ, g.Caption, g.PDF = tex, d.Caption, filepath.Join(dir, "figure.pdf")
			return true
		}
		feedback = "\nYour last attempt:\n" + d.TikZ + "\n\nAn inspector who saw it rendered reported: " + v.Problems + "\nFix all of this."
	}
	return false
}
