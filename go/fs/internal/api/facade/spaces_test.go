package facade_test

import (
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
)

func TestSpaces_RESTRoundTripAndAvailableSpaces(t *testing.T) {
	input := []facade.SpaceState{
		{ID: "golang", Name: "Golang", IsConfigured: true},
		{ID: "draft", Name: "Draft", IsConfigured: false},
	}

	restBytes, err := facade.MarshalRESTSpaces(input)
	if err != nil {
		t.Fatalf("MarshalRESTSpaces failed: %v", err)
	}
	if !strings.Contains(string(restBytes), `"spaces"`) {
		t.Errorf("expected proto AvailableSpaces wrapper with 'spaces' field, got: %s", string(restBytes))
	}
	roundTripped, err := facade.UnmarshalRESTSpaces(restBytes)
	if err != nil {
		t.Fatalf("UnmarshalRESTSpaces failed: %v", err)
	}
	if len(roundTripped) != 2 || !roundTripped[0].IsConfigured || roundTripped[1].IsConfigured {
		t.Errorf("unexpected round-tripped spaces: %+v", roundTripped)
	}

	wsBytes, err := facade.MarshalAvailableSpaces(input)
	if err != nil || !strings.Contains(string(wsBytes), "availableSpaces") {
		t.Errorf("MarshalAvailableSpaces failed: %s (err=%v)", string(wsBytes), err)
	}
}
