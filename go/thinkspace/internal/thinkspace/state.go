package thinkspace

import "context"

// LedgerArchiver manages the independent Git timeline for conversational ledgers, digests,
// mutations, space contexts, and chat metadata under <spaceID>/chats/.
type LedgerArchiver interface {
	// Init initializes the chats Git repository and .gitignore rules if not already present.
	Init(ctx context.Context) error

	// Commit stages ledger and chat metadata changes and records a commit anchored to workbenchHeadSHA.
	Commit(ctx context.Context, message string, workbenchHeadSHA string) (string, error)
}
