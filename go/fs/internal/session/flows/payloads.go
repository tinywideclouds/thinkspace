package flows

import (
	"encoding/json"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

const (
	EventFlowLifecycle = thinkgraph.EventFlowLifecycle
)

type FlowStatus int

const (
	FlowStatusUnspecified FlowStatus = 0
	FlowStatusRunning     FlowStatus = 1
	FlowStatusCompleted   FlowStatus = 2
	FlowStatusFailed      FlowStatus = 3
)

// FlowData represents the immutable parameters of a flow.
// This is serialized into the Node.Data field.
type FlowData struct {
	FlowID     string `json:"flow_id"`
	TaskID     string `json:"task_id"`
	TaskPrompt string `json:"task_prompt"`
}

// FileProposalPayload acts as the structured manifest for the Manager Node.
type FileProposalPayload struct {
	AgentCount int            `json:"agent_count"`
	Tasks      []SubAgentTask `json:"tasks"`
}

func (p FileProposalPayload) GraphData() (json.RawMessage, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// FlowExecutionState represents the mutable, materialized state of an active flow or epic.
// This is serialized into the Node.MaterializedState field via in-place Graph mutations.
type FlowExecutionState struct {
	Status   FlowStatus     `json:"status"`
	Summary  string         `json:"summary,omitempty"`
	Error    string         `json:"error,omitempty"`
	Agents   []AgentRecord  `json:"agents,omitempty"`
	EpicPlan *EpicGraphPlan `json:"epic_plan,omitempty"`
}

type AgentRecord struct {
	AgentID           string `json:"agent_id"`
	Passed            bool   `json:"passed"`
	Instruction       string `json:"instruction"`
	RawPayload        string `json:"raw_payload"`
	VerificationTrace string `json:"verification_trace"`
	StateDelta        string `json:"state_delta"`
	CandidateID       string `json:"candidate_id,omitempty"`
}
