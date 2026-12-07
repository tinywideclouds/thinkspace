import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import {
  ThinkspaceStateService,
  WorkbenchEntry,
  WorkbenchFilePreview,
  WorkbenchService,
} from '@org/llm-state-chat';
import { WorkbenchViewerComponent } from './workbench-viewer.component';

describe('WorkbenchViewerComponent', () => {
  let component: WorkbenchViewerComponent;
  let fixture: ComponentFixture<WorkbenchViewerComponent>;

  const sampleEntries: WorkbenchEntry[] = [
    { path: 'docs', name: 'docs', isDir: true },
    { path: 'docs/hurrian-hymn-6.md', name: 'hurrian-hymn-6.md', isDir: false },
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
      const body = path.endsWith('.md') ? '# Hurrian Hymn No. 6' : 'package main';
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
    vi.clearAllMocks();

    await TestBed.configureTestingModule({
      imports: [WorkbenchViewerComponent],
      providers: [
        {
          provide: ThinkspaceStateService,
          useValue: { activeSpaceId: signal('epic-nodes') },
        },
        { provide: WorkbenchService, useValue: mockWorkbench },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(WorkbenchViewerComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('loads workbench status & tree on init, auto-opens first Markdown file, and switches files on tree click', async () => {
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
});