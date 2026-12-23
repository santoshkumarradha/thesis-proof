package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Source is the LaTeX project, held in memory. The input folder is only read.
type Source struct {
	Root     string
	Order    []string          // reachable .tex files in reading order; Order[0] is the main file
	Text     map[string]string // original text
	Clean    map[string]string // same byte length, with comments blanked out
	Preamble map[string]bool   // files pulled in before \begin{document}
	Bib      map[string]string // citation key -> compact description
	Warnings []string
}

var (
	reDocClass = regexp.MustCompile(`\\documentclass`)
	reInput    = regexp.MustCompile(`\\(?:input|include|subfile)\s*\{([^}]+)\}|\\(?:sub)?import\*?\s*\{([^}]*)\}\s*\{([^}]+)\}`)
	reBibEntry = regexp.MustCompile(`(?m)^\s*@(\w+)\s*[{(]\s*([^,\s]+)\s*,`)
	reBblKey   = regexp.MustCompile(`\\bibitem\s*(?:\[(?:[^\[\]]|\[[^\]]*\])*\])?\s*\{([^}]+)\}|\\entry\{([^}]+)\}`)
)

// blankComments replaces % comments with spaces so that byte offsets stay valid.
func blankComments(s string) string {
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '%':
			for i < len(b) && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		}
	}
	return string(b)
}

func lineOf(s string, pos int) int { return strings.Count(s[:pos], "\n") + 1 }

func load(root, main string) (*Source, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return nil, err
	}
	s := &Source{Root: root, Text: map[string]string{}, Clean: map[string]string{}, Preamble: map[string]bool{}, Bib: map[string]string{}}
	var tex, bibs, bbls []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		switch strings.ToLower(filepath.Ext(p)) {
		case ".tex":
			tex = append(tex, rel)
		case ".bib":
			bibs = append(bibs, rel)
		case ".bbl":
			bbls = append(bbls, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	read := func(rel string) string {
		b, _ := os.ReadFile(filepath.Join(root, rel))
		return strings.ToValidUTF8(string(b), "?")
	}
	if main == "" {
		var mains []string
		for _, t := range tex {
			c := blankComments(read(t))
			if reDocClass.MatchString(c) && strings.Contains(c, `\begin{document}`) {
				mains = append(mains, t)
			}
		}
		if len(mains) != 1 {
			return nil, fmt.Errorf("need exactly one main .tex file, found %v; choose one with --main", mains)
		}
		main = mains[0]
	}
	base := filepath.Dir(main)
	var visit func(rel string, pre bool)
	visit = func(rel string, pre bool) {
		rel = filepath.Clean(rel)
		if _, seen := s.Text[rel]; seen {
			return
		}
		if !filepath.IsLocal(rel) {
			s.Warnings = append(s.Warnings, "Skipped a file outside the folder: "+rel)
			return
		}
		if real, err := filepath.EvalSymlinks(filepath.Join(root, rel)); err != nil {
			s.Warnings = append(s.Warnings, "Included file not found: "+rel)
			return
		} else if r, err := filepath.Rel(root, real); err != nil || !filepath.IsLocal(r) {
			s.Warnings = append(s.Warnings, "Skipped a link leading outside the folder: "+rel)
			return
		}
		t := read(rel)
		c := blankComments(t)
		s.Order = append(s.Order, rel)
		s.Text[rel], s.Clean[rel], s.Preamble[rel] = t, c, pre
		begin := strings.Index(c, `\begin{document}`)
		for _, m := range reInput.FindAllStringSubmatchIndex(c, -1) {
			name, dir := "", ""
			if m[2] >= 0 {
				name = strings.TrimSpace(c[m[2]:m[3]])
			} else {
				dir, name = c[m[4]:m[5]], strings.TrimSpace(c[m[6]:m[7]])
			}
			if strings.ContainsAny(name, `\#`) {
				continue // built from a macro; cannot be resolved here
			}
			cand := []string{filepath.Join(base, dir, name), filepath.Join(filepath.Dir(rel), dir, name)}
			target := cand[0]
			for _, x := range []string{cand[0] + ".tex", cand[0], cand[1] + ".tex", cand[1]} {
				if st, err := os.Stat(filepath.Join(root, x)); err == nil && !st.IsDir() {
					target = x
					break
				}
			}
			visit(target, pre || (begin >= 0 && m[0] < begin))
		}
	}
	visit(main, false)
	if len(s.Order) == 0 {
		return nil, fmt.Errorf("main file %s not found", main)
	}
	for _, b := range bibs {
		parseBib(read(b), s.Bib)
	}
	for _, b := range bbls {
		for _, m := range reBblKey.FindAllStringSubmatch(read(b), -1) {
			k := m[1] + m[2]
			if _, ok := s.Bib[k]; !ok {
				s.Bib[k] = "(entry details not available)"
			}
		}
	}
	var missed []string
	for _, t := range tex {
		if _, ok := s.Text[t]; !ok {
			missed = append(missed, t)
		}
	}
	if len(missed) > 0 {
		s.Warnings = append(s.Warnings, fmt.Sprintf("%d .tex files are never included, so they were not reviewed", len(missed)))
	}
	return s, nil
}

var reBibField = regexp.MustCompile(`(?is)\b(title|year|date|journal|booktitle|author)\s*=\s*[{"]((?:[^{}"]|\{[^{}]*\})*)[}"]`)

func parseBib(t string, out map[string]string) {
	idx := reBibEntry.FindAllStringSubmatchIndex(t, -1)
	for i, m := range idx {
		end := len(t)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		kind := strings.ToLower(t[m[2]:m[3]])
		if kind == "string" || kind == "comment" || kind == "preamble" {
			continue
		}
		var parts []string
		for _, f := range reBibField.FindAllStringSubmatch(t[m[1]:end], -1) {
			parts = append(parts, strings.ToLower(f[1])+": "+clip(strings.Join(strings.Fields(f[2]), " "), 140))
		}
		out[t[m[4]:m[5]]] = strings.Join(parts, "; ")
	}
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

func numbered(name string, text string, start int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== %s ===\n", name)
	for i, l := range strings.Split(text, "\n") {
		if l = strings.TrimRight(l, " \t\r"); l != "" {
			fmt.Fprintf(&b, "%d| %s\n", start+i, l)
		}
	}
	return b.String()
}

type chunk struct {
	file  string
	start int // first line
	text  string
}

// chunks splits prose files at blank lines. Files without real prose are skipped.
func (s *Source) chunks(size int) []chunk {
	var out []chunk
	for _, f := range s.Order {
		c := s.Clean[f]
		if s.Preamble[f] {
			continue
		}
		if i := strings.Index(c, `\begin{document}`); i >= 0 {
			c = strings.Repeat("\n", strings.Count(c[:i], "\n")) + c[i:]
		}
		inline, _ := scan(c)
		prose := 0
		for i := 0; i < len(c); i++ {
			if inline[i] && c[i] >= 'a' && c[i] <= 'z' {
				prose++
			}
		}
		if prose < 150 {
			continue
		}
		var cur strings.Builder
		start := 1
		for i, l := range strings.Split(c, "\n") {
			if strings.TrimSpace(cur.String()) == "" {
				cur.Reset()
				start = i + 1
			}
			cur.WriteString(l + "\n")
			if (cur.Len() >= size && strings.TrimSpace(l) == "") || cur.Len() >= 2*size {
				out = append(out, chunk{f, start, cur.String()})
				cur.Reset()
			}
		}
		if strings.TrimSpace(cur.String()) != "" {
			out = append(out, chunk{f, start, cur.String()})
		}
	}
	return out
}

// document renders the whole thesis with line numbers, plus the cited bibliography entries.
func (s *Source) document() string {
	var b strings.Builder
	all := ""
	for _, f := range s.Order {
		if s.Preamble[f] {
			continue
		}
		b.WriteString(numbered(f, s.Clean[f], 1) + "\n")
		all += s.Clean[f]
	}
	var keys []string
	for k := range s.Bib {
		if strings.Contains(all, k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	b.WriteString("=== bibliography (cited entries) ===\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "[%s] %s\n", k, s.Bib[k])
	}
	return b.String()
}

// locate finds a quote in the source, tolerating only whitespace differences.
func (s *Source) locate(file, quote string, line int) (a, b int, unique, ok bool) {
	words := strings.Fields(quote)
	text, exists := s.Clean[file]
	if !exists || len(words) == 0 {
		return
	}
	for i := range words {
		words[i] = regexp.QuoteMeta(words[i])
	}
	re, err := regexp.Compile(strings.Join(words, `\s+`))
	if err != nil {
		return
	}
	hits := re.FindAllStringIndex(text, -1)
	if len(hits) == 0 {
		return
	}
	best, dist := hits[0], 1<<30
	for _, h := range hits {
		d := lineOf(text, h[0]) - line
		if d < 0 {
			d = -d
		}
		if d < dist {
			best, dist = h, d
		}
	}
	return best[0], best[1], len(hits) == 1 || dist <= 2, true
}

var (
	reLabel  = regexp.MustCompile(`\\label\s*\{([^}]+)\}|\blabel\s*=\s*\{?([\w:.\-]+)`)
	reRef    = regexp.MustCompile(`\\(?:eq|auto|page|name|c|C|v|sub)?ref\*?\s*\{([^}]+)\}`)
	reCite   = regexp.MustCompile(`\\[a-zA-Z]*cite[a-zA-Z]*\*?\s*(?:\[[^\]]*\]\s*)*\{([^}]+)\}`)
	reDraft  = regexp.MustCompile(`\b(?:TODO|FIXME|XXX|TBD)\b|\?\?`)
	reWord   = regexp.MustCompile(`[A-Za-z]+`)
	reFigTab = regexp.MustCompile(`^(?:fig|tab)`)
)

// lint runs the checks that need no model.
func (s *Source) lint() []*Finding {
	var out []*Finding
	add := func(file string, a, b int, title, problem, fix, repl, sev string) {
		out = append(out, &Finding{File: file, Line: lineOf(s.Clean[file], a), Quote: s.Clean[file][a:b], Title: title, Problem: problem,
			Suggestion: fix, Replacement: repl, Severity: sev, Confidence: "high", Pass: "lint"})
	}
	labels, used := map[string]bool{}, map[string]bool{}
	type loc struct {
		file string
		a, b int
	}
	first := map[string]loc{}
	for _, f := range s.Order {
		for _, m := range reLabel.FindAllStringSubmatchIndex(s.Clean[f], -1) {
			c := s.Clean[f]
			explicit := m[2] >= 0
			k := ""
			if explicit {
				k = c[m[2]:m[3]]
			} else {
				k = c[m[4]:m[5]]
			}
			if explicit && labels[k] {
				if _, dup := first[k]; dup {
					add(f, m[0], m[1], "Label defined twice", "The label "+k+" is defined more than once, so references to it may point to the wrong place.", "Rename one of the labels.", "", "must")
				}
			}
			labels[k] = true
			if explicit {
				if _, ok := first[k]; !ok {
					first[k] = loc{f, m[0], m[1]}
				}
			}
		}
	}
	for _, f := range s.Order {
		if s.Preamble[f] {
			continue
		}
		c := s.Clean[f]
		inline, _ := scan(c)
		each := func(re *regexp.Regexp, fn func(a, b int, key string)) {
			for _, m := range re.FindAllStringSubmatchIndex(c, -1) {
				for _, k := range strings.Split(c[m[2]:m[3]], ",") {
					if k = strings.TrimSpace(k); k != "" && !strings.ContainsAny(k, `#\*`) {
						fn(m[0], m[1], k)
					}
				}
			}
		}
		each(reRef, func(a, b int, k string) {
			used[k] = true
			if !labels[k] {
				add(f, a, b, "Reference points to nothing", "The label "+k+" is not defined anywhere, so this prints as ??.", "Correct the key or add the label.", "", "must")
			}
		})
		each(reCite, func(a, b int, k string) {
			if _, ok := s.Bib[k]; !ok && len(s.Bib) > 0 {
				add(f, a, b, "Citation missing from bibliography", "The key "+k+" has no bibliography entry.", "Add the entry or correct the key.", "", "must")
			}
		})
		for _, m := range reDraft.FindAllStringIndex(c, -1) {
			if inline[m[0]] {
				add(f, m[0], m[1], "Leftover draft marker", "A draft marker is still in the text.", "Resolve or remove it.", "", "must")
			}
		}
		words := reWord.FindAllStringIndex(c, -1)
		for i := 1; i < len(words); i++ {
			p, w := words[i-1], words[i]
			a, b := c[p[0]:p[1]], c[w[0]:w[1]]
			gap := c[p[1]:w[0]]
			l := strings.ToLower(a)
			if strings.EqualFold(a, b) && gap != "" && strings.TrimSpace(gap) == "" && !strings.Contains(gap, "\n\n") &&
				len(a) > 1 && l != "that" && l != "had" && inline[p[0]] && inline[w[1]] {
				add(f, p[0], w[1], "Repeated word", "The word \""+a+"\" appears twice in a row.", "Keep one.", a, "should")
			}
		}
	}
	keys := make([]string, 0, len(first))
	for k := range first {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		l := first[k]
		if reFigTab.MatchString(k) && !used[k] && !s.Preamble[l.file] {
			add(l.file, l.a, l.b, "Never referred to in the text", "The figure or table "+k+" is never referenced.", "Refer to it where it is discussed, or remove it.", "", "could")
		}
	}
	return out
}
