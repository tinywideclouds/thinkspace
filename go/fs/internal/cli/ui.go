package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

var (
	_ gate.EventSink            = (*TerminalUI)(nil)
	_ gate.Gatekeeper           = (*TerminalUI)(nil)
	_ gate.PlanReviewGatekeeper = (*TerminalUI)(nil)
	_ gate.PhaseGatekeeper      = (*TerminalUI)(nil)
)

type TerminalUI struct {
	reader *bufio.Reader
}

func NewTerminalUI() *TerminalUI {
	return &TerminalUI{
		reader: bufio.NewReader(os.Stdin),
	}
}

func NewTerminalUIWithReader(r io.Reader) *TerminalUI {
	if r == nil {
		return NewTerminalUI()
	}
	return &TerminalUI{
		reader: bufio.NewReader(r),
	}
}

func (ui *TerminalUI) stdinReader() *bufio.Reader {
	if ui.reader == nil {
		ui.reader = bufio.NewReader(os.Stdin)
	}
	return ui.reader
}

func readLine(reader *bufio.Reader) (string, bool) {
	input, err := reader.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || input == "") {
		return "", false
	}
	return strings.TrimSpace(input), true
}

func (ui *TerminalUI) OnTextChunk(chunk thinkspace.NodeChunk) {
	fmt.Print(chunk.Text)
}

func (ui *TerminalUI) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
}

func (ui *TerminalUI) ConfirmTransition(targetThinkState string, reasoning string) bool {
	fmt.Printf("\n\n⚠️  [SYSTEM] The agent has requested a transition to the '%s' domain.\n", targetThinkState)
	fmt.Printf("💡 Reasoning: %s\n", reasoning)
	fmt.Print("Allow transition? [Y/n]: ")

	input, ok := readLine(ui.stdinReader())
	if !ok {
		return false
	}
	lower := strings.ToLower(input)
	return lower == "" || lower == "y" || lower == "yes"
}

func (ui *TerminalUI) ReviewContext(turnContext gate.TurnContext) gate.ContextApprovalDecision {
	return gate.ContextApprovalDecision{
		Approved: true,
	}
}

func (ui *TerminalUI) ChooseNextStep() (flows.FlowStrategy, bool) {
	fmt.Println("\n\n[FLOW] Sub-agents have completed their tasks. How would you like to proceed?")
	fmt.Println("  1. Manual (I will review the branches myself)")
	fmt.Println("  2. Review (Manager will summarize the approaches)")
	fmt.Println("  3. Refine (Manager will synthesize the best candidate)")
	fmt.Println("  4. Skip   (Discard all candidates and continue)")
	fmt.Print("\nSelect strategy [1-4] (default 1): ")

	reader := ui.stdinReader()
	input, ok := readLine(reader)
	if !ok {
		return flows.StrategySkip, false
	}

	switch input {
	case "2":
		return flows.StrategyReview, false
	case "3":
		fmt.Print("Auto-accept synthesized result without manual review? [y/N]: ")
		autoInput, autoOK := readLine(reader)
		if !autoOK {
			return flows.StrategyRefine, false
		}
		lower := strings.ToLower(autoInput)
		return flows.StrategyRefine, lower == "y" || lower == "yes"
	case "4":
		return flows.StrategySkip, false
	default:
		return flows.StrategyManual, false
	}
}

func (ui *TerminalUI) ReviewCandidateRoster(prompt string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	if len(options) == 0 {
		return gate.CandidateReviewSelection{Accepted: false}
	}

	fmt.Printf("\n🔍 [ROSTER REVIEW] %s\n", prompt)
	for i, opt := range options {
		statusBadge := "❌ verify failed"
		if opt.Passed {
			statusBadge = "✅ verified"
		}
		roleBadge := opt.AgentID
		if opt.IsSynthesis {
			roleBadge = "synthesis"
		}
		fmt.Printf("  %d. %s [%s | %s | %d file(s)]\n", i+1, opt.BranchRef, roleBadge, statusBadge, len(opt.Files))
	}
	fmt.Println("  0. Reject all candidates")
	fmt.Print("\nSelect candidate [0-", len(options), "] (default 0): ")

	reader := ui.stdinReader()
	input, ok := readLine(reader)
	if !ok {
		return gate.CandidateReviewSelection{Accepted: false}
	}

	idx, err := strconv.Atoi(input)
	if err != nil || idx < 1 || idx > len(options) {
		fmt.Print("Optional rejection reason: ")
		reason, _ := readLine(reader)
		return gate.CandidateReviewSelection{Accepted: false, Reason: reason}
	}

	fmt.Print("Optional reason/comment: ")
	reason, _ := readLine(reader)

	return gate.CandidateReviewSelection{
		SelectedBranch: options[idx-1].BranchRef,
		Accepted:       true,
		Reason:         reason,
	}
}

func (ui *TerminalUI) ReviewEpicPlan(plan *flows.EpicGraphPlan) (bool, *flows.EpicGraphPlan, string) {
	summary := ""
	if plan != nil {
		summary = plan.SummaryMarkdown()
	}
	fmt.Printf("\n\n🗺️  [EPIC BLUEPRINT REVIEW]\n%s\n", summary)
	fmt.Print("Approve and launch Epic plan? [Y/n]: ")

	input, ok := readLine(ui.stdinReader())
	if !ok {
		return false, nil, "Aborted in CLI"
	}
	lower := strings.ToLower(input)
	if lower == "" || lower == "y" || lower == "yes" {
		return true, plan, "Approved in CLI"
	}
	return false, nil, "Rejected in CLI"
}

func (ui *TerminalUI) AwaitPhaseGate(req flows.PhaseGateRequest, _ int) flows.PhaseGateDecision {
	fmt.Printf("\n\n🏁 [GUIDED EPIC — PHASE %d/%d] %s\n", req.PhaseIndex, req.TotalPackages, req.Prompt)
	fmt.Print("Press Enter to continue, type 'stop' to halt, or enter steering instructions to replan: ")

	input, ok := readLine(ui.stdinReader())
	if !ok || input == "" || strings.EqualFold(input, "c") || strings.EqualFold(input, "continue") {
		return flows.PhaseGateDecision{Action: flows.PhaseGateContinue}
	}
	if strings.EqualFold(input, "stop") || strings.EqualFold(input, "abort") {
		return flows.PhaseGateDecision{Action: flows.PhaseGateStop, Guidance: "Stopped in CLI"}
	}
	return flows.PhaseGateDecision{
		Action:   flows.PhaseGateSteer,
		Guidance: input,
	}
}

func (ui *TerminalUI) GetChunkChannel() chan<- thinkspace.NodeChunk {
	return nil
}
