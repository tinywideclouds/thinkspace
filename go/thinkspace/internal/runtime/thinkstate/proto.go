package thinkstate

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	domainthinkstate "github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// Capabilities mirrors pb.PluginCapabilities inside Go domain adapters without exposing pb types.
type Capabilities struct {
	Name                       string
	Extensions                 []string
	MarkerFiles                []string
	DefaultPatchFormat         string
	DefaultPatcherInstructions string
	ChallengeFileSuffix        string
	SupportsInitialize         bool
	SupportsMapbook            bool
	SupportsEnrichBundle       bool
	SupportsDocumentCodec      bool
	SupportsApplyPatch         bool
	SupportsProjectCandidate   bool
	SupportsPublicSurface      bool
	SupportsVerify             bool
	SupportsChallenge          bool
	DefaultConfigYAML          string
	SharedVolumeMounted        bool
	SupportsCheckRequirements  bool
}

// FileMutation describes a single file write or deletion returned by a ThinkState plugin RPC.
type FileMutation struct {
	Path    string
	Content []byte
	Deleted bool
}

func MapCapabilitiesToProto(c Capabilities) *pb.PluginCapabilities {
	return &pb.PluginCapabilities{
		Name:                       c.Name,
		Extensions:                 slices.Clone(c.Extensions),
		MarkerFiles:                slices.Clone(c.MarkerFiles),
		DefaultPatchFormat:         c.DefaultPatchFormat,
		DefaultPatcherInstructions: c.DefaultPatcherInstructions,
		ChallengeFileSuffix:        c.ChallengeFileSuffix,
		SupportsInitialize:         c.SupportsInitialize,
		SupportsMapbook:            c.SupportsMapbook,
		SupportsEnrichBundle:       c.SupportsEnrichBundle,
		SupportsDocumentCodec:      c.SupportsDocumentCodec,
		SupportsApplyPatch:         c.SupportsApplyPatch,
		SupportsProjectCandidate:   c.SupportsProjectCandidate,
		SupportsPublicSurface:      c.SupportsPublicSurface,
		SupportsVerify:             c.SupportsVerify,
		SupportsChallenge:          c.SupportsChallenge,
		DefaultConfigYaml:          c.DefaultConfigYAML,
		SharedVolumeMounted:        c.SharedVolumeMounted,
		SupportsCheckRequirements:  c.SupportsCheckRequirements,
	}
}

func MapCapabilitiesFromProto(p *pb.PluginCapabilities) Capabilities {
	if p == nil {
		return Capabilities{}
	}
	return Capabilities{
		Name:                       p.Name,
		Extensions:                 slices.Clone(p.Extensions),
		MarkerFiles:                slices.Clone(p.MarkerFiles),
		DefaultPatchFormat:         p.DefaultPatchFormat,
		DefaultPatcherInstructions: p.DefaultPatcherInstructions,
		ChallengeFileSuffix:        p.ChallengeFileSuffix,
		SupportsInitialize:         p.SupportsInitialize,
		SupportsMapbook:            p.SupportsMapbook,
		SupportsEnrichBundle:       p.SupportsEnrichBundle,
		SupportsDocumentCodec:      p.SupportsDocumentCodec,
		SupportsApplyPatch:         p.SupportsApplyPatch,
		SupportsProjectCandidate:   p.SupportsProjectCandidate,
		SupportsPublicSurface:      p.SupportsPublicSurface,
		SupportsVerify:             p.SupportsVerify,
		SupportsChallenge:          p.SupportsChallenge,
		DefaultConfigYAML:          p.DefaultConfigYaml,
		SharedVolumeMounted:        p.SharedVolumeMounted,
		SupportsCheckRequirements:  p.SupportsCheckRequirements,
	}
}

func MapRequirementsToProto(reqs []domainthinkstate.ToolchainRequirement) []*pb.ToolchainRequirement {
	if len(reqs) == 0 {
		return nil
	}
	out := make([]*pb.ToolchainRequirement, 0, len(reqs))
	for _, r := range reqs {
		out = append(out, &pb.ToolchainRequirement{
			Id:          r.ID,
			Name:        r.Name,
			CheckCmd:    r.CheckCmd,
			RequiredFor: string(r.EffectiveRequiredFor()),
			InstallHint: r.InstallHint,
		})
	}
	return out
}

func MapRequirementsFromProto(pbReqs []*pb.ToolchainRequirement) []domainthinkstate.ToolchainRequirement {
	if len(pbReqs) == 0 {
		return nil
	}
	out := make([]domainthinkstate.ToolchainRequirement, 0, len(pbReqs))
	for _, r := range pbReqs {
		if r == nil {
			continue
		}
		out = append(out, domainthinkstate.ToolchainRequirement{
			ID:          r.Id,
			Name:        r.Name,
			CheckCmd:    r.CheckCmd,
			RequiredFor: domainthinkstate.NormalizeVerifyLevel(domainthinkstate.LocalVerifyLevel(r.RequiredFor)),
			InstallHint: r.InstallHint,
		})
	}
	return out
}

func MapRequirementResultsToProto(results []domainthinkstate.RequirementCheckResult) []*pb.RequirementCheckResult {
	if len(results) == 0 {
		return nil
	}
	out := make([]*pb.RequirementCheckResult, 0, len(results))
	for _, r := range results {
		out = append(out, &pb.RequirementCheckResult{
			Id:          r.ID,
			Name:        r.Name,
			Satisfied:   r.Satisfied,
			Detail:      r.Detail,
			InstallHint: r.InstallHint,
		})
	}
	return out
}

func MapRequirementResultsFromProto(pbResults []*pb.RequirementCheckResult) []domainthinkstate.RequirementCheckResult {
	if len(pbResults) == 0 {
		return nil
	}
	out := make([]domainthinkstate.RequirementCheckResult, 0, len(pbResults))
	for _, r := range pbResults {
		if r == nil {
			continue
		}
		out = append(out, domainthinkstate.RequirementCheckResult{
			ID:          r.Id,
			Name:        r.Name,
			Satisfied:   r.Satisfied,
			Detail:      r.Detail,
			InstallHint: r.InstallHint,
		})
	}
	return out
}

func OptionsToStringMap(raw map[string]any) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		switch typed := v.(type) {
		case string:
			out[k] = typed
		case bool:
			out[k] = strconv.FormatBool(typed)
		case int:
			out[k] = strconv.Itoa(typed)
		case int64:
			out[k] = strconv.FormatInt(typed, 10)
		case float64:
			out[k] = strconv.FormatFloat(typed, 'f', -1, 64)
		default:
			if encoded, err := json.Marshal(typed); err == nil {
				out[k] = string(encoded)
			} else {
				out[k] = fmt.Sprintf("%v", typed)
			}
		}
	}
	return out
}

func OptionsFromStringMap(in map[string]string) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if b, err := strconv.ParseBool(v); err == nil && (v == "true" || v == "false") {
			out[k] = b
			continue
		}
		if n, err := strconv.Atoi(v); err == nil {
			out[k] = n
			continue
		}
		var decoded any
		if len(v) > 0 && (v[0] == '[' || v[0] == '{') && json.Unmarshal([]byte(v), &decoded) == nil {
			out[k] = decoded
			continue
		}
		out[k] = v
	}
	return out
}

func MapMapbookLayersToProto(layers map[domainthinkstate.MapbookLayer]string) map[string]string {
	if len(layers) == 0 {
		return nil
	}
	out := make(map[string]string, len(layers))
	for k, v := range layers {
		out[string(k)] = v
	}
	return out
}

func MapMapbookLayersFromProto(layers map[string]string) map[domainthinkstate.MapbookLayer]string {
	out := make(map[domainthinkstate.MapbookLayer]string, len(layers))
	for k, v := range layers {
		out[domainthinkstate.MapbookLayer(k)] = v
	}
	return out
}

func MapWorkbenchItemsToProto(items []cognition.WorkbenchItem) []*pb.FileSnapshot {
	if len(items) == 0 {
		return nil
	}
	out := make([]*pb.FileSnapshot, 0, len(items))
	for _, item := range items {
		out = append(out, &pb.FileSnapshot{
			Path:       item.Path,
			Content:    []byte(item.Content),
			TokenCount: int32(item.TokenCount),
		})
	}
	return out
}

func MapWorkbenchItemsFromProto(snaps []*pb.FileSnapshot) []cognition.WorkbenchItem {
	if len(snaps) == 0 {
		return nil
	}
	out := make([]cognition.WorkbenchItem, 0, len(snaps))
	for _, snap := range snaps {
		if snap == nil {
			continue
		}
		content := string(snap.Content)
		tokens := int(snap.TokenCount)
		if tokens <= 0 && content != "" {
			tokens = cognition.EstimateTextTokens(content)
		}
		out = append(out, cognition.WorkbenchItem{
			Path:       snap.Path,
			Content:    content,
			TokenCount: tokens,
		})
	}
	return out
}

func MapStringFilesToProto(files map[string]string) []*pb.FileSnapshot {
	if len(files) == 0 {
		return nil
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)

	out := make([]*pb.FileSnapshot, 0, len(paths))
	for _, p := range paths {
		out = append(out, &pb.FileSnapshot{
			Path:    p,
			Content: []byte(files[p]),
		})
	}
	return out
}

func MapStringFilesFromProto(snaps []*pb.FileSnapshot) map[string]string {
	if len(snaps) == 0 {
		return nil
	}
	out := make(map[string]string, len(snaps))
	for _, snap := range snaps {
		if snap != nil && snap.Path != "" {
			out[snap.Path] = string(snap.Content)
		}
	}
	return out
}

func MapByteFilesToProto(files map[string][]byte) []*pb.FileSnapshot {
	if len(files) == 0 {
		return nil
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)

	out := make([]*pb.FileSnapshot, 0, len(paths))
	for _, p := range paths {
		out = append(out, &pb.FileSnapshot{
			Path:    p,
			Content: slices.Clone(files[p]),
		})
	}
	return out
}

func MapByteFilesFromProto(snaps []*pb.FileSnapshot) map[string][]byte {
	if len(snaps) == 0 {
		return nil
	}
	out := make(map[string][]byte, len(snaps))
	for _, snap := range snaps {
		if snap != nil && snap.Path != "" {
			out[snap.Path] = slices.Clone(snap.Content)
		}
	}
	return out
}

func MapFileMutationsToProto(muts []FileMutation) []*pb.FileMutation {
	if len(muts) == 0 {
		return nil
	}
	out := make([]*pb.FileMutation, 0, len(muts))
	for _, m := range muts {
		out = append(out, &pb.FileMutation{
			Path:    m.Path,
			Content: slices.Clone(m.Content),
			Deleted: m.Deleted,
		})
	}
	return out
}

func MapFileMutationsFromProto(pbMuts []*pb.FileMutation) []FileMutation {
	if len(pbMuts) == 0 {
		return nil
	}
	out := make([]FileMutation, 0, len(pbMuts))
	for _, m := range pbMuts {
		if m == nil {
			continue
		}
		out = append(out, FileMutation{
			Path:    m.Path,
			Content: slices.Clone(m.Content),
			Deleted: m.Deleted,
		})
	}
	return out
}

func mapTreeEntriesToProto(entries []domainwb.TreeEntry) []*pb.TreeEntry {
	if len(entries) == 0 {
		return nil
	}
	out := make([]*pb.TreeEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, &pb.TreeEntry{
			Path:      e.Path,
			Name:      e.Name,
			IsDir:     e.IsDir,
			SizeBytes: e.SizeBytes,
		})
	}
	return out
}

func mapTreeEntriesFromProto(entries []*pb.TreeEntry) []domainwb.TreeEntry {
	if len(entries) == 0 {
		return []domainwb.TreeEntry{}
	}
	out := make([]domainwb.TreeEntry, 0, len(entries))
	for _, e := range entries {
		if e == nil {
			continue
		}
		out = append(out, domainwb.TreeEntry{
			Path:      e.Path,
			Name:      e.Name,
			IsDir:     e.IsDir,
			SizeBytes: e.SizeBytes,
		})
	}
	return out
}