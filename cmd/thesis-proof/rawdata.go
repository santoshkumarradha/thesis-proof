package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	// Files that could hold secrets are never copied.
	reSecret = regexp.MustCompile(`(?i)(^\.|secret|credential|password|token|\.(pem|key|p12|pfx|kdbx)$|^id_(rsa|ed25519|ecdsa))`)
	reTable  = regexp.MustCompile(`(?i)\.(csv|tsv)$`)
	reCode   = regexp.MustCompile(`(?i)\.(py|r|rmd|jl|m|ipynb|c|cc|cpp|h|java|go|rs|js|ts|sh|sql|do|sas|stan|f90)$`)
	reText   = regexp.MustCompile(`(?i)(\.(txt|md|json|jsonl|ya?ml|toml|log|dat)|^(readme|makefile))$`)
	reSkip   = regexp.MustCompile(`^(node_modules|__pycache__|venv|env|site-packages)$`)
)

const (
	maxDataFile  = 60 << 20
	maxDataTotal = 400 << 20
	maxDataFiles = 1500
	maxInventory = 120_000
)

type column struct {
	name string
	nums []float64
	text map[string]int
	n    int
}

func stats(v []float64) string {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	mean := 0.0
	for _, x := range s {
		mean += x / float64(len(s))
	}
	dev := 0.0
	for _, x := range s {
		dev += (x - mean) * (x - mean)
	}
	mid := s[len(s)/2]
	if len(s)%2 == 0 {
		mid = (s[len(s)/2-1] + s[len(s)/2]) / 2
	}
	out := fmt.Sprintf("n=%d mean=%.6g median=%.6g min=%.6g max=%.6g", len(s), mean, mid, s[0], s[len(s)-1])
	if len(s) > 1 {
		out += fmt.Sprintf(" sd=%.6g", math.Sqrt(dev/float64(len(s)-1)))
	}
	return out
}

// summarise computes exact statistics for one table, overall and for each group, so that no model has to do the sums.
func summarise(rd io.Reader, comma rune) (string, error) {
	c := csv.NewReader(rd)
	c.Comma, c.FieldsPerRecord, c.LazyQuotes, c.ReuseRecord = comma, -1, true, true
	head, err := c.Read()
	if err != nil {
		return "", err
	}
	cols := make([]*column, len(head))
	for i, h := range head {
		cols[i] = &column{name: clip(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")), 60), text: map[string]int{}}
	}
	var rows [][]string
	for {
		rec, err := c.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		row := make([]string, len(cols))
		for i := range cols {
			if i < len(rec) {
				row[i] = strings.TrimSpace(strings.Clone(rec[i]))
			}
			if row[i] == "" {
				continue
			}
			k := cols[i]
			k.n++
			if x, err := strconv.ParseFloat(row[i], 64); err == nil && !math.IsNaN(x) && !math.IsInf(x, 0) {
				k.nums = append(k.nums, x)
			}
			if len(k.text) <= 40 {
				k.text[row[i]]++
			}
		}
		rows = append(rows, row)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d rows\n", len(rows))
	numeric := func(k *column) bool { return k.n > 0 && len(k.nums) == k.n }
	var groups []int
	for i, k := range cols {
		switch {
		case k.n == 0:
			fmt.Fprintf(&b, "  %s: empty\n", k.name)
		case numeric(k):
			fmt.Fprintf(&b, "  %s: %s", k.name, stats(k.nums))
			if k.n < len(rows) {
				fmt.Fprintf(&b, " missing=%d", len(rows)-k.n)
			}
			b.WriteByte('\n')
		default:
			fmt.Fprintf(&b, "  %s: text, %d filled", k.name, k.n)
			if len(k.text) <= 40 {
				b.WriteString(", values")
				for _, v := range sortedKeys(k.text) {
					fmt.Fprintf(&b, " %s(%d)", clip(v, 40), k.text[v])
				}
			}
			b.WriteByte('\n')
		}
		if !numeric(k) && len(k.text) > 1 && len(k.text) <= 40 && len(k.text) < len(rows) {
			groups = append(groups, i)
		}
	}
	// By each text column, and by each pair of them, which is how most result tables are laid out.
	var by [][]int
	for i, g := range groups {
		by = append(by, []int{g})
		for _, h := range groups[i+1:] {
			by = append(by, []int{g, h})
		}
	}
	for _, g := range by {
		vals := map[string]map[int][]float64{}
		count := map[string]int{}
		for _, row := range rows {
			var parts []string
			for _, i := range g {
				parts = append(parts, clip(row[i], 40))
			}
			key := strings.Join(parts, " / ")
			count[key]++
			if vals[key] == nil {
				vals[key] = map[int][]float64{}
			}
			for i, k := range cols {
				if x, err := strconv.ParseFloat(row[i], 64); err == nil && numeric(k) {
					vals[key][i] = append(vals[key][i], x)
				}
			}
		}
		if len(vals) > 60 || b.Len() > 24_000 {
			continue
		}
		var names []string
		for _, i := range g {
			names = append(names, cols[i].name)
		}
		fmt.Fprintf(&b, "  by %s:\n", strings.Join(names, " / "))
		for _, key := range sortedKeys(count) {
			fmt.Fprintf(&b, "    %s: %d rows", key, count[key])
			for i, k := range cols {
				if v := vals[key][i]; len(v) > 0 {
					fmt.Fprintf(&b, "; %s %s", k.name, stats(v))
				}
			}
			b.WriteByte('\n')
		}
	}
	return b.String(), nil
}

func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// gather copies the author's data and code into the jobs' folder and writes an inventory with exact statistics.
func gather(from, to string) (inventory string, tables, code int, err error) {
	if from, err = filepath.EvalSymlinks(from); err != nil {
		return
	}
	var b strings.Builder
	files, total, left := 0, int64(0), 0
	err = filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == from {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if reSkip.MatchString(name) || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		isTable, isCode := reTable.MatchString(name), reCode.MatchString(name)
		if !d.Type().IsRegular() || reSecret.MatchString(name) || !(isTable || isCode || reText.MatchString(name)) {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		if fi.Size() > maxDataFile || total+fi.Size() > maxDataTotal || files >= maxDataFiles {
			left++
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			left++
			return nil
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			return err
		}
		files++
		total += fi.Size()
		fmt.Fprintf(&b, "\ndata/%s (%d bytes)", filepath.ToSlash(rel), fi.Size())
		if isCode {
			code++
		}
		if isTable && b.Len() < maxInventory {
			comma := ','
			if strings.HasSuffix(strings.ToLower(name), ".tsv") {
				comma = '\t'
			} else if line, _, _ := bytes.Cut(data, []byte("\n")); bytes.Count(line, []byte(";")) > bytes.Count(line, []byte(",")) {
				comma = ';'
			}
			if s, err := summarise(bytes.NewReader(data), comma); err == nil {
				tables++
				b.WriteString(": " + s)
			} else {
				b.WriteString(": could not be read as a table")
			}
		}
		return nil
	})
	if left > 0 {
		fmt.Fprintf(&b, "\n%d further files were too large to include.", left)
	}
	return clip(b.String(), maxInventory), tables, code, err
}

var (
	rawPass = pass{"raw data", `Check the tables and figures below against the author's raw data. The inventory lists exact statistics computed by a program: rely on them, and do not do long sums yourself. Open the raw files with the Read tool when you need single rows.
For each table or figure, find the file and columns it was made from. Then compare every number you can: values, sample sizes, spreads, rankings and highlighted results. Consider units, rounding, filtering and a different average before calling anything wrong, and look in the code for how the number was made.
Report only real disagreements, and give the value in the thesis, the value in the data and the file it came from. If no file matches, report nothing.`}
	codePass = pass{"code", `Compare the author's code with what the thesis says was done. Open the files that matter with the Read tool.
Check methods, formulas, parameters, preprocessing, splits, seeds, number of runs, metrics and statistical tests. Look for steps in the code that the thesis does not mention and that change a result, such as dropped rows, clipped values or tuning on test data, and for errors in the code that would change a reported result.
Report only differences you can show, naming the file and line of code. Quote the passage of the thesis that disagrees.`}
)

// rawData checks the thesis against the data and code it is based on.
func (r *reviewer) rawData(ctx context.Context, folder string) {
	r.st.expect(stageData, 1)
	inv, tables, code, err := gather(folder, filepath.Join(r.c.dir, "data"))
	if err != nil || inv == "" {
		if err == nil {
			err = errors.New("no data tables, code or text files were found")
		}
		r.c.fail("raw data", err.Error())
		r.st.step(stageData, false)
		return
	}
	os.WriteFile(filepath.Join(r.c.dir, "data", "INVENTORY.txt"), []byte(inv), 0o600)
	r.mu.Lock()
	r.hasData = true
	r.mu.Unlock()
	var wg sync.WaitGroup
	run := func(name string, p pass, body string) {
		r.st.expect(stageData, 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.run(ctx, stageData, name, p, body+"\n\nThe author's files:\n"+inv, true)
		}()
	}
	if tables > 0 || code == 0 {
		xs := r.src.exhibits()
		const size = 4
		for i := 0; i < len(xs); i += size {
			var b strings.Builder
			for _, x := range xs[i:min(i+size, len(xs))] {
				fmt.Fprintf(&b, "\nThe %s in %s at line %d:\n%s\n", x.kind, x.file, x.line, numbered(x.file, x.text, x.line))
			}
			run(fmt.Sprintf("raw data %d", i/size+1), rawPass, b.String())
		}
		run("raw data in the text", rawPass, "\nInstead of single tables, check the numbers stated in the abstract, the running text and the conclusion.\n")
	}
	if code > 0 {
		run("code", codePass, "")
	}
	r.st.step(stageData, true)
	wg.Wait()
}
