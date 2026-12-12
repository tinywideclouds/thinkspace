package api_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/dgraph-io/badger/v4"
	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestServer_UnrejoinedAsideAndMainForkPersistAcrossLoadHistoryAndShowBothDirections(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	baseRoot := t.TempDir()
	spaceID := "golang"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcMgr := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner {
		return &wbTestVersioner{}
	}, graphDB)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	_ = svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })
	meta, err := svcMgr.CreateChat(ctx, spaceID, "Fork Topology Chat")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	chatID := meta.ID

	client := &wsAsideModelClient{
		blockMainCh:    make(chan struct{}),
		mainStartedCh:  make(chan struct{}),
		blockAsideCh:   make(chan struct{}),
		asideStartedCh: make(chan struct{}),
	}
	close(client.blockMainCh)

	turnMgr := session.NewManager(logger, reg, svcMgr, client, &dummyFlow{}, nil)
	mux := http.NewServeMux()
	wsServer := api.NewServer(logger, reg, svcMgr, turnMgr)
	wsServer.RegisterHandlers(mux)
	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)

	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	_, _, _ = conn.Read(ctx) // handshake

	send := func(ev *pb.WSEvent) {
		t.Helper()
		b, _ := protojson.Marshal(ev)
		if wErr := conn.Write(ctx, websocket.MessageText, b); wErr != nil {
			t.Fatalf("conn.Write failed: %v", wErr)
		}
	}
	read := func() *pb.WSEvent {
		t.Helper()
		_, raw, rErr := conn.Read(ctx)
		if rErr != nil {
			t.Fatalf("conn.Read failed: %v", rErr)
		}
		var ev pb.WSEvent
		if uErr := strictProtoUnmarshaler.Unmarshal(raw, &ev); uErr != nil {
			t.Fatalf("strict unmarshal failed: %v\nraw: %s", uErr, string(raw))
		}
		return &ev
	}

	// 1. Seed a completed Turn 1 on main
	send(&pb.WSEvent{
		Payload: &pb.WSEvent_SubmitPrompt{
			SubmitPrompt: &pb.SubmitPrompt{SpaceId: spaceID, ChatId: chatID, Text: "Turn 1 on main"},
		},
	})
	var turn1ReplyID string
	for turn1ReplyID == "" {
		ev := read()
		if sge := ev.GetStreamedGraphEvent(); sge != nil && sge.ProjectionId == "main" {
			if sge.GetEvent().GetMessage().GetType() == pb.MessageType_MODEL && sge.GetEvent().GetMessage().GetText() != "" {
				turn1ReplyID = sge.GetEvent().GetId()
			}
		}
	}

	// 2. Start an UNREJOINED aside at Turn 1
	send(&pb.WSEvent{
		Payload: &pb.WSEvent_StartAside{
			StartAside: &pb.StartAside{SpaceId: spaceID, ChatId: chatID, InitialPrompt: "Unrejoined side tangent"},
		},
	})
	var asideBranch string
	var gotAsideReply bool
	for asideBranch == "" || !gotAsideReply {
		ev := read()
		if st := ev.GetAsideStarted(); st != nil {
			asideBranch = st.AsideBranch
		}
		if sge := ev.GetStreamedGraphEvent(); sge != nil && strings.HasPrefix(sge.ProjectionId, "aside-") {
			if sge.GetEvent().GetMessage().GetType() == pb.MessageType_MODEL && sge.GetEvent().GetMessage().GetText() != "" {
				gotAsideReply = true
			}
		}
	}

	// 3. Reload main via LoadHistory -> must contain BranchFork(kind="aside", forkedBranch=asideBranch, forkPoint=turn1ReplyID)!
	send(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadHistory{
			LoadHistory: &pb.LoadHistory{SpaceId: spaceID, ChatId: chatID, Limit: 20},
		},
	})
	var mainSync *pb.SyncHistory
	for mainSync == nil {
		if sh := read().GetSyncHistory(); sh != nil && sh.ProjectionId == "main" {
			mainSync = sh
		}
	}

	var foundAsideFork *pb.BranchFork
	for _, ge := range mainSync.RecentEvents {
		if bf := ge.GetBranchFork(); bf != nil && bf.ForkedBranch == asideBranch {
			foundAsideFork = bf
		}
	}
	if foundAsideFork == nil || foundAsideFork.Kind != "aside" || foundAsideFork.ForkPoint != turn1ReplyID {
		t.Fatalf("expected unrejoined aside BranchFork on main SyncHistory after reload, got %+v", foundAsideFork)
	}

	// 4. Fork a new primary chat track from Turn 1 -> must create main-<8char> and project "origin" BranchFork pointing back to "main"
	send(&pb.WSEvent{
		Payload: &pb.WSEvent_ForkChat{
			ForkChat: &pb.ForkChat{SpaceId: spaceID, ChatId: chatID, TargetEventId: turn1ReplyID},
		},
	})
	var forkedSync *pb.SyncHistory
	for forkedSync == nil {
		if sh := read().GetSyncHistory(); sh != nil && strings.HasPrefix(sh.ProjectionId, "main-") {
			forkedSync = sh
		}
	}
	forkedTrack := forkedSync.ProjectionId

	var foundOriginOnFork *pb.BranchFork
	for _, ge := range forkedSync.RecentEvents {
		if bf := ge.GetBranchFork(); bf != nil && bf.Kind == "origin" {
			foundOriginOnFork = bf
		}
	}
	if foundOriginOnFork == nil || foundOriginOnFork.ParentBranch != "main" || foundOriginOnFork.ForkPoint != turn1ReplyID {
		t.Fatalf("expected origin BranchFork pointing back to main on %s, got %+v", forkedTrack, foundOriginOnFork)
	}

	// 5. Switch back to "main" -> must show BOTH the unrejoined aside fork AND the outbound main-<8char> track fork!
	send(&pb.WSEvent{
		Payload: &pb.WSEvent_SwitchBranch{
			SwitchBranch: &pb.SwitchBranch{SpaceId: spaceID, ChatId: chatID, TargetBranch: "main"},
		},
	})
	var switchedMainSync *pb.SyncHistory
	for switchedMainSync == nil {
		if sh := read().GetSyncHistory(); sh != nil && sh.ProjectionId == "main" {
			switchedMainSync = sh
		}
	}

	var sawAsideOnMain, sawMainForkOnMain bool
	for _, ge := range switchedMainSync.RecentEvents {
		if bf := ge.GetBranchFork(); bf != nil {
			if bf.ForkedBranch == asideBranch && bf.Kind == "aside" {
				sawAsideOnMain = true
			}
			if bf.ForkedBranch == forkedTrack && bf.Kind == "main" {
				sawMainForkOnMain = true
			}
		}
	}
	if !sawAsideOnMain || !sawMainForkOnMain {
		t.Fatalf("expected main timeline to surface both aside fork (%v) and main-* fork (%v)", sawAsideOnMain, sawMainForkOnMain)
	}
}
