package thinkstate

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime/rpc"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	domainthinkstate "github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const OptionKeyMapbookTier = "mapbook_tier"

var (
	_ domainthinkstate.ThinkState           = (*Client)(nil)
	_ domainthinkstate.ModelPatcherProvider = (*Client)(nil)
	_ domainthinkstate.CandidateProjector   = (*Client)(nil)
	_ domainthinkstate.Challenger           = (*Client)(nil)
	_ domainthinkstate.TieredMapbook        = (*remoteMapbook)(nil)
)

var commonProjectMarkers = []string{
	"go.mod",
	"go.work",
	"nx.json",
	"angular.json",
	"package.json",
	"tsconfig.base.json",
	"tsconfig.json",
	"pyproject.toml",
}

func isIgnoredSnapshotPath(rawPath string) bool {
	clean := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rawPath)), "./")
	if clean == "" || clean == "." {
		return true
	}
	for _, seg := range strings.Split(clean, "/") {
		switch seg {
		case "", ".git", ".nx", ".angular", "chats", "node_modules", "dist", "coverage", "vendor":
			return true
		}
		if strings.HasPrefix(seg, ".") && seg != ".browserslistrc" {
			return true
		}
	}
	return false
}

// ContainerDialer resolves and connects to the shared-volume containerized instance of a ThinkState plugin.
type ContainerDialer func(ctx context.Context) (grpc.ClientConnInterface, error)

func ProbeCapabilities(ctx context.Context, dialer rpc.Dialer, endpoint string, thinkStateHint string) (Capabilities, error) {
	if dialer == nil {
		return Capabilities{}, fmt.Errorf("plugin gRPC dialer is nil")
	}
	cc, err := dialer(endpoint)
	if err != nil {
		return Capabilities{}, err
	}
	cli := pb.NewThinkStatePluginServiceClient(cc)
	resp, err := cli.GetCapabilities(ctx, &pb.GetCapabilitiesRequest{
		ThinkState: strings.TrimSpace(thinkStateHint),
	})
	if err != nil {
		return Capabilities{}, rpc.UnwrapRPCError(err)
	}
	return MapCapabilitiesFromProto(resp.GetCapabilities()), nil
}

// ProbePluginRequirements checks ThinkState toolchain requirements against a containerized
// ThinkState plugin endpoint via the CheckRequirements RPC.
func ProbePluginRequirements(
	ctx context.Context,
	dialer rpc.Dialer,
	pluginEndpoint string,
	containerSpaceID string,
	thinkStateID string,
	reqs []domainthinkstate.ToolchainRequirement,
	perCheckTimeout time.Duration,
) ([]domainthinkstate.RequirementCheckResult, bool, error) {
	if len(reqs) == 0 {
		return nil, true, nil
	}
	if dialer == nil {
		return nil, false, fmt.Errorf("plugin gRPC dialer is nil")
	}
	trimmedPlugin := strings.TrimSpace(pluginEndpoint)
	if trimmedPlugin == "" {
		return nil, false, nil
	}
	if perCheckTimeout <= 0 {
		perCheckTimeout = domainthinkstate.DefaultRequirementProbeTimeout
	}

	cc, err := dialer(trimmedPlugin)
	if err != nil {
		return nil, false, err
	}
	cli := pb.NewThinkStatePluginServiceClient(cc)
	resp, rpcErr := cli.CheckRequirements(ctx, &pb.CheckRequirementsRequest{
		SpaceId:        strings.TrimSpace(containerSpaceID),
		ThinkState:     strings.TrimSpace(thinkStateID),
		Requirements:   MapRequirementsToProto(reqs),
		TimeoutSeconds: int32(clampTimeoutSeconds(int(perCheckTimeout.Seconds()))),
	})
	if rpcErr == nil {
		return MapRequirementResultsFromProto(resp.GetResults()), true, nil
	}
	if status.Code(rpcErr) == codes.Unimplemented {
		return nil, false, nil
	}
	return nil, false, rpc.UnwrapRPCError(rpcErr)
}

func NewRegistryFactory(dialer rpc.Dialer) func(cfg domainthinkstate.Config) domainthinkstate.ThinkState {
	if dialer == nil {
		pool := rpc.NewConnectionPool()
		dialer = pool.Dial
	}
	return func(cfg domainthinkstate.Config) domainthinkstate.ThinkState {
		return NewClientWithDialer(cfg, dialer)
	}
}

type Client struct {
	config          domainthinkstate.Config
	dialer          rpc.Dialer
	containerDialer ContainerDialer

	mu              sync.Mutex
	client          pb.ThinkStatePluginServiceClient
	caps            *Capabilities
	containerClient pb.ThinkStatePluginServiceClient
	containerCaps   *Capabilities
}

func NewClient(cfg domainthinkstate.Config, cc grpc.ClientConnInterface) *Client {
	c := &Client{
		config: cfg,
	}
	if cc != nil {
		c.client = pb.NewThinkStatePluginServiceClient(cc)
	}
	return c
}

func NewClientWithDialer(cfg domainthinkstate.Config, dialer rpc.Dialer) *Client {
	return &Client{
		config: cfg,
		dialer: dialer,
	}
}

// NewClientWithEndpoints creates a dual-mode Client that uses localDialer for stateless host
// operations and containerDialer whenever the target workspace/sandbox lives on a containerized
// shared volume, falling back cleanly if the primary endpoint is stateless.
func NewClientWithEndpoints(
	cfg domainthinkstate.Config,
	localDialer rpc.Dialer,
	containerDialer ContainerDialer,
) *Client {
	return &Client{
		config:          cfg,
		dialer:          localDialer,
		containerDialer: containerDialer,
	}
}

func (c *Client) Config() domainthinkstate.Config {
	return c.config
}

func (c *Client) primaryRPCClient(ctx context.Context) (pb.ThinkStatePluginServiceClient, error) {
	c.mu.Lock()
	if c.client != nil {
		cli := c.client
		c.mu.Unlock()
		return cli, nil
	}
	dialer := c.dialer
	contDialer := c.containerDialer
	ep := strings.TrimSpace(c.config.Plugin.Endpoint)
	c.mu.Unlock()

	if dialer != nil && ep != "" {
		cc, err := dialer(ep)
		if err != nil {
			return nil, err
		}
		cli := pb.NewThinkStatePluginServiceClient(cc)
		c.mu.Lock()
		if c.client == nil {
			c.client = cli
		}
		res := c.client
		c.mu.Unlock()
		return res, nil
	}

	if contDialer != nil {
		return c.containerRPCClient(ctx)
	}

	if dialer != nil {
		cc, err := dialer(ep)
		if err != nil {
			return nil, err
		}
		cli := pb.NewThinkStatePluginServiceClient(cc)
		c.mu.Lock()
		if c.client == nil {
			c.client = cli
		}
		res := c.client
		c.mu.Unlock()
		return res, nil
	}

	return nil, fmt.Errorf("thinkstate plugin %q has no gRPC client or dialer configured", c.config.Name)
}

func (c *Client) containerRPCClient(ctx context.Context) (pb.ThinkStatePluginServiceClient, error) {
	c.mu.Lock()
	if c.containerClient != nil {
		cli := c.containerClient
		c.mu.Unlock()
		return cli, nil
	}
	contDialer := c.containerDialer
	c.mu.Unlock()

	if contDialer == nil {
		return c.primaryRPCClient(ctx)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cc, err := contDialer(ctx)
	if err != nil {
		return nil, err
	}
	cli := pb.NewThinkStatePluginServiceClient(cc)
	c.mu.Lock()
	if c.containerClient == nil {
		c.containerClient = cli
	}
	res := c.containerClient
	c.mu.Unlock()
	return res, nil
}

func (c *Client) probeClientCapabilities(
	ctx context.Context,
	cli pb.ThinkStatePluginServiceClient,
	isContainer bool,
) (Capabilities, error) {
	c.mu.Lock()
	if isContainer && c.containerCaps != nil {
		cached := *c.containerCaps
		c.mu.Unlock()
		return cached, nil
	}
	if !isContainer && c.caps != nil {
		cached := *c.caps
		c.mu.Unlock()
		return cached, nil
	}
	c.mu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := cli.GetCapabilities(ctx, &pb.GetCapabilitiesRequest{
		ThinkState: c.config.Name,
		Options:    OptionsToStringMap(c.config.Options),
	})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return Capabilities{Name: c.config.Name}, nil
		}
		return Capabilities{}, rpc.UnwrapRPCError(err)
	}

	mapped := MapCapabilitiesFromProto(resp.GetCapabilities())
	c.mu.Lock()
	if isContainer {
		c.containerCaps = &mapped
	} else {
		c.caps = &mapped
	}
	c.mu.Unlock()
	return mapped, nil
}

func (c *Client) selectTargetClient(
	ctx context.Context,
	target any,
) (pb.ThinkStatePluginServiceClient, bool, error) {
	spaceID, sandboxID := extractSandboxHandle(target)
	if spaceID == "" {
		spaceID = extractSpaceID(target)
	}
	isContainerTarget := spaceID != "" || sandboxID != ""

	if isContainerTarget && c.containerDialer != nil {
		if primaryCli, pErr := c.primaryRPCClient(ctx); pErr == nil && primaryCli != nil {
			if pCaps, cErr := c.probeClientCapabilities(ctx, primaryCli, false); cErr == nil && pCaps.SharedVolumeMounted {
				return primaryCli, true, nil
			}
		}
		contCli, err := c.containerRPCClient(ctx)
		if err != nil {
			return nil, false, err
		}
		contCaps, capErr := c.probeClientCapabilities(ctx, contCli, true)
		return contCli, capErr == nil && contCaps.SharedVolumeMounted, nil
	}

	cli, err := c.primaryRPCClient(ctx)
	if err != nil {
		return nil, false, err
	}
	caps, capErr := c.probeClientCapabilities(ctx, cli, false)
	return cli, capErr == nil && caps.SharedVolumeMounted, nil
}

func (c *Client) Capabilities(ctx context.Context) (Capabilities, error) {
	cli, err := c.primaryRPCClient(ctx)
	if err != nil {
		return Capabilities{}, err
	}
	return c.probeClientCapabilities(ctx, cli, false)
}

func (c *Client) CheckRequirements(
	ctx context.Context,
	target any,
	reqs []domainthinkstate.ToolchainRequirement,
) ([]domainthinkstate.RequirementCheckResult, bool, error) {
	if len(reqs) == 0 {
		reqs = c.config.Toolchain.Requirements
	}
	if len(reqs) == 0 {
		return nil, true, nil
	}
	cli, _, err := c.selectTargetClient(ctx, target)
	if err != nil {
		return nil, false, err
	}
	resp, rpcErr := cli.CheckRequirements(ctx, &pb.CheckRequirementsRequest{
		SpaceId:        extractSpaceID(target),
		ThinkState:     c.config.Name,
		Requirements:   MapRequirementsToProto(reqs),
		TimeoutSeconds: int32(clampTimeoutSeconds(int(domainthinkstate.DefaultRequirementProbeTimeout.Seconds()))),
	})
	if rpcErr != nil {
		if status.Code(rpcErr) == codes.Unimplemented {
			return nil, false, nil
		}
		return nil, false, rpc.UnwrapRPCError(rpcErr)
	}
	return MapRequirementResultsFromProto(resp.GetResults()), true, nil
}

func (c *Client) defaultPatchFormat() string {
	c.mu.Lock()
	if c.caps != nil && strings.TrimSpace(c.caps.DefaultPatchFormat) != "" {
		df := strings.TrimSpace(c.caps.DefaultPatchFormat)
		c.mu.Unlock()
		return df
	}
	if c.containerCaps != nil && strings.TrimSpace(c.containerCaps.DefaultPatchFormat) != "" {
		df := strings.TrimSpace(c.containerCaps.DefaultPatchFormat)
		c.mu.Unlock()
		return df
	}
	c.mu.Unlock()

	if caps, err := c.Capabilities(context.Background()); err == nil && strings.TrimSpace(caps.DefaultPatchFormat) != "" {
		return strings.TrimSpace(caps.DefaultPatchFormat)
	}
	return domainthinkstate.PatchFormatSearchReplace
}

type spaceIDProvider interface {
	SpaceID() string
}

type sandboxHandleProvider interface {
	SpaceID() string
	SandboxID() string
}

func extractSpaceID(v any) string {
	if p, ok := v.(spaceIDProvider); ok {
		return p.SpaceID()
	}
	return ""
}

func extractSandboxHandle(v any) (spaceID string, sandboxID string) {
	if p, ok := v.(sandboxHandleProvider); ok {
		return p.SpaceID(), p.SandboxID()
	}
	return "", ""
}

func filterVisibleTreeEntries(entries []domainwb.TreeEntry) []domainwb.TreeEntry {
	out := make([]domainwb.TreeEntry, 0, len(entries))
	for _, entry := range entries {
		if isIgnoredSnapshotPath(entry.Path) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func snapshotSmallWorkspaceFiles(ctx context.Context, ws domainwb.WorkspaceFS) []*pb.FileSnapshot {
	if ws == nil {
		return nil
	}
	entries, err := ws.ListTree(ctx)
	if err != nil {
		return nil
	}
	const maxInlineBytes = 256 * 1024
	const maxTotalInlineBytes = 8 * 1024 * 1024
	totalBytes := 0
	var snaps []*pb.FileSnapshot
	for _, entry := range entries {
		if entry.IsDir || entry.SizeBytes > maxInlineBytes || isIgnoredSnapshotPath(entry.Path) {
			continue
		}
		if raw, readErr := ws.ReadFile(ctx, entry.Path); readErr == nil && !domainwb.IsBinaryPayload(raw) {
			if totalBytes+len(raw) > maxTotalInlineBytes {
				break
			}
			totalBytes += len(raw)
			snaps = append(snaps, &pb.FileSnapshot{
				Path:    entry.Path,
				Content: raw,
			})
		}
	}
	return snaps
}

func snapshotMarkerFilesFromTree(
	ctx context.Context,
	ws domainwb.WorkspaceFS,
	entries []domainwb.TreeEntry,
) []*pb.FileSnapshot {
	if ws == nil || len(entries) == 0 {
		return nil
	}
	markerSet := make(map[string]bool, len(commonProjectMarkers)+1)
	for _, m := range commonProjectMarkers {
		markerSet[m] = true
	}
	markerSet["project.json"] = true

	const maxMarkerBytes = 256 * 1024
	var snaps []*pb.FileSnapshot
	for _, entry := range entries {
		if entry.IsDir || entry.SizeBytes > maxMarkerBytes || isIgnoredSnapshotPath(entry.Path) {
			continue
		}
		base := entry.Name
		if base == "" {
			base = filepath.Base(entry.Path)
		}
		if !markerSet[base] {
			continue
		}
		if raw, err := ws.ReadFile(ctx, entry.Path); err == nil && !domainwb.IsBinaryPayload(raw) {
			snaps = append(snaps, &pb.FileSnapshot{
				Path:    entry.Path,
				Content: raw,
			})
		}
	}
	return snaps
}

func (c *Client) Initialize(ctx context.Context, workspace domainwb.WorkspaceFS) error {
	if workspace == nil {
		return fmt.Errorf("workspace filesystem is nil")
	}

	cli, sharesVol, err := c.selectTargetClient(ctx, workspace)
	if err != nil {
		return domainthinkstate.ScaffoldDirectories(ctx, workspace, c.config.ScaffoldDirectories)
	}

	var spaceID string
	var existingTree []*pb.TreeEntry
	if sharesVol {
		spaceID = extractSpaceID(workspace)
	}
	if spaceID == "" {
		if entries, listErr := workspace.ListTree(ctx); listErr == nil {
			existingTree = mapTreeEntriesToProto(filterVisibleTreeEntries(entries))
		}
	}

	resp, rpcErr := cli.Initialize(ctx, &pb.InitializeRequest{
		SpaceId:             spaceID,
		ThinkState:          c.config.Name,
		ScaffoldDirectories: c.config.ScaffoldDirectories,
		ExistingTree:        existingTree,
		Options:             OptionsToStringMap(c.config.Options),
	})
	if rpcErr != nil {
		if status.Code(rpcErr) == codes.Unimplemented {
			return domainthinkstate.ScaffoldDirectories(ctx, workspace, c.config.ScaffoldDirectories)
		}
		return rpc.UnwrapRPCError(rpcErr)
	}

	for _, dir := range resp.GetDirectoriesToCreate() {
		if mkErr := workspace.MkdirAll(ctx, dir); mkErr != nil {
			return mkErr
		}
	}
	for _, mut := range MapFileMutationsFromProto(resp.GetFilesToWrite()) {
		if mut.Deleted {
			if rmErr := workspace.RemoveFile(ctx, mut.Path); rmErr != nil {
				return rmErr
			}
		} else {
			if wrErr := workspace.WriteFile(ctx, mut.Path, mut.Content); wrErr != nil {
				return wrErr
			}
		}
	}
	return nil
}

func (c *Client) Mapbook() domainthinkstate.Mapbook {
	return &remoteMapbook{parent: c}
}

type remoteMapbook struct {
	parent *Client
}

func (m *remoteMapbook) GenerateLayers(
	ctx context.Context,
	workspace domainwb.WorkspaceFS,
) (map[domainthinkstate.MapbookLayer]string, error) {
	return m.GenerateLayersForTier(ctx, workspace, domainthinkstate.MapbookTierFull)
}

func (m *remoteMapbook) GenerateLayersForTier(
	ctx context.Context,
	workspace domainwb.WorkspaceFS,
	tier domainthinkstate.MapbookTier,
) (map[domainthinkstate.MapbookLayer]string, error) {
	normTier := domainthinkstate.NormalizeMapbookTier(tier)
	if normTier == domainthinkstate.MapbookTierNone {
		return nil, nil
	}
	if normTier == domainthinkstate.MapbookTierUnspecified {
		normTier = domainthinkstate.MapbookTierFull
	}

	cli, sharesVol, err := m.parent.selectTargetClient(ctx, workspace)
	if err != nil {
		return domainthinkstate.GenerateMapbookLayers(ctx, &generic.Mapbook{}, workspace, normTier)
	}

	var spaceID string
	if sharesVol {
		spaceID = extractSpaceID(workspace)
	}
	var pbTree []*pb.TreeEntry
	var pbFiles []*pb.FileSnapshot
	if spaceID == "" && workspace != nil {
		var visibleEntries []domainwb.TreeEntry
		if entries, listErr := workspace.ListTree(ctx); listErr == nil {
			visibleEntries = filterVisibleTreeEntries(entries)
			pbTree = mapTreeEntriesToProto(visibleEntries)
		}
		if normTier == domainthinkstate.MapbookTierCompact {
			pbFiles = snapshotMarkerFilesFromTree(ctx, workspace, visibleEntries)
		} else {
			pbFiles = snapshotSmallWorkspaceFiles(ctx, workspace)
		}
	}

	optsMap := OptionsToStringMap(m.parent.config.Options)
	if optsMap == nil {
		optsMap = make(map[string]string, 1)
	}
	optsMap[OptionKeyMapbookTier] = string(normTier)

	resp, rpcErr := cli.GenerateMapbook(ctx, &pb.GenerateMapbookRequest{
		SpaceId:    spaceID,
		ThinkState: m.parent.config.Name,
		Tree:       pbTree,
		Files:      pbFiles,
		Options:    optsMap,
	})
	if rpcErr != nil {
		if status.Code(rpcErr) == codes.Unimplemented {
			return domainthinkstate.GenerateMapbookLayers(ctx, &generic.Mapbook{}, workspace, normTier)
		}
		return nil, rpc.UnwrapRPCError(rpcErr)
	}
	return MapMapbookLayersFromProto(resp.GetLayers()), nil
}

func (c *Client) EnrichBundle(
	ctx context.Context,
	bundle *cognition.ThinkBundle,
	focus thinkgraph.AttentionFocus,
	workspace domainwb.WorkspaceFS,
) error {
	if bundle == nil || workspace == nil {
		return nil
	}
	cli, sharesVol, err := c.selectTargetClient(ctx, workspace)
	if err != nil {
		return nil
	}

	var spaceID string
	if sharesVol {
		spaceID = extractSpaceID(workspace)
	}
	var pbTree []*pb.TreeEntry
	existingSnaps := MapWorkbenchItemsToProto(bundle.Workbench)
	if spaceID == "" {
		if entries, listErr := workspace.ListTree(ctx); listErr == nil {
			pbTree = mapTreeEntriesToProto(filterVisibleTreeEntries(entries))
		}
	}

	resp, rpcErr := cli.EnrichBundle(ctx, &pb.EnrichBundleRequest{
		SpaceId:           spaceID,
		ThinkState:        c.config.Name,
		PrimaryFocus:      focus.PrimaryFocus,
		RelatedContext:    focus.RelatedContext,
		DormantLenses:     focus.DormantLenses,
		Tree:              pbTree,
		ExistingWorkbench: existingSnaps,
		Options:           OptionsToStringMap(c.config.Options),
	})
	if rpcErr != nil {
		if status.Code(rpcErr) == codes.Unimplemented {
			return nil
		}
		return rpc.UnwrapRPCError(rpcErr)
	}

	loaded := make(map[string]bool, len(bundle.Workbench))
	for _, item := range bundle.Workbench {
		loaded[item.Path] = true
	}

	for _, reqPath := range resp.GetRequestedPaths() {
		clean, sanErr := domainwb.SanitizeRelativePath(reqPath)
		if sanErr != nil || loaded[clean] {
			continue
		}
		if raw, readErr := workspace.ReadFile(ctx, clean); readErr == nil && !domainwb.IsBinaryPayload(raw) {
			text := string(raw)
			bundle.Workbench = append(bundle.Workbench, cognition.WorkbenchItem{
				Path:       clean,
				Content:    text,
				TokenCount: cognition.EstimateTextTokens(text),
			})
			loaded[clean] = true
		}
	}

	for _, added := range MapWorkbenchItemsFromProto(resp.GetAddedWorkbench()) {
		if added.Path != "" && !loaded[added.Path] {
			bundle.Workbench = append(bundle.Workbench, added)
			loaded[added.Path] = true
		}
	}

	return nil
}

func (c *Client) DecodeDocument(ctx context.Context, slashPath string, raw []byte) (string, bool, error) {
	cli, err := c.primaryRPCClient(ctx)
	if err != nil {
		return "", false, nil
	}
	resp, rpcErr := cli.DecodeDocument(ctx, &pb.DecodeDocumentRequest{
		ThinkState: c.config.Name,
		Path:       slashPath,
		RawContent: raw,
		Options:    OptionsToStringMap(c.config.Options),
	})
	if rpcErr != nil {
		if status.Code(rpcErr) == codes.Unimplemented {
			return "", false, nil
		}
		return "", false, rpc.UnwrapRPCError(rpcErr)
	}
	return resp.GetVirtualText(), resp.GetTransformed(), nil
}

func (c *Client) Patcher() domainwb.Patcher {
	return c.PatcherForModel(c.config.Roles.Worker.Model)
}

func (c *Client) PatcherForModel(workerModel string) domainwb.Patcher {
	format, instructions := c.config.Roles.Worker.PatcherSpecForModel(workerModel, c.defaultPatchFormat())
	return &remotePatcher{
		parent:       c,
		workerModel:  workerModel,
		patchFormat:  format,
		instructions: instructions,
	}
}

type remotePatcher struct {
	parent        *Client
	workerModel   string
	patchFormat   string
	instructions  string
	challengeMode bool
	lockedPaths   []string
}

func (p *remotePatcher) SystemInstructions() string {
	if p.instructions != "" {
		return p.instructions
	}
	if caps, err := p.parent.Capabilities(context.Background()); err == nil && caps.DefaultPatcherInstructions != "" {
		return caps.DefaultPatcherInstructions
	}
	return ""
}

func extractReferencedPathsFromLLMOutput(llmOutput string) []string {
	seen := make(map[string]bool)
	var paths []string
	add := func(raw string) {
		trimmed := strings.Trim(strings.TrimSpace(raw), "`")
		if clean, err := domainwb.SanitizeRelativePath(trimmed); err == nil && !seen[clean] {
			seen[clean] = true
			paths = append(paths, clean)
		}
	}

	cleaned := llmOutput
	if healed, mod := llm.DefaultJSONHealer().Heal(llmOutput); mod {
		cleaned = healed
	}
	var env struct {
		Patches []struct {
			File string `json:"file"`
		} `json:"patches"`
	}
	if json.Unmarshal([]byte(cleaned), &env) == nil {
		for _, entry := range env.Patches {
			add(entry.File)
		}
	}

	for _, line := range strings.Split(llmOutput, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "### ") {
			add(strings.TrimSpace(strings.TrimPrefix(trimmed, "### ")))
		}
	}
	return paths
}

func (p *remotePatcher) Apply(ctx context.Context, fs domainwb.FileWorkspace, llmOutput string) error {
	cli, sharesVol, err := p.parent.selectTargetClient(ctx, fs)
	if err != nil {
		return generic.NewSearchReplacePatcher(p.instructions).Apply(ctx, fs, llmOutput)
	}

	var spaceID, sandboxID string
	if sharesVol {
		spaceID, sandboxID = extractSandboxHandle(fs)
	}

	var baseFiles []*pb.FileSnapshot
	seenBase := make(map[string]bool)
	addBaseFile := func(rel string, raw []byte) {
		if !seenBase[rel] {
			seenBase[rel] = true
			baseFiles = append(baseFiles, &pb.FileSnapshot{Path: rel, Content: raw})
		}
	}

	if sandboxID == "" && fs != nil {
		for _, refPath := range extractReferencedPathsFromLLMOutput(llmOutput) {
			if raw, readErr := fs.ReadFile(ctx, refPath); readErr == nil {
				addBaseFile(refPath, raw)
			}
		}
		if lister, ok := fs.(domainwb.TreeLister); ok {
			if mods, mErr := domainthinkstate.DiscoverMarkerRoots(ctx, lister, commonProjectMarkers...); mErr == nil {
				for _, root := range mods {
					for _, marker := range commonProjectMarkers {
						rel := marker
						if root != "." {
							rel = root + "/" + marker
						}
						if raw, rErr := fs.ReadFile(ctx, rel); rErr == nil {
							addBaseFile(rel, raw)
						}
					}
				}
			}
		}
	}

	resp, rpcErr := cli.ApplyPatch(ctx, &pb.ApplyPatchRequest{
		SpaceId:              spaceID,
		SandboxId:            sandboxID,
		ThinkState:           p.parent.config.Name,
		WorkerModel:          p.workerModel,
		PatchFormat:          p.patchFormat,
		LlmOutput:            llmOutput,
		BaseFiles:            baseFiles,
		ChallengeMode:        p.challengeMode,
		LockedChallengePaths: p.lockedPaths,
		Options:              OptionsToStringMap(p.parent.config.Options),
	})
	if rpcErr != nil {
		if status.Code(rpcErr) == codes.Unimplemented {
			return generic.NewSearchReplacePatcher(p.instructions).Apply(ctx, fs, llmOutput)
		}
		return rpc.UnwrapRPCError(rpcErr)
	}

	for _, mut := range MapFileMutationsFromProto(resp.GetMutations()) {
		if mut.Deleted {
			if rmErr := fs.RemoveFile(ctx, mut.Path); rmErr != nil {
				return rmErr
			}
		} else {
			if wrErr := fs.WriteFile(ctx, mut.Path, mut.Content); wrErr != nil {
				return wrErr
			}
		}
	}
	return nil
}

func (c *Client) Verifier() domainthinkstate.Verifier {
	return &remoteVerifier{parent: c, challengeMode: false}
}

type remoteVerifier struct {
	parent        *Client
	challengeMode bool
}

func (v *remoteVerifier) fallbackVerifier() domainthinkstate.Verifier {
	if v.challengeMode {
		verifyCmds := v.parent.config.Challenge.Verify
		if len(verifyCmds) == 0 {
			return generic.NewNoOpVerifier()
		}
		return generic.NewCIVerifier(domainthinkstate.ToolchainConfig{
			MarkerFiles: v.parent.config.Toolchain.MarkerFiles,
			Verify:      verifyCmds,
		}, v.parent.config.Challenge.Timeout())
	}
	if len(v.parent.config.Toolchain.Verify) == 0 && len(v.parent.config.Toolchain.PreVerify) == 0 {
		return generic.NewNoOpVerifier()
	}
	return generic.NewCIVerifier(v.parent.config.Toolchain, v.parent.config.VerifyTimeout())
}

func (v *remoteVerifier) Verify(ctx context.Context, runner domainwb.CommandRunner) error {
	level := domainthinkstate.EffectiveVerifyLevel(ctx)
	if level == domainthinkstate.VerifyLevelNone {
		return nil
	}

	spaceID, sandboxID := extractSandboxHandle(runner)
	if spaceID == "" {
		spaceID = extractSpaceID(runner)
	}
	if spaceID == "" && sandboxID == "" {
		return v.fallbackVerifier().Verify(ctx, runner)
	}

	cli, sharesVol, err := v.parent.selectTargetClient(ctx, runner)
	if err != nil || !sharesVol {
		return v.fallbackVerifier().Verify(ctx, runner)
	}

	preCmds, _ := domainthinkstate.FilterVerifyCommands(v.parent.config.Toolchain.PreVerify, level)
	verifySource := v.parent.config.Toolchain.Verify
	timeoutSec := clampTimeoutSeconds(int(v.parent.config.VerifyTimeout().Seconds()))
	if v.challengeMode {
		if len(v.parent.config.Challenge.Verify) > 0 {
			verifySource = v.parent.config.Challenge.Verify
		}
		timeoutSec = clampTimeoutSeconds(int(v.parent.config.Challenge.Timeout().Seconds()))
	}
	verifyCmds, _ := domainthinkstate.FilterVerifyCommands(verifySource, level)

	if len(preCmds) == 0 && len(verifyCmds) == 0 {
		return nil
	}

	resp, rpcErr := cli.Verify(ctx, &pb.VerifyRequest{
		SpaceId:        spaceID,
		SandboxId:      sandboxID,
		ThinkState:     v.parent.config.Name,
		MarkerFiles:    v.parent.config.Toolchain.MarkerFiles,
		PreVerify:      preCmds,
		Verify:         verifyCmds,
		TimeoutSeconds: int32(timeoutSec),
		ChallengeMode:  v.challengeMode,
		Options:        OptionsToStringMap(v.parent.config.Options),
	})
	if rpcErr != nil {
		if status.Code(rpcErr) == codes.Unimplemented || status.Code(rpcErr) == codes.FailedPrecondition {
			return v.fallbackVerifier().Verify(ctx, runner)
		}
		return rpc.UnwrapRPCError(rpcErr)
	}
	if !resp.GetPassed() {
		return fmt.Errorf("%s", strings.TrimSpace(resp.GetTrace()))
	}
	return nil
}

func clampTimeoutSeconds(sec int) int {
	if sec <= 0 {
		return 15
	}
	return sec
}

func (c *Client) ProjectCandidate(ctx context.Context, candidate domainthinkstate.CandidateSnapshot) (string, error) {
	cli, err := c.primaryRPCClient(ctx)
	if err != nil {
		return "", err
	}
	resp, rpcErr := cli.ProjectCandidate(ctx, &pb.ProjectCandidateRequest{
		ThinkState: c.config.Name,
		Files:      MapStringFilesToProto(candidate.Files),
		RawPayload: candidate.RawPayload,
		Diff:       candidate.Diff,
		Options:    OptionsToStringMap(c.config.Options),
	})
	if rpcErr != nil {
		if status.Code(rpcErr) == codes.Unimplemented {
			return "", nil
		}
		return "", rpc.UnwrapRPCError(rpcErr)
	}
	return resp.GetProjection(), nil
}

func (c *Client) challengeSuffix(ctx context.Context) string {
	if s := strings.TrimSpace(c.config.Plugin.ChallengeFileSuffix); s != "" {
		return s
	}
	if caps, err := c.Capabilities(ctx); err == nil && strings.TrimSpace(caps.ChallengeFileSuffix) != "" {
		return strings.TrimSpace(caps.ChallengeFileSuffix)
	}
	return "_adversarial_test.go"
}

func (c *Client) IsChallengeFile(slashPath string) bool {
	clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(slashPath)))
	return strings.HasSuffix(clean, c.challengeSuffix(context.Background()))
}

func (c *Client) ExtractPublicSurface(
	ctx context.Context,
	reader domainwb.FileReader,
	targetPaths []string,
) (string, error) {
	if reader == nil {
		return "", fmt.Errorf("workbench reader is nil")
	}
	cli, _, err := c.selectTargetClient(ctx, reader)
	if err != nil {
		return "", err
	}

	files := make(map[string][]byte, len(targetPaths)+2)
	for _, p := range targetPaths {
		if clean, sanErr := domainwb.SanitizeRelativePath(p); sanErr == nil {
			if raw, rErr := reader.ReadFile(ctx, clean); rErr == nil {
				files[clean] = raw
			}
		}
	}
	for _, modCandidate := range commonProjectMarkers {
		if _, already := files[modCandidate]; !already {
			if raw, rErr := reader.ReadFile(ctx, modCandidate); rErr == nil {
				files[modCandidate] = raw
				targetPaths = append(targetPaths, modCandidate)
			}
		}
	}
	if _, already := files["src/go.mod"]; !already {
		if raw, rErr := reader.ReadFile(ctx, "src/go.mod"); rErr == nil {
			files["src/go.mod"] = raw
			targetPaths = append(targetPaths, "src/go.mod")
		}
	}

	resp, rpcErr := cli.ExtractPublicSurface(ctx, &pb.ExtractPublicSurfaceRequest{
		ThinkState:  c.config.Name,
		TargetPaths: targetPaths,
		Files:       MapByteFilesToProto(files),
		Options:     OptionsToStringMap(c.config.Options),
	})
	if rpcErr != nil {
		if status.Code(rpcErr) == codes.Unimplemented {
			return "", nil
		}
		return "", rpc.UnwrapRPCError(rpcErr)
	}
	return resp.GetPublicSurface(), nil
}

func (c *Client) ChallengePatcher(challengerModel string) domainwb.Patcher {
	format, instructions := c.config.Roles.Worker.PatcherSpecForModel(challengerModel, c.defaultPatchFormat())
	return &remotePatcher{
		parent:        c,
		workerModel:   challengerModel,
		patchFormat:   format,
		instructions:  instructions,
		challengeMode: true,
	}
}

func (c *Client) LockedRepairPatcher(workerModel string, lockedChallengePaths []string) domainwb.Patcher {
	format, instructions := c.config.Roles.Worker.PatcherSpecForModel(workerModel, c.defaultPatchFormat())
	return &remotePatcher{
		parent:       c,
		workerModel:  workerModel,
		patchFormat:  format,
		instructions: instructions,
		lockedPaths:  append([]string(nil), lockedChallengePaths...),
	}
}

func (c *Client) ChallengeVerifier() domainthinkstate.Verifier {
	return &remoteVerifier{parent: c, challengeMode: true}
}