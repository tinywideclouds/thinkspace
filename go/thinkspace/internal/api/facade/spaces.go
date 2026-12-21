package facade

import (
	"strings"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
)

type CreateSpaceInput struct {
	ID         string
	Name       string
	ThinkState string
}

func MarshalRESTSpaceInfo(s SpaceState) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.SpaceInfo{
		Id:           s.ID,
		Name:         s.Name,
		IsConfigured: s.IsConfigured,
	})
}

func UnmarshalRESTSpaceInfo(data []byte) (SpaceState, error) {
	var msg pb.SpaceInfo
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return SpaceState{}, err
	}
	return SpaceState{
		ID:           msg.Id,
		Name:         msg.Name,
		IsConfigured: msg.IsConfigured,
	}, nil
}

func MarshalRESTCreateSpaceRequest(in CreateSpaceInput) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.CreateSpaceRequest{
		Id:         in.ID,
		Name:       in.Name,
		ThinkState: in.ThinkState,
	})
}

func UnmarshalRESTCreateSpaceRequest(data []byte) (CreateSpaceInput, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return CreateSpaceInput{}, nil
	}
	var msg pb.CreateSpaceRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return CreateSpaceInput{}, err
	}
	return CreateSpaceInput{
		ID:         strings.TrimSpace(msg.Id),
		Name:       strings.TrimSpace(msg.Name),
		ThinkState: strings.TrimSpace(msg.ThinkState),
	}, nil
}

func MarshalRESTSpaces(spaces []SpaceState) ([]byte, error) {
	pbSpaces := make([]*pb.SpaceInfo, 0, len(spaces))
	for _, s := range spaces {
		pbSpaces = append(pbSpaces, &pb.SpaceInfo{
			Id:           s.ID,
			Name:         s.Name,
			IsConfigured: s.IsConfigured,
		})
	}
	return protoMarshaler.Marshal(&pb.AvailableSpaces{
		Spaces: pbSpaces,
	})
}

func UnmarshalRESTSpaces(data []byte) ([]SpaceState, error) {
	var pbList pb.AvailableSpaces
	if err := protoUnmarshaler.Unmarshal(data, &pbList); err != nil {
		return nil, err
	}

	spaces := make([]SpaceState, 0, len(pbList.Spaces))
	for _, pbSpace := range pbList.Spaces {
		if pbSpace == nil {
			continue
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
	pbSpaces := make([]*pb.SpaceInfo, 0, len(spaces))
	for _, s := range spaces {
		pbSpaces = append(pbSpaces, &pb.SpaceInfo{
			Id:           s.ID,
			Name:         s.Name,
			IsConfigured: s.IsConfigured,
		})
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_AvailableSpaces{
			AvailableSpaces: &pb.AvailableSpaces{Spaces: pbSpaces},
		},
	}
	return protoMarshaler.Marshal(event)
}
