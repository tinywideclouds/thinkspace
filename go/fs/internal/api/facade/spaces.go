package facade

import (
	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
)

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
