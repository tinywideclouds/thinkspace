package thinkspace

import (
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const (
	EventCandidateResolution = thinkgraph.EventCandidateResolution
	EventFileUpdate          = thinkgraph.EventFileUpdate
)

const (
	VerificationUnspecified = ""
	VerificationVerified    = "verified"
	VerificationFailed      = "verify_failed"
	VerificationNoChanges   = "no_changes"
	VerificationSkipped     = "verify_skipped"

	ResolutionPending    = "pending"
	ResolutionAccepted   = "accepted"
	ResolutionRejected   = "rejected"
	ResolutionSuperseded = "superseded"
)

type FileChangeRef = workbench.FileChangeRef

type CandidateResolution struct {
	CandidateID        string          `json:"candidate_id"`
	Passed             bool            `json:"passed"`
	VerificationStatus string          `json:"verification_status,omitempty"`
	ResolutionStatus   string          `json:"resolution_status,omitempty"`
	Accepted           bool            `json:"accepted"`
	BaseRef            string          `json:"base_ref,omitempty"`
	TargetRef          string          `json:"target_ref,omitempty"`
	Files              []FileChangeRef `json:"files,omitempty"`
	Reason             string          `json:"reason"`
}

type FileUpdate struct {
	Path   string `json:"path"`
	Action string `json:"action"` // e.g., "create", "modify", "delete"
}