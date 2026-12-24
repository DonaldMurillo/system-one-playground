package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

// cliStdin is the input stream used by interactive clarification prompts.
// Tests may swap it to supply scripted answers without mutating os.Stdin.
var cliStdin io.Reader = os.Stdin

// collectIntentAnswers inspects Pass 1 IntentGraph open gaps (needs_info or
// ambiguous steps/modifiers) and prompts the user interactively on stderr/stdin.
func collectIntentAnswers(source string, modules *sos.ModuleTable, stdin io.Reader, stderr io.Writer) (map[int]string, error) {
	graph := sos.BuildIntentGraph(source, modules)
	if graph == nil {
		return nil, nil
	}
	var open []*sos.IntentNode
	for _, n := range graph.Nodes {
		if (n.Kind == sos.IntentKindStep || n.Kind == sos.IntentKindModifier) && (n.Status == sos.IntentNeedsInfo || n.Status == sos.IntentAmbiguous) {
			open = append(open, n)
		}
	}
	if len(open) == 0 {
		return nil, nil
	}
	if stdin == nil {
		stdin = os.Stdin
	}
	reader := bufio.NewReader(stdin)
	answers := make(map[int]string, len(open))
	fmt.Fprintf(stderr, "IntentGraph found %d open clarification(s):\n", len(open))
	for _, n := range open {
		fmt.Fprintf(stderr, "\nLine %d [%s]: %s\n", n.Line, n.Status, n.Source)
		if n.Message != "" {
			fmt.Fprintf(stderr, "  Question: %s\n", n.Message)
		}
		choices := sos.PromptChoicesForIntentNode(n)
		for i, ch := range choices {
			fmt.Fprintf(stderr, "  [%d] %s\n", i+1, ch)
		}
		fmt.Fprintf(stderr, "  Choice (number, keyword, or canonical SOS): ")
		line, err := reader.ReadString('\n')
		if err != nil && strings.TrimSpace(line) == "" {
			return nil, fmt.Errorf("interactive clarification aborted at line %d: %w", n.Line, err)
		}
		ans := strings.TrimSpace(line)
		if ans == "" {
			return nil, fmt.Errorf("interactive clarification aborted: empty answer for line %d", n.Line)
		}
		answers[n.Line] = ans
	}
	fmt.Fprintln(stderr)
	return answers, nil
}
