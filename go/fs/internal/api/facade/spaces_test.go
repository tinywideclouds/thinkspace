package facade_test

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
)

func TestSpaces_RESTRoundTripAndAvailableSpaces(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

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

	// Single SpaceInfo & CreateSpaceRequest round-trip
	infoBytes, err := facade.MarshalRESTSpaceInfo(facade.SpaceState{
		ID:           "early-med",
		Name:         "Early Mediterranean Societies",
		IsConfigured: true,
	})
	if err != nil {
		t.Fatalf("MarshalRESTSpaceInfo failed: %v", err)
	}
	var pbInfo pb.SpaceInfo
	if err := strict.Unmarshal(infoBytes, &pbInfo); err != nil {
		t.Fatalf("strict SpaceInfo decode failed: %v", err)
	}
	gotInfo, err := facade.UnmarshalRESTSpaceInfo(infoBytes)
	if err != nil || gotInfo.ID != "early-med" || gotInfo.Name != "Early Mediterranean Societies" || !gotInfo.IsConfigured {
		t.Errorf("unexpected SpaceInfo round-trip: %+v (err=%v)", gotInfo, err)
	}

	createBytes, err := facade.MarshalRESTCreateSpaceRequest(facade.CreateSpaceInput{
		ID:         "early-med",
		Name:       "Early Mediterranean Societies",
		ThinkState: "concept",
	})
	if err != nil {
		t.Fatalf("MarshalRESTCreateSpaceRequest failed: %v", err)
	}
	var pbCreate pb.CreateSpaceRequest
	if err := strict.Unmarshal(createBytes, &pbCreate); err != nil {
		t.Fatalf("strict CreateSpaceRequest decode failed: %v", err)
	}
	gotCreate, err := facade.UnmarshalRESTCreateSpaceRequest(createBytes)
	if err != nil || gotCreate.ID != "early-med" || gotCreate.ThinkState != "concept" {
		t.Errorf("unexpected CreateSpaceRequest round-trip: %+v (err=%v)", gotCreate, err)
	}
}
