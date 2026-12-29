// Command screencheck reads the log of a repo and says if Claude keeps to the
// two blocks: a voice and a screen (G4 of the two-channels PRD). It prints the
// last 10 answers with their voice and screen text, one table row for each,
// and a verdict.
//
//	go run ./tools/screencheck <data_dir> <repo id>
//
// Steps: docs/plan/benchmarks/two-channels-device.md.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/turnlog"
)

const (
	wantTurns = 10 // how many answers the check reads
	wantGood  = 9  // how many of them must be good
	readBack  = 500
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/screencheck <data_dir> <repo id>")
		os.Exit(2)
	}
	if err := check(os.Stdout, os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "screencheck:", err)
		os.Exit(1)
	}
}

// check prints the report on the newest answers in the log of repo.
func check(out io.Writer, dataDir, repo string) error {
	path := turnlog.Path(dataDir, repo)
	if _, err := os.Stat(path); err != nil {
		return err
	}
	lines, err := turnlog.Screens(dataDir, repo, readBack)
	if err != nil {
		return err
	}
	answers, failed, old := newestAnswers(lines)
	if len(answers) == 0 {
		return fmt.Errorf("%s has no answer with a screen", path)
	}

	var rows strings.Builder
	table := tabwriter.NewWriter(&rows, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "#\tresult\tblocks\tstatus\tbullets\tcolumns\trepeats\ttags\t|\twords\tsentences\tquestions\tnext\treplay")
	good := 0
	for i, ev := range answers {
		result := *ev.Result
		got := shapeOf(result)
		problems := got.problems()
		verdict := "good"
		if len(problems) > 0 {
			verdict = "BAD"
		} else {
			good++
		}
		status := yesNo(got.hasStatus)
		if !got.hasScreen {
			status = "-" // the server wrote it
		}
		printAnswer(out, i+1, ev, problems)
		fmt.Fprintf(table, "%d\t%s\t%s\t%s\t%d\t%d\t%d\t%s\t|\t%d\t%d\t%d\t%d\t%s\n", i+1, verdict,
			yesNo(got.hasSpoken && got.hasScreen), status, got.bullets, got.columns, len(got.repeated), okBad(!got.hasStrayTag && !got.hasEndTag && !got.hasOpenCode),
			got.words, got.sentences, got.questions, got.nextLines, yesNo(result.ScreenAudio != ""))
	}
	table.Flush()
	fmt.Fprintf(out, "== Table (the columns after | have no rule: 1-3 sentences and under 60 words, 1 question and 1 next line at most)\n%s\n", rows.String())
	if failed > 0 {
		fmt.Fprintf(out, "%d failed turn(s) are left out.\n", failed)
	}
	if old > 0 {
		fmt.Fprintf(out, "%d old answer(s) with no screen in the log are left out.\n", old)
	}
	switch {
	case len(answers) < wantTurns:
		fmt.Fprintf(out, "SHAPE: NOT DONE. %d of %d are good, but the check needs %d answers.\n", good, len(answers), wantTurns)
	case good < wantGood:
		fmt.Fprintf(out, "SHAPE: NOT PASSED. %d of %d are good, and the check needs %d.\n", good, len(answers), wantGood)
	default:
		fmt.Fprintf(out, "SHAPE: PASS. %d of %d are good, and the check needs %d.\n", good, len(answers), wantGood)
	}
	return nil
}

// newestAnswers picks the last wantTurns answers with a screen, oldest first,
// from log lines that are newest first. It counts the failed turns and the
// answers from before screens existed that stand between them.
func newestAnswers(lines []agui.Event) (answers []agui.Event, failed, old int) {
	for _, ev := range lines {
		switch {
		case len(answers) == wantTurns:
			return answers, failed, old
		case ev.Type != agui.RunFinished:
			failed++
		case ev.Result.Screen == "":
			old++
		default:
			answers = append([]agui.Event{ev}, answers...)
		}
	}
	return answers, failed, old
}

// printAnswer shows what a person must read: the voice against the screen.
func printAnswer(out io.Writer, number int, ev agui.Event, problems []string) {
	result := ev.Result
	fmt.Fprintf(out, "== %d. %s (%s)\n", number, result.Transcript, time.UnixMilli(ev.Timestamp).Format("Jan 2 15:04"))
	for _, problem := range problems {
		fmt.Fprintf(out, "BAD: %s\n", problem)
	}
	if before := strings.TrimSpace(strings.TrimSuffix(result.Spoken, result.ScreenSpoken)); before != "" {
		fmt.Fprintf(out, "Said before the answer: %s\n", before)
	}
	fmt.Fprintf(out, "Voice: %s\n", result.ScreenSpoken)
	for _, line := range strings.Split(result.Screen, "\n") {
		fmt.Fprintf(out, "    | %s\n", line)
	}
	if result.Reply != "" {
		fmt.Fprintf(out, "Outside the blocks: %s\n", strings.Join(strings.Fields(result.Reply), " "))
	}
	if result.Note != "" {
		fmt.Fprintf(out, "Note: %s\n", result.Note)
	}
	fmt.Fprintln(out)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "NO"
}

func okBad(b bool) string {
	if b {
		return "ok"
	}
	return "BAD"
}
