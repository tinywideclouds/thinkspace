import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef, signal } from '@angular/core';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import { EpicGraphPlan } from '@org/llm-core-facade';
import {
  CachedCandidateDiff,
  CachedFilePreview,
  ChatConnectionService,
  WorkbenchFilePreview,
  WorkbenchService,
} from '@org/llm-state-chat';
import { EpicGraphManagerComponent } from './epic-graph-manager.component';

describe('EpicGraphManagerComponent', () => {
  let component: EpicGraphManagerComponent;
  let fixture: ComponentFixture<EpicGraphManagerComponent>;
  let componentRef: ComponentRef<EpicGraphManagerComponent>;
  let inspectFileSpy: ReturnType<typeof vi.fn>;
  let materializeDiffSpy: ReturnType<typeof vi.fn>;
  let loadSubGraphSpy: ReturnType<typeof vi.fn>;
  let cachedPreviews: Map<string, WorkbenchFilePreview>;

  const samplePlan: EpicGraphPlan = {
    goal: 'Stage 1-3 Guided Refactor',
    invariants: 'Disjoint files per wave',
    packages: [
      {
        id: 'wp-role-specs',
        title: 'Role Specs',
        instruction: 'Add ModelSpec',
        dependsOn: [],
        targetFiles: ['internal/thinkstate/config.go'],
        agentCount: 1,
        requireGate: true,
        status: 'pending',
        attempt: 0,
      },
      {
        id: 'wp-assembler',
        title: 'Candidate Assembler',
        instruction: 'Zero-token adopt_files',
        dependsOn: ['wp-role-specs'],
        targetFiles: ['internal/session/turn/candidate_assembler.go'],
        agentCount: 2,
        requireGate: false,
        status: 'pending',
        attempt: 0,
      },
    ],
  };

  beforeEach(async () => {
    vi.useFakeTimers();
    cachedPreviews = new Map();
    materializeDiffSpy = vi.fn().mockResolvedValue([]);
    loadSubGraphSpy = vi.fn();
    inspectFileSpy = vi.fn().mockImplementation(async (path: string, ref: string) => {
      const preview: WorkbenchFilePreview = {
        path,
        ref,
        content: `package turn\n// ${path} @ ${ref}\n`,
        sizeBytes: 30,
        truncated: false,
        isBinary: false,
        language: 'go',
      };
      cachedPreviews.set(`${ref}:${path}`, preview);
      return preview;
    });

    await TestBed.configureTestingModule({
      imports: [EpicGraphManagerComponent],
      providers: [
        {
          provide: ChatConnectionService,
          useValue: {
            loadSubGraph: loadSubGraphSpy,
          },
        },
        {
          provide: WorkbenchService,
          useValue: {
            baseRef: signal('main'),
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

    fixture = TestBed.createComponent(EpicGraphManagerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('starts on Overview with Goal & Invariants locked, steps into Phase 1 from the always-visible Phase Navigator, and returns via Overview', () => {
    componentRef.setInput('plan', samplePlan);
    componentRef.setInput('editable', true);
    fixture.detectChanges();

    expect(component.isOverviewActive()).toBe(true);
    expect(component.sidebarFocus()).toBe('epic');
    expect(component.selectedPackage()).toBeNull();
    expect(fixture.nativeElement.textContent).toContain('Overview');
    expect(fixture.nativeElement.textContent).toContain('Phases (2)');
    expect(fixture.nativeElement.querySelector('textarea[aria-label="Epic goal input"]')).toBeNull();

    const editGoalBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Edit epic goal"]'
    ) as HTMLButtonElement;
    editGoalBtn.click();
    fixture.detectChanges();
    expect(component.isGoalEditing()).toBe(true);
    expect(fixture.nativeElement.querySelector('textarea[aria-label="Epic goal input"]')).toBeTruthy();

    expect(component.canStepNextWave()).toBe(true);
    component.stepFocusedWave(1);
    fixture.detectChanges();
    expect(component.focusedWaveIndex()).toBe(0);
    expect(component.sidebarFocus()).toBe('phase');

    component.onSelectPackage(samplePlan.packages[1]);
    component.onPackageUpdated({ ...samplePlan.packages[1], agentCount: 1 });
    fixture.detectChanges();
    expect(component.sidebarFocus()).toBe('package');
    expect(component.focusedWaveIndex()).toBe(1);
    expect(component.isModified()).toBe(true);

    component.selectOverview();
    fixture.detectChanges();
    expect(component.isOverviewActive()).toBe(true);
    expect(component.sidebarFocus()).toBe('epic');
    expect(component.selectedPackage()).toBeNull();

    const decisionSpy = vi.spyOn(component.planDecided, 'emit');
    component.reviewReason.set('1 agent is sufficient');
    component.submitDecision(true);

    expect(decisionSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        approved: true,
        reason: '1 agent is sufficient',
      })
    );

    componentRef.setInput('editable', false);
    fixture.detectChanges();
    expect(component.focusedWaveIndex()).toBeNull();
    expect(component.cameraMode()).toBe('auto');
  });

  it('hydrates epic subgraph on open, docks EpicProgressMonitor by default, and materializes package diff on selection', () => {
    const runningPlan: EpicGraphPlan = {
      ...samplePlan,
      packages: [
        {
          ...samplePlan.packages[0],
          status: 'completed',
          candidateId: 'cand-wp-role-specs',
          attempt: 1,
        },
        { ...samplePlan.packages[1], status: 'running', attempt: 1 },
      ],
    };

    componentRef.setInput('plan', runningPlan);
    componentRef.setInput('editable', false);
    componentRef.setInput('flowId', 'epic-0017-guided');
    componentRef.setInput('fileChanges', [
      {
        path: 'internal/thinkstate/config.go',
        status: 'modified',
        blocks: [],
        additions: 8,
        deletions: 2,
        candidateId: 'cand-wp-role-specs',
        baseRef: 'candidate/epic-stage-0017',
      },
    ]);
    fixture.detectChanges();

    expect(loadSubGraphSpy).toHaveBeenCalledWith('epic-0017-guided');
    expect(component.isMonitorDocked()).toBe(true);
    expect(component.hasLeftSidebar()).toBe(true);
    expect(fixture.nativeElement.querySelector('aside llm-epic-progress-monitor')).toBeTruthy();

    component.onSelectPackage(runningPlan.packages[0]);
    TestBed.flushEffects();
    expect(materializeDiffSpy).toHaveBeenCalledWith(
      'cand-wp-role-specs',
      'candidate/epic-stage-0017'
    );

    component.selectOverview();
    component.toggleMonitorDock();
    fixture.detectChanges();
    expect(component.isMonitorDocked()).toBe(false);
    expect(component.hasLeftSidebar()).toBe(false);

    component.selectOverview();
    fixture.detectChanges();
    expect(component.hasLeftSidebar()).toBe(true);
    expect(fixture.nativeElement.querySelector('aside llm-epic-overview-panel')).toBeTruthy();
  });

  it('starts zoomed out when opened mid-execution, animates both camera and sidebar onto active phase, and supports ◀ / ▶ stepping', () => {
    const runningPlan: EpicGraphPlan = {
      ...samplePlan,
      packages: [
        {
          ...samplePlan.packages[0],
          status: 'completed',
          candidateId: 'cand-wp-role-specs-v1',
          attempt: 1,
        },
        {
          ...samplePlan.packages[1],
          status: 'running',
          attempt: 1,
        },
      ],
    };

    componentRef.setInput('plan', runningPlan);
    componentRef.setInput('editable', false);
    componentRef.setInput('flowId', 'epic-0017-guided');
    fixture.detectChanges();

    expect(component.focusedWaveIndex()).toBeNull();

    vi.advanceTimersByTime(400);
    fixture.detectChanges();
    expect(component.focusedWaveIndex()).toBe(1);
    expect(component.sidebarFocus()).toBe('phase');

    expect(component.canStepPrevWave()).toBe(true);
    expect(component.canStepNextWave()).toBe(false);
    component.stepFocusedWave(-1);
    fixture.detectChanges();

    expect(component.focusedWaveIndex()).toBe(0);
    expect(component.sidebarFocus()).toBe('phase');
    expect(component.cameraMode()).toBe('manual');

    component.selectOverview();
    expect(component.focusedWaveIndex()).toBeNull();
    expect(component.sidebarFocus()).toBe('epic');
  });
});