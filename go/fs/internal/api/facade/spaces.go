package facade

import (
	"encoding/json"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
)

func MarshalRESTSpaces(spaces []SpaceState) ([]byte, error) {
	var rawSpaces []json.RawMessage
	for _, s := range spaces {
		pbSpace := &pb.SpaceInfo{Id: s.ID, Name: s.Name, IsConfigured: s.IsConfigured}
		b, err := protoMarshaler.Marshal(pbSpace)
		if err != nil {
			return nil, err
		}
		rawSpaces = append(rawSpaces, b)
	}
	if rawSpaces == nil {
		rawSpaces = make([]json.RawMessage, 0)
	}
	return json.Marshal(rawSpaces)
}

func UnmarshalRESTSpaces(data []byte) ([]SpaceState, error) {
	var rawSpaces []json.RawMessage
	if err := json.Unmarshal(data, &rawSpaces); err != nil {
		return nil, err
	}

	var spaces []SpaceState
	for _, raw := range rawSpaces {
		var pbSpace pb.SpaceInfo
		if err := protoUnmarshaler.Unmarshal(raw, &pbSpace); err != nil {
			return nil, err
		}
		spaces = append(spaces, SpaceState{
			ID:           pbSpace.Id,
			Name:         pbSpace.Name,
			IsConfigured: pbSpace.IsConfigured,
		})
	}
	return spaces, nil
}

func MarshalAvailableSpaces(spaces []SpaceState) ([]byte, error) {
	var pbSpaces []*pb.SpaceInfo
	for _, s := range spaces {
		pbSpaces = append(pbSpaces, &pb.SpaceInfo{Id: s.ID, Name: s.Name, IsConfigured: s.IsConfigured})
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_AvailableSpaces{
			AvailableSpaces: &pb.AvailableSpaces{Spaces: pbSpaces},
		},
	}
	return protoMarshaler.Marshal(event)
}
