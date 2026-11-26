import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal, WritableSignal } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import { FlowGraphManagerComponent } from './flow-graph-manager.component';
import {
  CachedCandidateDiff,
  CachedFilePreview,
  ChatConnectionService,
  ChatItem,
  GraphStore,
  ThinkspaceStateService,
  WorkbenchFilePreview,
  WorkbenchService,
} from '@org/llm-state-chat';

type ChatItemMap = Map<string, ChatItem>;
type ProjectionMap = Map<string, string[]>;

describe('FlowGraphManagerComponent', () => {
  let component: FlowGraphManagerComponent;
  let fixture: ComponentFixture<FlowGraphManagerComponent>;
  let nodesSignal: WritableSignal<ChatItemMap>;
  let projectionsSignal: WritableSignal<ProjectionMap>;
  let materializeDiffSpy: Mock;
  let inspectFileSpy: Mock;
  let cachedPreviews: Map<string, WorkbenchFilePreview>;

  beforeEach(async () => {
    vi.stubGlobal('Temporal', {
      Now: { instant: () => ({ toString: () => '2026-10-23T12:00:00Z' }) },
      Instant: { from: (s: string) => ({ toString: () => s }) },
    });

    nodesSignal = signal(new Map<string, ChatItem>());
    projectionsSignal = signal(new Map<string, string[]>());
    cachedPreviews = new Map<string, WorkbenchFilePreview>();

    materializeDiffSpy = vi.fn().mockResolvedValue([]);
    inspectFileSpy = vi.fn().mockImplementation(async (path: string, ref: string) => {
      const preview: WorkbenchFilePreview = {
        path,
        ref,
        content: `package auth\n// ${path} @ ${ref}\n`,
        sizeBytes: 32,
        truncated: false,
        isBinary: false,
        language: 'go',
      };
      cachedPreviews.set(`${ref}:${path}`, preview);
      return preview;
    });

    await TestBed.configureTestingModule({
      imports: [FlowGraphManagerComponent],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        {
          provide: GraphStore,
          useValue: {
            nodes: nodesSignal,
            projections: projectionsSignal,
            getProjectionItems: (coord: {
              spaceId: string;
              chatId: string;
              projectionId: string;
            }) => {
              const ids =
                projectionsSignal().get(
                  `${coord.spaceId}:${coord.chatId}:${coord.projectionId}`
                ) || [];
              return ids
                .map((id) => nodesSignal().get(id))
                .filter((item): item is ChatItem => Boolean(item));
            },
          },
        },
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: signal('golang'),
            activeChatId: signal('chat-1'),
          },
        },
        {
          provide: ChatConnectionService,
          useValue: {
            loadSubGraph: vi.fn(),
          },
        },
        {
          provide: WorkbenchService,
          useValue: {
            baseRef: signal('main'),
            selectFile: vi.fn().mockResolvedValue(''),
            materializeCandidateDiff: materializeDiffSpy,
            inspectFile: inspectFileSpy,
            getCachedCandidateDiff: vi.fn(() => null),
            getCachedFilePreview: vi.fn((path: string, ref: string) =>
              cachedPreviews.get(`${ref}:${path}`) ?? null
            ),
            materializedDiffs: signal(new Map<string, CachedCandidateDiff>()),
            materializedFiles: signal(new Map<string, CachedFilePreview>()),
          },
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(FlowGraphManagerComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('flowId', 'flow-1');
    fixture.detectChanges();
  });

  it('opens left-docked inspector on node click and launches the stateful file viewer overlay only when a file is clicked', async () => {
    const outcomeNode: ChatItem = {
      id: 'outcome-node-1',
      type: 'candidate_resolution',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      tombstoned: false,
      content: 'Candidate verified (2 files changed)',
      candidateId: 'cand-1',
      accepted: false,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'pending',
      baseRef: 'main',
      targetRef: 'candidate/cand-1',
      reason: 'ok',
      files: [
        { path: 'src/auth.go', status: 'added', additions: 10, deletions: 0 },
        { path: 'src/server.go', status: 'modified', additions: 2, deletions: 1 },
      ],
    };

    nodesSignal.set(new Map([[outcomeNode.id, outcomeNode]]));
    projectionsSignal.set(new Map([['golang:chat-1:flow-1', [outcomeNode.id]]]));

    component.onNodeSelected(outcomeNode);
    fixture.detectChanges();
    await fixture.whenStable();

    // Left inspector opens and pre-hydrates diff line ranges, without opening the file overlay yet
    expect(fixture.nativeElement.querySelector('llm-node-inspector')).toBeTruthy();
    expect(fixture.nativeElement.querySelector('llm-file-viewer')).toBeNull();
    expect(materializeDiffSpy).toHaveBeenCalledWith('cand-1', 'main');
    expect(inspectFileSpy).not.toHaveBeenCalled();

    // Clicking a file in the left sidebar opens the FileViewer overlay over the graph
    await component.onInspectFile({
      path: 'src/server.go',
      status: 'modified',
      additions: 2,
      deletions: 1,
      ref: 'candidate/cand-1',
      baseRef: 'main',
      candidateId: 'cand-1',
    });
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('llm-file-viewer')).toBeTruthy();
    expect(inspectFileSpy).toHaveBeenCalledWith('src/server.go', 'candidate/cand-1', 'main');
    expect(inspectFileSpy).toHaveBeenCalledWith('src/server.go', 'main', 'main');

    // Closing the file viewer keeps the left node inspector open
    component.closeFileViewer();
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('llm-file-viewer')).toBeNull();
    expect(fixture.nativeElement.querySelector('llm-node-inspector')).toBeTruthy();
  });

  it('auto-pans to the deepest newly added node even when cross-boundary parent appears later in array', () => {
    component.followBehavior.set('pan');
    component.onLayoutChanged({
      nodes: [
        {
          id: 'n-1',
          x: 0,
          y: 196,
          data: {
            id: 'n-1',
            type: 'prompt',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
            tombstoned: false,
            content: 'Task',
          },
        },
        {
          id: 'mgr-root',
          x: 0,
          y: 0,
          data: {
            id: 'mgr-root',
            type: 'model',
            timestamp: Temporal.Instant.from('2026-10-23T11:59:00Z'),
            tombstoned: false,
            content: 'Root manager plan',
          },
        },
      ],
      edges: [],
    });

    const canvas = component.graphView()?.canvasRef();
    expect(canvas).toBeTruthy();
    const initialPanY = canvas!.panY();

    component.onLayoutChanged({
      nodes: [
        {
          id: 'n-1',
          x: 0,
          y: 196,
          data: {
            id: 'n-1',
            type: 'prompt',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
            tombstoned: false,
            content: 'Task',
          },
        },
        {
          id: 'n-2',
          x: 330,
          y: 392,
          data: {
            id: 'n-2',
            type: 'candidate_resolution',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:01Z'),
            tombstoned: false,
            content: 'Candidate verified',
            candidateId: 'cand-1',
            accepted: false,
            passed: true,
            verificationStatus: 'verified',
            resolutionStatus: 'pending',
            reason: 'ok',
          },
        },
        {
          id: 'mgr-root',
          x: 165,
          y: 0,
          data: {
            id: 'mgr-root',
            type: 'model',
            timestamp: Temporal.Instant.from('2026-10-23T11:59:00Z'),
            tombstoned: false,
            content: 'Root manager plan',
          },
        },
      ],
      edges: [],
    });

    expect(canvas!.panY()).toBeLessThan(initialPanY);

    component.followBehavior.set('zoom-to-show');
    TestBed.flushEffects();
    expect(canvas!.zoom()).toBeLessThanOrEqual(1);

    component.onUserViewportMoved();
    expect(component.followMode()).toBe('manual');

    component.onLayoutChanged({
      nodes: [
        {
          id: 'n-3',
          x: 330,
          y: 588,
          data: {
            id: 'n-3',
            type: 'system',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:02Z'),
            tombstoned: false,
            content: 'Joined',
          },
        },
      ],
      edges: [],
    });
    expect(component.hasUnseenNewNodes()).toBe(true);
    expect(component.unseenCount()).toBe(1);

    component.jumpToLatestNodes();
    expect(component.followMode()).toBe('auto');
    expect(component.hasUnseenNewNodes()).toBe(false);
  });
});