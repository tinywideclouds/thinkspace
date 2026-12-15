package api_test

import (
	"context"
	"errors"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/dgraph-io/badger/v4"
	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

var strictProtoUnmarshaler = protojson.UnmarshalOptions{DiscardUnknown: false}

type mockModelClient struct{}

func (m *mockModelClient) GenerateContentStream(
	_ context.Context,
	_ thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {}
}

type dummyFlow struct{}

func (f *dummyFlow) Name() string  { return "dummy" }
func (f *dummyFlow) MaxSteps() int { return 1 }
func (f *dummyFlow) Next(_ flows.FlowState) flows.FlowDirective {
	return flows.FlowDirective{Action: flows.ActionFinish}
}

type wbTestInspector struct {
	status       workbench.Status
	entriesByRef map[string][]workbench.TreeEntry
	filesByRef   map[string]map[string][]byte
}

func (i *wbTestInspector) InspectWorkbench(_ context.Context, baseBranch string) (workbench.Status, error) {
	st := i.status
	if st.BaseBranch == "" {
		st.BaseBranch = baseBranch
	}
	if st.CurrentRef == "" {
		st.CurrentRef = st.BaseBranch
	}
	return st, nil
}

func (i *wbTestInspector) ListTreeAtRef(_ context.Context, _ string, ref string) ([]workbench.TreeEntry, error) {
	return i.entriesByRef[ref], nil
}

func (i *wbTestInspector) ReadFileAtRef(_ context.Context, _ string, ref string, filePath string) ([]byte, error) {
	if m, ok := i.filesByRef[ref]; ok {
		if data, exists := m[filePath]; exists {
			return data, nil
		}
	}
	return nil, os.ErrNotExist
}

type wbTestVersioner struct {
	diffsByCand map[string]string
}

func (v *wbTestVersioner) InitWorkbench(_ context.Context, _ string) error { return nil }
func (v *wbTestVersioner) Snapshot(_ context.Context, _ string, _ string) (string, error) {
	return "snap-sha", nil
}
func (v *wbTestVersioner) SpawnCandidateSandbox(_ context.Context, _ string, _ string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (v *wbTestVersioner) PreviewCandidate(_ context.Context, _ string, _ string) error {
	return nil
}
func (v *wbTestVersioner) ReadCandidateDiff(_ context.Context, _ string, candidateID string) (string, error) {
	if d, ok := v.diffsByCand[candidateID]; ok {
		return d, nil
	}
	return "", errors.New("candidate not found")
}
func (v *wbTestVersioner) Accept(_ context.Context, _ string, _ string, _ string) error {
	return nil
}
func (v *wbTestVersioner) Reject(_ context.Context, _ string, _ string, _ string) error {
	return nil
}

type wsAsideModelClient struct {
	blockMainCh    chan struct{}
	mainStartedCh  chan struct{}
	mainOnce       sync.Once
	blockAsideCh   chan struct{}
	asideStartedCh chan struct{}
	asideOnce      sync.Once
}

func newWSAsideModelClient(unblockMainImmediately bool) *wsAsideModelClient {
	c := &wsAsideModelClient{
		blockMainCh:    make(chan struct{}),
		mainStartedCh:  make(chan struct{}),
		blockAsideCh:   make(chan struct{}),
		asideStartedCh: make(chan struct{}),
	}
	if unblockMainImmediately {
		close(c.blockMainCh)
	}
	return c
}

func (c *wsAsideModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	prompt := b.Trajectory.Catalyst.Content
	return func(yield func(llm.StreamChunk, error) bool) {
		if model.Name == "gemini-4-carbon" && strings.Contains(prompt, "WS_MAIN_DEEP:") {
			c.mainOnce.Do(func() { close(c.mainStartedCh) })
			select {
			case <-c.blockMainCh:
			case <-ctx.Done():
				yield(llm.StreamChunk{}, ctx.Err())
				return
			}
			yield(llm.StreamChunk{Text: "WS_MAIN_DEEP_REPLY"}, nil)
			return
		}
		if strings.Contains(prompt, "SLOW_ASIDE_TO_CANCEL") {
			c.asideOnce.Do(func() { close(c.asideStartedCh) })
			select {
			case <-c.blockAsideCh:
			case <-ctx.Done():
				yield(llm.StreamChunk{}, ctx.Err())
				return
			}
			yield(llm.StreamChunk{Text: "WS_SLOW_ASIDE_REPLY"}, nil)
			return
		}
		yield(llm.StreamChunk{Text: "WS_ASIDE_FAST_REPLY"}, nil)
	}
}

func waitForPendingPrompt(t *testing.T, ctx context.Context, broker *api.ChatBroker) {
	t.Helper()
	for !broker.HasPendingPrompt() {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for broker to enter gate (HasPendingPrompt)")
		case <-time.After(2 * time.Millisecond):
		}
	}
}

type wsTestOptions struct {
	spaceID          string
	chatTitle        string
	client           llm.ModelClient
	digestMgr        *session.DigestManager
	versionerFactory func(repoRoot string) workbench.Versioner
	inspectorFactory func(repoRoot string) workbench.Inspector
}

type wsTestEnv struct {
	t       *testing.T
	ctx     context.Context
	spaceID string
	chatID  string
	svcMgr  *thinkspace.ServiceManager
	turnMgr *session.Manager
	reg     *config.Registry
	httpSrv *httptest.Server
	wsURL   string
}

func newWSTestEnv(t *testing.T, opts wsTestOptions) *wsTestEnv {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	baseRoot := t.TempDir()
	spaceID := opts.spaceID
	if spaceID == "" {
		spaceID = "golang"
	}
	chatTitle := opts.chatTitle
	if chatTitle == "" {
		chatTitle = "WS Test Chat"
	}

	bOpts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(bOpts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	verFactory := opts.versionerFactory
	if verFactory == nil {
		verFactory = func(string) workbench.Versioner { return &wbTestVersioner{} }
	}
	svcMgr := thinkspace.NewServiceManager(logger, baseRoot, verFactory, graphDB)
	if opts.inspectorFactory != nil {
		svcMgr.SetInspectorFactory(opts.inspectorFactory)
	}

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	if err := svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) {
		s.ThinkState = "golang"
	}); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}

	meta, err := svcMgr.CreateChat(ctx, spaceID, chatTitle)
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}

	client := opts.client
	if client == nil {
		client = &mockModelClient{}
	}
	turnMgr := session.NewManager(logger, reg, svcMgr, client, &dummyFlow{}, opts.digestMgr)

	mux := http.NewServeMux()
	wsServer := api.NewServer(logger, reg, svcMgr, turnMgr)
	wsServer.RegisterHandlers(mux)
	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)

	return &wsTestEnv{
		t:       t,
		ctx:     ctx,
		spaceID: spaceID,
		chatID:  meta.ID,
		svcMgr:  svcMgr,
		turnMgr: turnMgr,
		reg:     reg,
		httpSrv: httpSrv,
		wsURL:   "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/ws",
	}
}

type wsClientConn struct {
	t    *testing.T
	ctx  context.Context
	conn *websocket.Conn
}

func (e *wsTestEnv) DialWS() *wsClientConn {
	e.t.Helper()
	conn, _, err := websocket.Dial(e.ctx, e.wsURL, nil)
	if err != nil {
		e.t.Fatalf("websocket.Dial failed: %v", err)
	}
	e.t.Cleanup(func() { _ = conn.Close(websocket.StatusNormalClosure, "") })

	// Consume initial availableSpaces handshake frame
	if _, _, err := conn.Read(e.ctx); err != nil {
		e.t.Fatalf("reading initial ws handshake failed: %v", err)
	}
	return &wsClientConn{t: e.t, ctx: e.ctx, conn: conn}
}

func (c *wsClientConn) Send(ev *pb.WSEvent) {
	c.t.Helper()
	b, err := protojson.Marshal(ev)
	if err != nil {
		c.t.Fatalf("protojson.Marshal failed: %v", err)
	}
	if err := c.conn.Write(c.ctx, websocket.MessageText, b); err != nil {
		c.t.Fatalf("conn.Write failed: %v", err)
	}
}

func (c *wsClientConn) ReadNext() *pb.WSEvent {
	c.t.Helper()
	_, raw, err := c.conn.Read(c.ctx)
	if err != nil {
		c.t.Fatalf("conn.Read failed: %v", err)
	}
	var ev pb.WSEvent
	if uErr := strictProtoUnmarshaler.Unmarshal(raw, &ev); uErr != nil {
		c.t.Fatalf("strict protojson decode failed: %v\nraw: %s", uErr, string(raw))
	}
	return &ev
}
