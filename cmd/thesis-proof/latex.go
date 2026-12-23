package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type build struct {
	PDF    bool
	Errors []string
}

var (
	reTeXErr   = regexp.MustCompile(`(?m)^! .*(?:\n.*){0,3}`)
	reProgram  = regexp.MustCompile(`(?i)%\s*!TEX\s+(?:TS-)?program\s*=\s*(\w+)`)
	reUnicode  = regexp.MustCompile(`\\usepackage(?:\[[^\]]*\])?\{[^}]*(?:fontspec|unicode-math|polyglossia)`)
	skipOnCopy = regexp.MustCompile(`\.(?:aux|log|fls|fdb_latexmk|synctex\.gz|blg|toc|lof|lot|out|bcf|run\.xml)$`)
)

func firstError(log string) string { return clip(reTeXErr.FindString(log), 400) }

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(dst, 0o755)
		}
		if skipOnCopy.MatchString(p) {
			return nil
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil // dangling link
		}
		if r, err := filepath.Rel(from, real); err != nil || !filepath.IsLocal(r) {
			return nil // never copy files from outside the folder
		}
		st, err := os.Stat(real)
		if err != nil || !st.Mode().IsRegular() {
			return err
		}
		b, err := os.ReadFile(real)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
}

func overlay(dir string, files map[string]string, extra map[string]string) error {
	for n, t := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(t), 0o644); err != nil {
			return err
		}
	}
	for n, from := range extra {
		b, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// compile builds a scratch copy of the thesis with some files replaced. Shell escape and project rc files are off.
func compile(ctx context.Context, src *Source, files, extra map[string]string, dest string) build {
	dir, err := os.MkdirTemp("", "thesis-build-")
	if err != nil {
		return build{Errors: []string{err.Error()}}
	}
	defer os.RemoveAll(dir)
	if err := copyTree(src.Root, dir); err != nil {
		return build{Errors: []string{err.Error()}}
	}
	main := src.Order[0]
	work := filepath.Join(dir, filepath.Dir(main))
	if err := overlay(dir, files, nil); err != nil {
		return build{Errors: []string{err.Error()}}
	}
	if err := overlay(work, nil, extra); err != nil {
		return build{Errors: []string{err.Error()}}
	}
	engine := "-pdf"
	prog := ""
	if m := reProgram.FindStringSubmatch(src.Text[main]); m != nil {
		prog = strings.ToLower(m[1])
	}
	pre := src.Clean[main]
	for n := range src.Preamble {
		if src.Preamble[n] {
			pre += src.Clean[n]
		}
	}
	if prog == "xelatex" {
		engine = "-pdfxe"
	} else if prog == "lualatex" || reUnicode.MatchString(pre) {
		engine = "-pdflua"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	name := filepath.Base(main)
	cmd := exec.CommandContext(ctx, "latexmk", "-norc", engine, "-bibtex-cond", "-f", "-interaction=nonstopmode", "-no-shell-escape", name)
	cmd.Dir, cmd.Env = work, append(os.Environ(), "openout_any=p", "max_print_line=1000")
	outb, runErr := cmd.CombinedOutput()
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	log, err := os.ReadFile(filepath.Join(work, stem+".log"))
	if err != nil {
		why := clip(string(outb), 300)
		if runErr != nil {
			why = runErr.Error() + " " + why
		}
		return build{Errors: []string{why}}
	}
	b := build{Errors: reTeXErr.FindAllString(string(log), -1)}
	if pdf, err := os.ReadFile(filepath.Join(work, stem+".pdf")); err == nil {
		b.PDF = os.WriteFile(dest, pdf, 0o644) == nil
	}
	return b
}

func writeOutputs(ctx context.Context, src *Source, r *Result, fixed map[string]string, out string, base build, st *Status) error {
	st.expect(stageBuild, 2)
	for _, d := range []string{"corrected", "marked", "figures"} {
		if err := os.MkdirAll(filepath.Join(out, d), 0o755); err != nil {
			return err
		}
	}
	extra := map[string]string{}
	for _, g := range r.Figures {
		extra[fmt.Sprintf("proof-figure-%d.pdf", g.N)] = g.PDF
		if err := os.WriteFile(filepath.Join(out, "figures", fmt.Sprintf("figure-%d.tex", g.N)), []byte(g.TikZ), 0o644); err != nil {
			return err
		}
	}
	if err := overlay(filepath.Join(out, "figures"), nil, extra); err != nil {
		return err
	}
	var wg sync.WaitGroup
	var corrected, marked build
	var marks map[string]string
	markNote := ""
	wg.Add(2)
	go func() {
		defer wg.Done()
		corrected = compile(ctx, src, fixed, nil, filepath.Join(out, "corrected.pdf"))
		st.step(stageBuild, corrected.PDF)
	}()
	go func() {
		defer wg.Done()
		marks = markAll(src, r, true)
		marked = compile(ctx, src, marks, extra, filepath.Join(out, "marked.pdf"))
		if !marked.PDF || len(marked.Errors) > len(base.Errors) {
			why := "no PDF"
			if len(marked.Errors) > 0 {
				why = marked.Errors[0]
			}
			markNote = "Marks inside the text were switched off because this LaTeX project rejected them (" + clip(strings.Join(strings.Fields(why), " "), 200) + "). Notes still follow each paragraph."
			marks = markAll(src, r, false)
			marked = compile(ctx, src, marks, extra, filepath.Join(out, "marked.pdf"))
		}
		st.step(stageBuild, marked.PDF)
	}()
	wg.Wait()
	if len(base.Errors) > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("Your original already has %d LaTeX errors, the first being: %s", len(base.Errors), clip(strings.Join(strings.Fields(base.Errors[0]), " "), 200)))
	}
	if markNote != "" {
		r.Notes = append(r.Notes, markNote)
	}
	if !marked.PDF {
		r.Notes = append(r.Notes, "marked.pdf could not be built. Use report.md instead.")
	} else if len(marked.Errors) > len(base.Errors) {
		r.Notes = append(r.Notes, "marked.pdf was built with extra LaTeX errors; check it against report.md.")
	}
	if len(corrected.Errors) > len(base.Errors) || (base.PDF && !corrected.PDF) {
		r.Notes = append(r.Notes, "WARNING: the corrected copy has more LaTeX errors than your original. Review the changes before using it.")
	}
	for _, x := range []struct {
		dir   string
		files map[string]string
	}{{"corrected", fixed}, {"marked", marks}} {
		if err := copyTree(src.Root, filepath.Join(out, x.dir)); err != nil {
			return err
		}
		if err := overlay(filepath.Join(out, x.dir), x.files, nil); err != nil {
			return err
		}
	}
	if err := overlay(filepath.Join(out, "marked", filepath.Dir(src.Order[0])), nil, extra); err != nil {
		return err
	}
	j, _ := json.MarshalIndent(M{"findings": r.Findings, "rejected": r.Refuted, "figures": r.Figures, "incomplete": r.Failures}, "", "  ")
	if err := os.WriteFile(filepath.Join(out, "findings.json"), j, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "report.md"), []byte(report(src, r)), 0o644)
}

func report(src *Source, r *Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Proofreading report\n\n%s\n", r.summary())
	bullets := func(head string, xs []string) {
		if len(xs) > 0 {
			fmt.Fprintf(&b, "\n## %s\n\n- %s\n", head, strings.Join(xs, "\n- "))
		}
	}
	bullets("Checks that did not finish", r.Failures)
	bullets("About the build", append(append([]string{}, r.Notes...), r.Warnings...))
	var ps, fixes, no []string
	for _, p := range r.Priorities {
		ps = append(ps, fmt.Sprintf("**%s** (note %d): %s", p.F.Title, p.F.N, p.Why))
	}
	bullets("Start here", ps)
	b.WriteString("\n## Notes\n")
	for _, f := range r.Findings {
		if f.Applied {
			fixes = append(fixes, fmt.Sprintf("%s:%d `%s` → `%s`", f.File, f.Line, strings.Join(strings.Fields(f.Quote), " "), f.Replacement))
			continue
		}
		state := map[string]string{"confirmed": "", "uncertain": ", uncertain", "": ", not double-checked"}[f.Verdict]
		fmt.Fprintf(&b, "\n**%d. %s** (%s%s) %s:%d\n\n> %s\n\n%s\n\n*Suggestion:* %s\n", f.N, f.Title, f.Severity, state, f.File, f.Line, strings.Join(strings.Fields(f.Quote), " "), f.Problem, f.Suggestion)
	}
	bullets("Corrections already made", fixes)
	for _, f := range r.Refuted {
		no = append(no, fmt.Sprintf("%s:%d %s. Rejected: %s", f.File, f.Line, f.Title, f.Reason))
	}
	bullets("Raised, then rejected by the second check", no)
	b.WriteString("\n## Not checked\n\n- Whether cited sources exist or support the claims made about them\n- Data, code and proofs beyond what the text itself shows\n- The content of image files\n")
	fmt.Fprintf(&b, "\n_%d Claude Code jobs, about $%.2f. %d repeated findings merged, %d dropped because their quote was not in the source._\n", r.Jobs, r.Cost, r.Merged, r.Ungrounded)
	return b.String()
}

func (r *Result) summary() string {
	n := map[string]int{}
	fixed := 0
	for _, f := range r.Findings {
		if f.Applied {
			fixed++
		} else {
			n[f.Severity]++
		}
	}
	return fmt.Sprintf("%d to fix, %d to consider, %d minor. %d corrections made. %d figures suggested.", n["must"], n["should"], n["could"], fixed, len(r.Figures))
}
