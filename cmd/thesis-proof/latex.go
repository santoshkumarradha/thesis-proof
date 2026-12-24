package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

type build struct {
	PDF    bool
	Errors []string
}

var (
	reTeXErr   = regexp.MustCompile(`(?m)^! .*(?:\n.*){0,3}`)
	reProgram  = regexp.MustCompile(`(?i)%\s*!TEX\s+(?:TS-)?program\s*=\s*(\w+)`)
	reCompiler = regexp.MustCompile(`"compiler"\s*:\s*"(\w+)"`)
	reUnicode  = regexp.MustCompile(`\\(?:usepackage|RequirePackage)(?:\[[^\]]*\])?\{[^}]*(?:fontspec|unicode-math|polyglossia)`)
	skipOnCopy = regexp.MustCompile(`\.(?:aux|log|fls|fdb_latexmk|synctex\.gz|blg|toc|lof|lot|out|bcf|run\.xml)$`)
)

// runTeX runs a LaTeX tool in root/sub with a time limit. The thesis is untrusted code, so the tool
// never sees credentials, and everything it started is killed on timeout. When THESIS_PROOF_IMAGE is
// set, LaTeX runs in that container, without network and seeing only root.
func runTeX(ctx context.Context, limit time.Duration, root, sub, openin, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	tex := []string{"openin_any=" + openin, "openout_any=p", "max_print_line=1000"}
	var cmd *exec.Cmd
	if image := os.Getenv(envImage); image != "" {
		box := fmt.Sprintf("thesis-proof-%d-%d", os.Getpid(), boxes.Add(1))
		run := []string{"run", "--rm", "--init", "--name", box, "--network", "none", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
			"-v", root + ":/w", "-w", path.Join("/w", filepath.ToSlash(sub)), "-e", "HOME=/tmp", "--entrypoint", name}
		if uid := os.Getuid(); uid >= 0 {
			run = append(run, "--user", fmt.Sprintf("%d:%d", uid, os.Getgid()))
		}
		for _, e := range tex {
			run = append(run, "-e", e)
		}
		cmd = exec.CommandContext(ctx, "docker", append(append(run, image), args...)...)
		cmd.Env = os.Environ()
		cmd.Cancel = func() error {
			exec.Command("docker", "kill", box).Run() // stopping the client alone would leave the container running
			return cmd.Process.Kill()
		}
	} else {
		cmd = exec.CommandContext(ctx, name, args...)
		cmd.Dir = filepath.Join(root, sub)
		for _, e := range os.Environ() {
			if !strings.HasPrefix(e, "ANTHROPIC_") && !strings.HasPrefix(e, "CLAUDE") {
				cmd.Env = append(cmd.Env, e)
			}
		}
		cmd.Env = append(cmd.Env, tex...)
		killWholeGroup(cmd)
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd.CombinedOutput()
}

const envImage = "THESIS_PROOF_IMAGE"

var boxes atomic.Int64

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
		if err != nil {
			return err
		}
		if st.IsDir() {
			if up, err := filepath.Rel(real, p); err != nil || filepath.IsLocal(up) {
				return nil // a link to one of its own parents
			}
			return copyTree(real, dst)
		}
		if !st.Mode().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(real)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
}

func overlay(dir string, src *Source, files, extra map[string]string) error {
	for n, t := range files {
		if err := os.WriteFile(filepath.Join(dir, n), src.encode(n, t), 0o644); err != nil {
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
	if err := overlay(dir, src, files, nil); err != nil {
		return build{Errors: []string{err.Error()}}
	}
	if err := overlay(work, src, nil, extra); err != nil {
		return build{Errors: []string{err.Error()}}
	}
	engine := "-pdf"
	prog := ""
	if b, err := os.ReadFile(filepath.Join(src.Root, "00README.json")); err == nil { // arXiv's build settings
		if m := reCompiler.FindSubmatch(b); m != nil {
			prog = strings.ToLower(string(m[1]))
		}
	}
	if m := reProgram.FindStringSubmatch(src.Text[main]); m != nil {
		prog = strings.ToLower(m[1])
	}
	pre := src.Clean[main]
	for n := range src.Preamble {
		if src.Preamble[n] {
			pre += src.Clean[n]
		}
	}
	filepath.WalkDir(src.Root, func(p string, d fs.DirEntry, err error) error {
		if x := filepath.Ext(p); err == nil && d.Type().IsRegular() && (x == ".sty" || x == ".cls") {
			if b, err := os.ReadFile(p); err == nil {
				pre += blankComments(string(b))
			}
		}
		return nil
	})
	if strings.Contains(prog, "xe") {
		engine = "-pdfxe"
	} else if strings.Contains(prog, "lua") || reUnicode.MatchString(pre) {
		engine = "-pdflua"
	}
	name := filepath.Base(main)
	openin := "p"
	if filepath.Dir(main) != "." {
		openin = "r" // a main file in a subfolder may legitimately read ../
	}
	outb, runErr := runTeX(ctx, 10*time.Minute, dir, filepath.Dir(main), openin, "latexmk", "-norc", engine, "-bibtex-cond", "-f", "-interaction=nonstopmode", "-no-shell-escape", name)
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

func writeOutputs(ctx context.Context, src *Source, r *Result, fixed map[string]string, out, correctedPDF string, baseCh, correctedCh <-chan build, st *Status) error {
	for _, d := range []string{"corrected", "marked", "figures"} {
		if err := os.MkdirAll(filepath.Join(out, d), 0o755); err != nil {
			return err
		}
	}
	// The review is paid for: save it before anything else can go wrong.
	if err := writeReport(src, r, out); err != nil {
		return err
	}
	extra := map[string]string{}
	for _, g := range r.Figures {
		extra[fmt.Sprintf("proof-figure-%d.pdf", g.N)] = g.PDF
		if err := os.WriteFile(filepath.Join(out, "figures", fmt.Sprintf("figure-%d.tex", g.N)), []byte(g.TikZ), 0o644); err != nil {
			return err
		}
	}
	if err := overlay(filepath.Join(out, "figures"), src, nil, extra); err != nil {
		return err
	}
	markNote := ""
	marks := markAll(src, r, true)
	marked := compile(ctx, src, marks, extra, filepath.Join(out, "marked.pdf"))
	base, corrected := <-baseCh, <-correctedCh
	if b, err := os.ReadFile(correctedPDF); err == nil {
		if err := os.WriteFile(filepath.Join(out, "corrected.pdf"), b, 0o644); err != nil {
			return err
		}
	}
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
		if err := overlay(filepath.Join(out, x.dir), src, x.files, nil); err != nil {
			return err
		}
	}
	if err := overlay(filepath.Join(out, "marked", filepath.Dir(src.Order[0])), src, nil, extra); err != nil {
		return err
	}
	return writeReport(src, r, out)
}

func writeReport(src *Source, r *Result, out string) error {
	j, _ := json.MarshalIndent(M{"findings": r.Findings, "rejected": r.Refuted, "merged": r.Merged, "not_in_source": r.Ungrounded,
		"start_here": r.Priorities, "claims": r.Claims, "questions": r.Questions, "references": r.References, "figures": r.Figures, "incomplete": r.Failures, "warnings": r.Warnings}, "", "  ")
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
	if len(r.Claims) > 0 {
		b.WriteString("\n## Where your main claims are supported\n\n| Claim | Status | Best evidence | Note |\n|---|---|---|---|\n")
		cell := func(s string) string { return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "|", "\\|") }
		for _, c := range r.Claims {
			ev := "none found"
			if c.EvFile != "" {
				ev = fmt.Sprintf("%s:%d", c.EvFile, c.EvLine)
			}
			fmt.Fprintf(&b, "| %s (%s:%d) | %s | %s | %s |\n", cell(c.Claim), c.File, c.Line, c.Status, ev, cell(c.Note))
		}
	}
	if len(r.Questions) > 0 {
		b.WriteString("\n## Questions to prepare for\n")
		for i, q := range r.Questions {
			at := ""
			if q.File != "" {
				at = fmt.Sprintf(" Reread %s:%d.", q.File, q.Line)
			}
			fmt.Fprintf(&b, "\n%d. **%s**  \n   Tests: %s  \n   Answered in the thesis: %s. %s%s\n", i+1, q.Question, q.Why, q.Answered, q.Answer, at)
		}
	}
	if len(r.References) > 0 {
		ok, wrong, unknown := refCounts(r.References)
		fmt.Fprintf(&b, "\n## References\n\n%d found, %d with a problem, %d that could not be found.\n\n", ok, wrong, unknown)
		for _, x := range r.References {
			if x.Status != "exists" {
				fmt.Fprintf(&b, "- `%s` %s: %s %s\n", x.Key, x.Status, x.Note, x.Entry)
			}
		}
	}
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
	brief := func(fs []*Finding) (xs []string) {
		for _, f := range fs {
			xs = append(xs, fmt.Sprintf("%s:%d %s. %s", f.File, f.Line, f.Title, f.Problem))
		}
		return
	}
	bullets("Folded into another note about the same issue", brief(r.Merged))
	bullets("Dropped because the quoted text is not in your thesis", brief(r.Ungrounded))
	b.WriteString("\n## Not checked\n\n")
	if len(r.References) == 0 {
		b.WriteString("- Whether cited sources exist. You chose --offline\n")
	}
	b.WriteString("- Cited sources behind a paywall, beyond their abstracts\n")
	if !r.Data {
		b.WriteString("- Your raw data and code. Add them with --data to check the thesis against them\n")
	}
	fmt.Fprintf(&b, "\n_%d Claude Code jobs, about $%.2f. %d repeated findings merged, %d dropped because their quote was not in the source._\n", r.Jobs, r.Cost, len(r.Merged), len(r.Ungrounded))
	return b.String()
}

// counts tallies confirmed findings by severity. Unconfirmed ones are counted as "judge", never as errors.
func (r *Result) counts() map[string]int {
	n := map[string]int{}
	for _, f := range r.Findings {
		switch {
		case f.Applied:
			n["fixed"]++
		case f.Verdict == "confirmed":
			n[f.Severity]++
		default:
			n["judge"]++
		}
	}
	return n
}

func (r *Result) summary() string {
	n := r.counts()
	return fmt.Sprintf("%d to fix, %d to consider, %d minor, %d for you to judge. %d corrections made. %d figures suggested.",
		n["must"], n["should"], n["could"], n["judge"], n["fixed"], len(r.Figures))
}
