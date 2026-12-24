// thesis-proof reviews a LaTeX thesis with many Claude Code jobs in parallel and
// returns a marked-up PDF, a corrected copy and a report. The input is never modified.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

var version = "0.1.0"

type Options struct {
	Main, Out, Fast, Deep string
	Concurrency, Figures  int
	MaxUSD                float64
	Offline               bool
	Data                  string
}

func main() {
	if claude := os.Getenv(envShim); claude != "" {
		os.Exit(runShim(claude))
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "\n  "+err.Error())
		os.Exit(1)
	}
}

func run() error {
	var o Options
	fl := flag.NewFlagSet("thesis-proof", flag.ExitOnError)
	fl.StringVar(&o.Main, "main", "", "main .tex file, if it cannot be detected")
	fl.StringVar(&o.Out, "out", "", "output folder (default: next to the thesis)")
	fl.StringVar(&o.Fast, "fast-model", "sonnet", "model for section-by-section reading")
	fl.StringVar(&o.Deep, "deep-model", "opus", "model for whole-thesis reading and checking")
	fl.IntVar(&o.Concurrency, "concurrency", 10, "jobs at once for each of the two models")
	fl.IntVar(&o.Figures, "figures", 3, "most figures to suggest; 0 turns this off")
	fl.Float64Var(&o.MaxUSD, "max-usd", 60, "start no new jobs past this cost")
	fl.StringVar(&o.Data, "data", "", "folder with your raw data and code, to check the thesis against")
	fl.BoolVar(&o.Offline, "offline", false, "do not look up cited sources on the web")
	dry := fl.Bool("dry-run", false, "show the plan and the free checks only")
	ver := fl.Bool("version", false, "print the version")
	fl.Usage = func() {
		fmt.Fprint(fl.Output(), "Usage: thesis-proof [options] <latex folder>\n\n")
		fl.PrintDefaults()
	}
	// Accept options before or after the folder.
	var dirs []string
	for args := os.Args[1:]; ; {
		fl.Parse(args)
		if args = fl.Args(); len(args) == 0 {
			break
		}
		dirs, args = append(dirs, args[0]), args[1:]
	}
	if *ver {
		fmt.Println(version)
		return nil
	}
	if len(dirs) != 1 || o.Concurrency < 1 {
		fl.Usage()
		os.Exit(2)
	}
	src, err := load(dirs[0], o.Main)
	if err != nil {
		return err
	}
	if *dry {
		parts, fs := src.chunks(12_000), src.lint()
		fmt.Printf("%d files, about %d words. %d reading jobs, then double-checking.\n", len(src.Order), len(src.document())/6, len(parts)*len(chunkPasses)+len(wholePasses))
		for _, f := range fs {
			fmt.Printf("  %s:%d  %s: %s\n", f.File, f.Line, f.Title, clip(f.Quote, 70))
		}
		for _, w := range src.Warnings {
			fmt.Println("  note:", w)
		}
		return nil
	}
	tools := []string{"latexmk", "pdflatex", "pdftoppm"}
	if os.Getenv(envImage) != "" {
		tools = []string{"docker"}
	}
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			return errors.New(tool + " is not installed. The Docker image includes everything needed")
		}
	}
	if o.Data != "" {
		if fi, err := os.Stat(o.Data); err != nil || !fi.IsDir() {
			return errors.New("the data folder does not exist: " + o.Data)
		}
	}
	if o.Out == "" {
		o.Out = src.Root + "-proofread-" + time.Now().Format("20060102-150405")
	}
	if o.Out, err = filepath.Abs(o.Out); err != nil {
		return err
	}
	if rel, err := filepath.Rel(src.Root, o.Out); err == nil && filepath.IsLocal(rel) {
		return errors.New("the output folder must be outside the thesis folder")
	}
	if es, err := os.ReadDir(o.Out); err == nil && len(es) > 0 {
		return errors.New("the output folder is not empty: " + o.Out)
	}
	if err := os.MkdirAll(o.Out, 0o755); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st := newStatus(fmt.Sprintf("Proofreading %s", filepath.Base(src.Root)))
	res, err := proofread(ctx, src, o, o.Out, st)
	st.close()
	if err != nil {
		os.Remove(o.Out) // only succeeds while still empty
		return err
	}
	fmt.Printf("\n  %s\n", res.summary())
	if len(res.Failures) > 0 {
		fmt.Printf("  %d checks did not finish. See report.md.\n", len(res.Failures))
	}
	for _, n := range res.Notes {
		fmt.Println("  " + n)
	}
	show := o.Out
	if host := os.Getenv("THESIS_PROOF_SHOW"); host != "" {
		show = host // the folder's real location when running in Docker
	}
	if _, err := os.Stat(filepath.Join(o.Out, "marked.pdf")); err == nil {
		fmt.Printf("\n  Read this first   %s", filepath.Join(show, "marked.pdf"))
	}
	fmt.Printf("\n  Corrected LaTeX   %s\n  Full report       %s\n\n", filepath.Join(show, "corrected"), filepath.Join(show, "report.md"))
	return nil
}
