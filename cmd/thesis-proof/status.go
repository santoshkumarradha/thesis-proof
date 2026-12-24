package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	stageRead    = "Reading each section"
	stageWhole   = "Reading as an examiner"
	stageData    = "Checking data and evidence"
	stageAgain   = "Looking for what was missed"
	stageRefs    = "Looking up references"
	stageFigures = "Designing figures"
	stageCheck   = "Double-checking findings"
	stageBuild   = "Building your PDFs"
)

var stages = []string{stageRead, stageWhole, stageData, stageAgain, stageRefs, stageFigures, stageCheck, stageBuild}

// Status is a small live display. On a terminal it redraws in place; elsewhere it prints a line per finished stage.
type Status struct {
	w      io.Writer
	tty    bool
	title  string
	start  time.Time
	spent  func() (float64, int)
	mu     sync.Mutex
	total  map[string]int
	done   map[string]int
	failed map[string]int
	count  int
	latest string
	lines  int
	tick   int
	stop   chan struct{}
	ended  sync.WaitGroup
}

func newStatus(title string) *Status {
	fi, err := os.Stdout.Stat()
	s := &Status{w: os.Stdout, tty: err == nil && fi.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb", title: title, start: time.Now(),
		total: map[string]int{}, done: map[string]int{}, failed: map[string]int{}, stop: make(chan struct{})}
	fmt.Fprintf(s.w, "\n  %s\n\n", title)
	if s.tty {
		s.ended.Add(1)
		go func() {
			defer s.ended.Done()
			t := time.NewTicker(120 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					s.draw()
				case <-s.stop:
					s.draw()
					return
				}
			}
		}()
	}
	return s
}

func (s *Status) expect(stage string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total[stage] += n
}

func (s *Status) step(stage string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done[stage]++
	if !ok {
		s.failed[stage]++
	}
	if !s.tty && s.done[stage] == s.total[stage] {
		mark, note := "✓", ""
		if s.failed[stage] > 0 {
			mark, note = "!", fmt.Sprintf("  %d did not finish", s.failed[stage])
		}
		fmt.Fprintf(s.w, "  %s %-28s %s%s\n", mark, stage, clock(time.Since(s.start)), note)
	}
}

func (s *Status) found(f *Finding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count++
	s.latest = f.Title
}

func (s *Status) close() { close(s.stop); s.ended.Wait() }

func clock(d time.Duration) string {
	return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

func (s *Status) draw() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tick++
	const dim, bold, blue, green, amber, off = "\x1b[2m", "\x1b[1m", "\x1b[34m", "\x1b[32m", "\x1b[33m", "\x1b[0m"
	var out []string
	for _, g := range stages {
		t, d := s.total[g], s.done[g]
		switch {
		case t == 0:
			out = append(out, fmt.Sprintf("  %s·  %s%s", dim, g, off))
		case d >= t:
			note := ""
			if s.failed[g] > 0 {
				note = fmt.Sprintf("  %s%d did not finish%s", amber, s.failed[g], off)
			}
			out = append(out, fmt.Sprintf("  %s✓%s  %s%s", green, off, g, note))
		default:
			const w = 20
			fill := d * w / t
			spin := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")[s.tick%10]
			out = append(out, fmt.Sprintf("  %s%c%s  %-28s %s%s%s%s%s  %d/%d", blue, spin, off, g, blue, strings.Repeat("━", fill), off+dim, strings.Repeat("━", w-fill), off, d, t))
		}
	}
	cost := 0.0
	if s.spent != nil {
		cost, _ = s.spent()
	}
	out = append(out, "", fmt.Sprintf("  %s%d%s possible issues so far   %s%s   $%.2f%s", bold, s.count, off, dim, clock(time.Since(s.start)), cost, off),
		fmt.Sprintf("  %s%s%s", dim, clip(s.latest, 64), off))
	if s.lines > 0 {
		fmt.Fprintf(s.w, "\x1b[%dA", s.lines)
	}
	fmt.Fprint(s.w, "\x1b[J"+strings.Join(out, "\n")+"\n")
	s.lines = len(out)
}
