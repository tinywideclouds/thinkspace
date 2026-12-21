package cli_test

import (
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cli"
)

func TestTerminalUI_ImplementsInterface(t *testing.T) {
	ui := cli.NewTerminalUI()
	if ui == nil {
		t.Fatal("Expected TerminalUI instance, got nil")
	}
}
