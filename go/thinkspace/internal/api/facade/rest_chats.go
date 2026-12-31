package facade

import (
	"strings"
	"time"

	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type PatchDigestInput struct {
	IsSticky    *bool
	Title       *string
	Tags        []string
	ReplaceTags bool
}

type BatchUpdateEventTagsInput struct {
	EventIDs      []string
	AddTags       []string
	RemoveTags    []string
	ReplaceTags   []string
	ClearExisting bool
}

func UnmarshalRESTPatchDigestRequest(data []byte) (PatchDigestInput, error) {
	var msg pb.PatchDigestRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return PatchDigestInput{}, err
	}
	return PatchDigestInput{
		IsSticky:    msg.IsSticky,
		Title:       msg.Title,
		Tags:        thinkspace.NormalizeSemanticTags(msg.Tags),
		ReplaceTags: msg.ReplaceTags,
	}, nil
}

func UnmarshalRESTBatchUpdateEventTagsRequest(data []byte) (BatchUpdateEventTagsInput, error) {
	var msg pb.BatchUpdateEventTagsRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return BatchUpdateEventTagsInput{}, err
	}
	var ids []string
	for _, rawID := range msg.EventIds {
		if trimmed := strings.TrimSpace(rawID); trimmed != "" {
			ids = append(ids, trimmed)
		}
	}
	return BatchUpdateEventTagsInput{
		EventIDs:      ids,
		AddTags:       thinkspace.NormalizeSemanticTags(msg.AddTags),
		RemoveTags:    thinkspace.NormalizeSemanticTags(msg.RemoveTags),
		ReplaceTags:   thinkspace.NormalizeSemanticTags(msg.ReplaceTags),
		ClearExisting: msg.ClearExisting,
	}, nil
}

func MarshalRESTBatchUpdateEventTagsResponse(nodes []thinkgraph.Node, activeMainTrack string) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.BatchUpdateEventTagsResponse{
		Events: ProjectEventsForTrack(nodes, activeMainTrack),
	})
}

type PinEventInput struct {
	PinUI      *bool
	PinContext *bool
}

func mapChatMetaToProto(m thinkspace.ChatMeta) *pb.ChatMeta {
	createdAt := ""
	if !m.CreatedAt.IsZero() {
		createdAt = m.CreatedAt.UTC().Format(time.RFC3339)
	}
	return &pb.ChatMeta{
		Id:               m.ID,
		Name:             m.Name,
		CreatedAt:        createdAt,
		SourceRoot:       m.EffectiveSourceRoot(),
		ActiveThinkState: m.ActiveThinkState,
		ActiveBranch:     m.ActiveBranch,
	}
}

func mapChatMetaFromProto(m *pb.ChatMeta) thinkspace.ChatMeta {
	if m == nil {
		return thinkspace.ChatMeta{}
	}
	var createdAt time.Time
	if m.CreatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, m.CreatedAt); err == nil {
			createdAt = parsed
		}
	}
	return thinkspace.ChatMeta{
		ID:               m.Id,
		Name:             m.Name,
		CreatedAt:        createdAt,
		SourceRoot:       m.SourceRoot,
		ActiveThinkState: m.ActiveThinkState,
		ActiveBranch:     m.ActiveBranch,
	}
}

func MarshalRESTChatMeta(m thinkspace.ChatMeta) ([]byte, error) {
	return protoMarshaler.Marshal(mapChatMetaToProto(m))
}

func UnmarshalRESTChatMeta(data []byte) (thinkspace.ChatMeta, error) {
	var msg pb.ChatMeta
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return thinkspace.ChatMeta{}, err
	}
	return mapChatMetaFromProto(&msg), nil
}

func MarshalRESTChatMetaList(chats []thinkspace.ChatMeta) ([]byte, error) {
	pbChats := make([]*pb.ChatMeta, 0, len(chats))
	for _, c := range chats {
		pbChats = append(pbChats, mapChatMetaToProto(c))
	}
	return protoMarshaler.Marshal(&pb.ChatMetaList{Chats: pbChats})
}

func UnmarshalRESTChatMetaList(data []byte) ([]thinkspace.ChatMeta, error) {
	var msg pb.ChatMetaList
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return nil, err
	}
	out := make([]thinkspace.ChatMeta, 0, len(msg.Chats))
	for _, c := range msg.Chats {
		out = append(out, mapChatMetaFromProto(c))
	}
	return out, nil
}

func UnmarshalRESTCreateChatOptions(data []byte) (thinkspace.CreateChatOptions, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return thinkspace.CreateChatOptions{}, nil
	}
	var msg pb.CreateChatRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return thinkspace.CreateChatOptions{}, err
	}
	return thinkspace.CreateChatOptions{
		Name:             msg.Name,
		SourceRoot:       strings.TrimSpace(msg.SourceRoot),
		ActiveThinkState: strings.TrimSpace(msg.ActiveThinkState),
		FocusPrompt:      strings.TrimSpace(msg.FocusPrompt),
	}, nil
}

func UnmarshalRESTCreateChatRequest(data []byte) (string, error) {
	opts, err := UnmarshalRESTCreateChatOptions(data)
	if err != nil {
		return "", err
	}
	return opts.Name, nil
}

func MarshalRESTGraphEventsForTrack(nodes []thinkgraph.Node, activeMainTrack string) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.GraphEventList{
		Events: ProjectEventsForTrack(nodes, activeMainTrack),
	})
}

func MarshalRESTGraphEvents(nodes []thinkgraph.Node) ([]byte, error) {
	return MarshalRESTGraphEventsForTrack(nodes, "")
}

func mapDigestMetaToProto(d thinkgraph.DigestMeta) *pb.DigestMeta {
	summarized := make([]string, 0, len(d.SummarizedEvents))
	for _, id := range d.SummarizedEvents {
		if id != uuid.Nil() {
			summarized = append(summarized, id.String())
		}
	}
	return &pb.DigestMeta{
		Id:               d.ID.String(),
		Kind:             mapDigestKindToProto(d.EffectiveKind()),
		Title:            d.Title,
		Summary:          d.Summary,
		IsSticky:         d.IsSticky,
		Tags:             append([]string(nil), d.Tags...),
		SummarizedEvents: summarized,
	}
}

func MarshalRESTDigestMeta(d thinkgraph.DigestMeta) ([]byte, error) {
	return protoMarshaler.Marshal(mapDigestMetaToProto(d))
}

func MarshalRESTDigestList(digests []thinkgraph.DigestMeta) ([]byte, error) {
	pbDigests := make([]*pb.DigestMeta, 0, len(digests))
	for _, d := range digests {
		pbDigests = append(pbDigests, mapDigestMetaToProto(d))
	}
	return protoMarshaler.Marshal(&pb.DigestList{Digests: pbDigests})
}

func UnmarshalRESTPinEventRequest(data []byte) (PinEventInput, error) {
	var msg pb.PinEventRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return PinEventInput{}, err
	}
	return PinEventInput{
		PinUI:      msg.PinUi,
		PinContext: msg.PinContext,
	}, nil
}

func UnmarshalRESTUpdateEventRequest(data []byte) (string, error) {
	var msg pb.UpdateEventRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return "", err
	}
	return msg.Content, nil
}

func UnmarshalRESTDetachEventRequest(data []byte) (string, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return "", nil
	}
	var msg pb.DetachEventRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return "", err
	}
	return strings.TrimSpace(msg.Reason), nil
}

func mapSpaceContextToProto(sc thinkgraph.SpaceContext) *pb.SpaceContext {
	return &pb.SpaceContext{
		Id:      sc.ID.String(),
		Content: sc.Content,
		Tags:    append([]string(nil), sc.Tags...),
	}
}

func MarshalRESTSpaceContext(sc thinkgraph.SpaceContext) ([]byte, error) {
	return protoMarshaler.Marshal(mapSpaceContextToProto(sc))
}

func MarshalRESTSpaceContextList(contexts []thinkgraph.SpaceContext) ([]byte, error) {
	pbContexts := make([]*pb.SpaceContext, 0, len(contexts))
	for _, sc := range contexts {
		pbContexts = append(pbContexts, mapSpaceContextToProto(sc))
	}
	return protoMarshaler.Marshal(&pb.SpaceContextList{Contexts: pbContexts})
}

func UnmarshalRESTCreateSpaceContextRequest(data []byte) (content string, tags []string, err error) {
	var msg pb.CreateSpaceContextRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return "", nil, err
	}
	return msg.Content, append([]string(nil), msg.Tags...), nil
}

func MarshalRESTLensResult(tag string, res thinkgraph.LensResult) ([]byte, error) {
	pbContexts := make([]*pb.SpaceContext, 0, len(res.SpaceContexts))
	for _, sc := range res.SpaceContexts {
		pbContexts = append(pbContexts, mapSpaceContextToProto(sc))
	}
	pbDigests := make([]*pb.DigestMeta, 0, len(res.Digests))
	for _, d := range res.Digests {
		pbDigests = append(pbDigests, mapDigestMetaToProto(d))
	}
	return protoMarshaler.Marshal(&pb.LensResult{
		Tag:           tag,
		SpaceContexts: pbContexts,
		Digests:       pbDigests,
		Events:        ProjectEvents(res.Nodes),
	})
}