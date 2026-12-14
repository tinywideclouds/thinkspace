import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { ActivatedRoute, Router, convertToParamMap } from '@angular/router';
import { BehaviorSubject } from 'rxjs';
import { By } from '@angular/platform-browser';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import {
  FileViewerComponent,
  UI_PREFERENCES_STORAGE_KEY,
  loadUiPreferences,
} from '@org/core-ui';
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
  const effectiveRefSig = signal<string>('main');

  const mockWorkbench = {
    activeBranch: signal('main'),
    branches: signal(['main']),
    baseRef: signal('main'),
    effectiveRef: effectiveRefSig,
    entries: entriesSig,
    selectedFilePath: selectedPathSig,
    fileContent: fileContentSig,
    filePreview: filePreviewSig,
    isLoadingFile: signal(false),
    fileError: signal<string | null>(null),
    materializedDiffs: signal(new Map()),
    setRef: vi.fn((ref: string) => effectiveRefSig.set(ref)),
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
    selectFile: vi.fn().mockImplementation(async (path: string, ref = 'main') => {
      selectedPathSig.set(path);
      const body = path.endsWith('.md') ? `# ${path}` : 'package main';
      fileContentSig.set(body);
      filePreviewSig.set({
        path,
        ref,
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
    globalThis.localStorage?.removeItem(UI_PREFERENCES_STORAGE_KEY);
    entriesSig.set([]);
    selectedPathSig.set(null);
    fileContentSig.set('');
    filePreviewSig.set(null);
    effectiveRefSig.set('main');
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

  it('shows active unpinned file in a single transient tab with a left Pin button, replacing it on tree browse without tab explosion', async () => {
    expect(mockWorkbench.fetchStatus).toHaveBeenCalled();
    expect(mockWorkbench.fetchTree).toHaveBeenCalled();
    expect(mockWorkbench.selectFile).toHaveBeenCalledWith(
      'docs/hurrian-hymn-6.md',
      'main',
      'main'
    );

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('ui-file-viewer')).toBeTruthy();
    expect(
      host.querySelector('ui-file-viewer button[aria-label="Close file viewer"]')
    ).toBeNull();

    // Unpinned active file occupies 1 transient tab with a [📌] button on its left
    expect(component.pinnedTabs()).toHaveLength(0);
    expect(component.openTabs()).toHaveLength(1);
    expect(component.openTabs()[0].isPinned).toBe(false);
    expect(
      host.querySelector('[role="tablist"][aria-label="Open workbench files"] button[aria-label="Pin docs/hurrian-hymn-6.md"]')
    ).toBeTruthy();

    // Browsing another unpinned file replaces the single transient tab rather than accumulating tabs
    await component.openFile('src/server.go');
    fixture.detectChanges();
    expect(component.openTabs()).toHaveLength(1);
    expect(component.openTabs()[0].path).toBe('src/server.go');
    expect(component.openTabs()[0].isPinned).toBe(false);
  });

  it('pins from the tab left Pin button (hiding Pin once pinned), pins from the tree icon, and unpins/closes via tab [×]', async () => {
    const host = fixture.nativeElement as HTMLElement;
    const tabStripSelector = '[role="tablist"][aria-label="Open workbench files"]';

    // 1. Click left [📌] button on the unpinned tab -> becomes pinned and hides its Pin button
    const tabPinBtn = host.querySelector(
      `${tabStripSelector} button[aria-label="Pin docs/hurrian-hymn-6.md"]`
    ) as HTMLButtonElement;
    expect(tabPinBtn).toBeTruthy();
    tabPinBtn.click();
    fixture.detectChanges();

    expect(component.pinnedTabs()).toHaveLength(1);
    expect(component.openTabs()).toHaveLength(1);
    expect(component.openTabs()[0].isPinned).toBe(true);
    expect(
      host.querySelector(`${tabStripSelector} button[aria-label="Pin docs/hurrian-hymn-6.md"]`)
    ).toBeNull();

    // 2. Browsing an unpinned file appends a transient tab alongside the pinned tab
    await component.openFile('docs/enheduanna/goddess-of-fearsome-power.md');
    fixture.detectChanges();
    expect(component.openTabs()).toHaveLength(2);
    expect(component.openTabs()[0].isPinned).toBe(true);
    expect(component.openTabs()[1].isPinned).toBe(false);

    // Closing the unpinned transient tab returns focus to the pinned tab
    const closeTransientBtn = host.querySelector(
      `${tabStripSelector} button[aria-label="Close docs/enheduanna/goddess-of-fearsome-power.md"]`
    ) as HTMLButtonElement;
    closeTransientBtn.click();
    await flushAsync();
    fixture.detectChanges();
    expect(component.openTabs()).toHaveLength(1);
    expect(selectedPathSig()).toBe('docs/hurrian-hymn-6.md');

    // 3. Clicking doc icon on src/server.go in sidebar tree both pins AND selects src/server.go
    const treePinServerBtn = host.querySelector(
      'llm-workbench-tree button[aria-label="Pin src/server.go"]'
    ) as HTMLButtonElement;
    treePinServerBtn.click();
    await flushAsync();
    fixture.detectChanges();

    expect(component.pinnedTabs()).toHaveLength(2);
    expect(selectedPathSig()).toBe('src/server.go');
    expect(loadUiPreferences().workbench.pinnedFilesBySpace['epic-nodes']).toEqual([
      { path: 'docs/hurrian-hymn-6.md', ref: 'main' },
      { path: 'src/server.go', ref: 'main' },
    ]);

    // 4. Unpinning active pinned tab via [×] switches focus back to remaining pinned tab
    const unpinServerTabBtn = host.querySelector(
      `${tabStripSelector} button[aria-label="Unpin src/server.go"]`
    ) as HTMLButtonElement;
    unpinServerTabBtn.click();
    await flushAsync();
    fixture.detectChanges();

    expect(component.pinnedTabs()).toHaveLength(1);
    expect(selectedPathSig()).toBe('docs/hurrian-hymn-6.md');
  });

  it('hydrates target file/ref/tab/full/mode from URL query params on reload and syncs full-screen & mode toggles via replaceUrl', async () => {
    TestBed.resetTestingModule();
    selectedPathSig.set(null);
    vi.clearAllMocks();

    const querySubject = new BehaviorSubject(
      convertToParamMap({
        tab: 'files',
        ref: 'main',
        file: 'docs/enheduanna/goddess-of-fearsome-power.md',
        full: '1',
        mode: 'split',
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

    expect(mockWorkbench.selectFile).toHaveBeenCalledTimes(1);
    expect(mockWorkbench.selectFile).toHaveBeenCalledWith(
      'docs/enheduanna/goddess-of-fearsome-power.md',
      'main',
      'main'
    );

    expect(routedComp.isFullScreen()).toBe(true);
    expect(routedComp.viewerMode()).toBe('split');
    const fileViewer = routedFixture.debugElement.query(By.directive(FileViewerComponent))
      .componentInstance as FileViewerComponent;
    expect(fileViewer.isFullScreen()).toBe(true);
    expect(fileViewer.viewMode()).toBe('split');

    fileViewer.toggleFullScreen();
    routedFixture.detectChanges();
    expect(routedComp.isFullScreen()).toBe(false);
    expect(navigateSpy).toHaveBeenLastCalledWith(
      [],
      expect.objectContaining({
        queryParams: expect.objectContaining({
          tab: 'files',
          ref: 'main',
          file: 'docs/enheduanna/goddess-of-fearsome-power.md',
          full: null,
          mode: 'split',
        }),
        queryParamsHandling: 'merge',
        replaceUrl: true,
      })
    );

    await routedComp.openFile('src/server.go');
    expect(navigateSpy).toHaveBeenLastCalledWith(
      [],
      expect.objectContaining({
        queryParams: expect.objectContaining({
          tab: 'files',
          ref: 'main',
          file: 'src/server.go',
          mode: null,
        }),
        queryParamsHandling: 'merge',
        replaceUrl: false,
      })
    );

    routedComp.selectTab('history');
    expect(navigateSpy).toHaveBeenLastCalledWith(
      [],
      expect.objectContaining({
        queryParams: expect.objectContaining({
          tab: 'history',
          ref: 'main',
          file: 'src/server.go',
        }),
        replaceUrl: true,
      })
    );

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