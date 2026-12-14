import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { ActivatedRoute, Router, convertToParamMap } from '@angular/router';
import { BehaviorSubject } from 'rxjs';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { WorkbenchEntry, WorkbenchFilePreview } from '@org/llm-domain-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import { WorkbenchViewerComponent } from './workbench-viewer.component';

const flushAsync = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 0));

describe('WorkbenchViewerComponent', () => {
  let component: WorkbenchViewerComponent;
  let fixture: ComponentFixture<WorkbenchViewerComponent>;

  const sampleEntries: WorkbenchEntry[] = [
    { path: 'docs', name: 'docs', isDir: true },
    { path: 'docs/hurrian-hymn-6.md', name: 'hurrian-hymn-6.md', isDir: false },
    {
      path: 'docs/enheduanna/goddess-of-fearsome-power.md',
      name: 'goddess-of-fearsome-power.md',
      isDir: false,
    },
    { path: 'src/server.go', name: 'server.go', isDir: false },
  ];

  const entriesSig = signal<WorkbenchEntry[]>([]);
  const selectedPathSig = signal<string | null>(null);
  const fileContentSig = signal<string>('');
  const filePreviewSig = signal<WorkbenchFilePreview | null>(null);

  const mockWorkbench = {
    activeBranch: signal('main'),
    branches: signal(['main']),
    baseRef: signal('main'),
    effectiveRef: signal('main'),
    entries: entriesSig,
    selectedFilePath: selectedPathSig,
    fileContent: fileContentSig,
    filePreview: filePreviewSig,
    isLoadingFile: signal(false),
    fileError: signal<string | null>(null),
    materializedDiffs: signal(new Map()),
    setRef: vi.fn(),
    isCandidateDiffLoading: vi.fn(() => false),
    getCachedCandidateDiff: vi.fn(() => null),
    materializeCandidateDiff: vi.fn().mockResolvedValue([]),
    inspectFile: vi.fn().mockResolvedValue(null),
    fetchStatus: vi.fn().mockResolvedValue({
      baseBranch: 'main',
      currentRef: 'main',
      isPreview: false,
      previewCandidateId: '',
      branches: ['main'],
      activeCandidates: ['cand-1'],
    }),
    fetchTree: vi.fn().mockImplementation(async () => {
      entriesSig.set(sampleEntries);
      return sampleEntries;
    }),
    selectFile: vi.fn().mockImplementation(async (path: string) => {
      selectedPathSig.set(path);
      const body = path.endsWith('.md') ? `# ${path}` : 'package main';
      fileContentSig.set(body);
      filePreviewSig.set({
        path,
        ref: 'main',
        content: body,
        sizeBytes: body.length,
        truncated: false,
        isBinary: false,
        language: path.endsWith('.md') ? 'markdown' : 'go',
      });
      return body;
    }),
  };

  beforeEach(async () => {
    entriesSig.set([]);
    selectedPathSig.set(null);
    fileContentSig.set('');
    filePreviewSig.set(null);
    mockWorkbench.inspectFile.mockReset().mockResolvedValue(null);
    vi.clearAllMocks();

    await TestBed.configureTestingModule({
      imports: [WorkbenchViewerComponent],
      providers: [
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: signal('epic-nodes'),
            activeChatId: signal('chat-1'),
          },
        },
        { provide: WorkbenchService, useValue: mockWorkbench },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(WorkbenchViewerComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
    await flushAsync();
    fixture.detectChanges();
  });

  it('loads workbench status & tree on init without requiring any Chat stores, auto-opens first Markdown file, and switches files on tree click', async () => {
    expect(mockWorkbench.fetchStatus).toHaveBeenCalled();
    expect(mockWorkbench.fetchTree).toHaveBeenCalled();
    expect(mockWorkbench.selectFile).toHaveBeenCalledWith(
      'docs/hurrian-hymn-6.md',
      'main',
      'main'
    );

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('ui-file-viewer')).toBeTruthy();

    await component.openFile('src/server.go');
    fixture.detectChanges();
    expect(mockWorkbench.selectFile).toHaveBeenCalledWith('src/server.go', 'main', 'main');
  });

  it('hydrates target file/ref/tab from URL query params on reload instead of falling back to first Markdown file, and updates URL on file/tab interactions', async () => {
    TestBed.resetTestingModule();
    selectedPathSig.set(null);
    vi.clearAllMocks();

    const querySubject = new BehaviorSubject(
      convertToParamMap({
        tab: 'files',
        ref: 'main',
        file: 'docs/enheduanna/goddess-of-fearsome-power.md',
      })
    );
    const navigateSpy = vi.fn().mockResolvedValue(true);

    await TestBed.configureTestingModule({
      imports: [WorkbenchViewerComponent],
      providers: [
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: signal('epic-nodes'),
            activeChatId: signal('chat-1'),
          },
        },
        { provide: WorkbenchService, useValue: mockWorkbench },
        { provide: Router, useValue: { navigate: navigateSpy } },
        {
          provide: ActivatedRoute,
          useValue: {
            get snapshot() {
              return { queryParamMap: querySubject.value };
            },
            queryParamMap: querySubject.asObservable(),
          },
        },
      ],
    }).compileComponents();

    const routedFixture = TestBed.createComponent(WorkbenchViewerComponent);
    const routedComp = routedFixture.componentInstance;
    routedFixture.detectChanges();
    await flushAsync();
    routedFixture.detectChanges();

    // Opens Enheduanna directly rather than auto-selecting docs/hurrian-hymn-6.md
    expect(mockWorkbench.selectFile).toHaveBeenCalledTimes(1);
    expect(mockWorkbench.selectFile).toHaveBeenCalledWith(
      'docs/enheduanna/goddess-of-fearsome-power.md',
      'main',
      'main'
    );

    // User clicking another file pushes a history step (replaceUrl: false)
    await routedComp.openFile('src/server.go');
    expect(navigateSpy).toHaveBeenLastCalledWith(
      [],
      expect.objectContaining({
        queryParams: { tab: 'files', ref: 'main', file: 'src/server.go' },
        queryParamsHandling: 'merge',
        replaceUrl: false,
      })
    );

    // Toggling sidebar tab uses replaceUrl: true
    routedComp.selectTab('history');
    expect(navigateSpy).toHaveBeenLastCalledWith(
      [],
      expect.objectContaining({
        queryParams: { tab: 'history', ref: 'main', file: 'src/server.go' },
        replaceUrl: true,
      })
    );

    // Browser Back emitting prior queryParamMap restores Enheduanna without re-navigating
    navigateSpy.mockClear();
    querySubject.next(
      convertToParamMap({
        tab: 'files',
        ref: 'main',
        file: 'docs/enheduanna/goddess-of-fearsome-power.md',
      })
    );
    await flushAsync();
    expect(routedComp.activeTab()).toBe('files');
    expect(selectedPathSig()).toBe('docs/enheduanna/goddess-of-fearsome-power.md');
    expect(navigateSpy).not.toHaveBeenCalled();
  });

  it('emits reviewDecisionRequested upward when resolving an active review candidate from Open Flows', async () => {
    const reviewSpy = vi.spyOn(component.reviewDecisionRequested, 'emit');
    fixture.componentRef.setInput('reviewableCandidateIds', ['cand-1']);
    fixture.detectChanges();

    expect(component.openEntries()[0].hasActiveReviewGate).toBe(true);
    await component.onResolveOpenEntry({
      entry: component.openEntries()[0],
      accepted: true,
    });

    expect(reviewSpy).toHaveBeenCalledWith({
      selectedBranch: 'candidate/cand-1',
      accepted: true,
      reason: 'Accepted from Workbench Open Flows',
    });
  });

  it('discards stale baselineContent fetches when rapid file selections overlap', async () => {
    let resolveSlowBaseline!: (val: WorkbenchFilePreview | null) => void;
    mockWorkbench.inspectFile.mockImplementation((path: string) => {
      if (path === 'docs/hurrian-hymn-6.md') {
        return new Promise<WorkbenchFilePreview | null>((resolve) => {
          resolveSlowBaseline = resolve;
        });
      }
      return Promise.resolve({
        path,
        ref: 'main',
        content: 'package baseline_fast',
        sizeBytes: 21,
        truncated: false,
        isBinary: false,
        language: 'go',
      });
    });

    const slowOpen = component.openFile('docs/hurrian-hymn-6.md', 'candidate/cand-1');
    await Promise.resolve();

    const fastOpen = component.openFile('src/server.go', 'candidate/cand-1');
    await fastOpen;

    expect(component.baselineContent()).toBe('package baseline_fast');

    resolveSlowBaseline({
      path: 'docs/hurrian-hymn-6.md',
      ref: 'main',
      content: 'stale baseline',
      sizeBytes: 14,
      truncated: false,
      isBinary: false,
      language: 'markdown',
    });
    await slowOpen;

    expect(component.baselineContent()).toBe('package baseline_fast');
  });
});