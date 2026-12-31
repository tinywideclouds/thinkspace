package api_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tinywideclouds.com/content/llmcontent/pkg/llmcontent"
	"github.com/tinywideclouds.com/fileindex/pkg/fileindex"
	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
)

func TestWorkbenchAPI_PipeSnapshotsASTFrontmatterStreamsDeterministicTurnAndLinksLocalGraph(t *testing.T) {
	wikiUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/en/page/Epic_of_Gilgamesh/html":
			w.Header().Set("ETag", `W/"1299001/gil"`)
			_, _ = w.Write([]byte(`<html><body>
<section data-mw-section-id="0"><p>The <b>Epic of Gilgamesh</b> is an epic poem from ancient Mesopotamia written in <a rel="mw:WikiLink" href="./Cuneiform">cuneiform</a>.</p></section>
<section data-mw-section-id="1"><h2 id="History">History</h2><p>Discovered in the Library of Ashurbanipal.</p></section>
</body></html>`))
		case "/en/page/Cuneiform/html":
			w.Header().Set("ETag", `W/"1299002/cun"`)
			_, _ = w.Write([]byte(`<html><body>
<section data-mw-section-id="0"><p><b>Cuneiform</b> is a logo-syllabic script used to write several languages of the Ancient Near East.</p></section>
<section data-mw-section-id="1"><h2 id="Decipherment">Decipherment</h2><p>Deciphered in the nineteenth century.</p></section>
</body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(wikiUpstream.Close)

	env := newWSTestEnv(t, wsTestOptions{
		spaceID:   "mesopotamia",
		chatTitle: "Bronze Age Research",
	})

	fileIdx, err := fileindex.New(fileindex.Config{
		InMemoryDB:      true,
		MinSyncInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("fileindex.New failed: %v", err)
	}
	t.Cleanup(func() { _ = fileIdx.Close() })
	env.svcMgr.SetIndexRootObserver(fileIdx)
	env.svcMgr.NotifyWorkbenchCreated(env.spaceID)

	llmSvc, err := llmcontent.New(llmcontent.Config{
		BaseDir:            t.TempDir(),
		InMemoryDB:         true,
		WikiBaseURLPattern: wikiUpstream.URL + "/%s/page/%s/html",
		EstimateTokens:     cognition.EstimateTextTokens,
	})
	if err != nil {
		t.Fatalf("llmcontent.New failed: %v", err)
	}
	t.Cleanup(func() { _ = llmSvc.Close() })

	mux := http.NewServeMux()
	wbAPI := api.NewWorkbenchAPI(env.svcMgr)
	wbAPI.SetContentSnapshotter(llmSvc)
	wbAPI.RegisterHandlers(mux)

	wsServer := api.NewServer(nil, env.reg, env.svcMgr, env.turnMgr)
	wsServer.RegisterHandlers(mux)
	wbAPI.SetGraphBroadcaster(wsServer)

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	// Pipe #1: `!w Epic_of_Gilgamesh | wb` with chatId -> strict protojson PipeWorkbenchRequest & PipeWorkbenchResponse
	pipe1Body, err := facade.MarshalRESTPipeWorkbenchRequest(facade.PipeWorkbenchInput{
		URI:     "wiki://en/Epic_of_Gilgamesh",
		Command: "!w Epic_of_Gilgamesh | wb",
		ChatID:  env.chatID,
	})
	if err != nil {
		t.Fatalf("MarshalRESTPipeWorkbenchRequest failed: %v", err)
	}
	resp1, err := http.Post(srv.URL+"/api/spaces/"+env.spaceID+"/workbench/pipe", "application/json", bytes.NewReader(pipe1Body))
	if err != nil {
		t.Fatalf("POST pipe(Gilgamesh) failed: %v", err)
	}
	defer resp1.Body.Close()
	if resp1.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", resp1.StatusCode)
	}
	raw1, _ := io.ReadAll(resp1.Body)

	var strictP1 pb.PipeWorkbenchResponse
	if err := strictProtoUnmarshaler.Unmarshal(raw1, &strictP1); err != nil {
		t.Fatalf("strict protojson PipeWorkbenchResponse decode failed: %v\nraw: %s", err, string(raw1))
	}
	p1, err := facade.UnmarshalRESTPipeWorkbenchResponse(raw1)
	if err != nil {
		t.Fatalf("UnmarshalRESTPipeWorkbenchResponse failed: %v", err)
	}
	if p1.Path != "references/wiki/en/Epic_of_Gilgamesh.md" ||
		p1.FSURI != "fs://main/references/wiki/en/Epic_of_Gilgamesh.md" ||
		p1.RevisionID != "1299001" ||
		p1.OutboundLinks != 1 ||
		p1.TurnEventID == "" {
		t.Fatalf("unexpected Pipe #1 response: %+v", p1)
	}

	svc := env.svcMgr.GetService(env.spaceID)
	chatSess, err := env.turnMgr.GetSession(env.ctx, env.spaceID, env.chatID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	nodes, err := svc.Graph().GetNodes(env.ctx, chatSess.GetActiveAddress(), []string{p1.TurnEventID})
	if err != nil || len(nodes) != 1 || !strings.Contains(nodes[0].Content, "Piped **Epic of Gilgamesh**") {
		t.Fatalf("expected deterministic pipe node in chat graph, got %+v (err=%v)", nodes, err)
	}

	// Pipe #2: `!w Cuneiform | wb` -> discovers Gilgamesh as a local backlink in relatedLocal!
	pipe2Body, _ := facade.MarshalRESTPipeWorkbenchRequest(facade.PipeWorkbenchInput{
		URI:     "wiki://en/Cuneiform",
		Command: "!w Cuneiform | wb",
		ChatID:  env.chatID,
	})
	resp2, err := http.Post(srv.URL+"/api/spaces/"+env.spaceID+"/workbench/pipe", "application/json", bytes.NewReader(pipe2Body))
	if err != nil {
		t.Fatalf("POST pipe(Cuneiform) failed: %v", err)
	}
	defer resp2.Body.Close()
	raw2, _ := io.ReadAll(resp2.Body)
	p2, err := facade.UnmarshalRESTPipeWorkbenchResponse(raw2)
	if err != nil {
		t.Fatalf("UnmarshalRESTPipeWorkbenchResponse(2) failed: %v", err)
	}
	if len(p2.RelatedLocal) != 1 || p2.RelatedLocal[0].Title != "Epic of Gilgamesh" {
		t.Fatalf("expected Cuneiform pipe to detect Epic of Gilgamesh in relatedLocal, got %+v", p2.RelatedLocal)
	}

	items, _, _, err := env.svcMgr.SourceResolver(env.spaceID, "main").ResolveSources(env.ctx, []cognition.ContextSource{
		{Kind: "workbench", URL: p1.FSURI, Title: p1.Title},
	})
	if err != nil || len(items) != 1 {
		t.Fatalf("ResolveSources failed: items=%+v err=%v", items, err)
	}
	if !strings.Contains(items[0].Content, "Related in Workbench") ||
		!strings.Contains(items[0].Content, "`references/wiki/en/Cuneiform.md`") {
		t.Errorf("expected Information AST Related in Workbench footer pointing to Cuneiform.md, got:\n%s", items[0].Content)
	}
}