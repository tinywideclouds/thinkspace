import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef, signal } from '@angular/core';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import { EpicGraphPlan } from '@org/llm-core-facade';
import {
  CachedCandidateDiff,
  CachedFilePreview,
  WorkbenchFilePreview,
  WorkbenchService,
} from '@org/llm-state-chat';
import { EpicGraphManagerComponent } from './epic-graph-manager.component';

describe('EpicGraphManagerComponent', () => {
  let component: EpicGraphManagerComponent;
  let fixture: ComponentFixture<EpicGraphManagerComponent>;
  let componentRef: ComponentRef<EpicGraphManagerComponent>;
  let inspectFileSpy: ReturnType<typeof vi.fn>;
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
          provide: WorkbenchService,
          useValue: {
            baseRef: signal('main'),
            materializeCandidateDiff: vi.fn().mockResolvedValue([]),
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

  it('allows interactive blueprint tuning and starts zoomed out when transitioning from Approve', () => {
    componentRef.setInput('plan', samplePlan);
    componentRef.setInput('editable', true);
    fixture.detectChanges();

    expect(component.selectedPackage()?.id).toBe('wp-role-specs');

    component.onSelectPackage(samplePlan.packages[1]);
    component.onPackageUpdated({ ...samplePlan.packages[1], agentCount: 1 });
    fixture.detectChanges();

    expect(component.isModified()).toBe(true);

    const decisionSpy = vi.spyOn(component.planDecided, 'emit');
    component.reviewReason.set('1 agent is sufficient');
    component.submitDecision(true);

    expect(decisionSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        approved: true,
        reason: '1 agent is sufficient',
      })
    );

    // Transition in-place to executing (editable=false) -> stays zoomed out (focusedWaveIndex === null)
    componentRef.setInput('editable', false);
    fixture.detectChanges();
    expect(component.focusedWaveIndex()).toBeNull();
    expect(component.cameraMode()).toBe('auto');
  });

  it('starts zoomed out when opened mid-execution, animates onto active phase unless user pans, and supports ◀ / ▶ phase stepping', () => {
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

    // Starts zoomed out initially
    expect(component.focusedWaveIndex()).toBeNull();

    // After 360ms, animates zoom onto active Phase 2 (index 1)
    vi.advanceTimersByTime(400);
    fixture.detectChanges();
    expect(component.focusedWaveIndex()).toBe(1);

    // Step backward to Phase 1 via ◀
    expect(component.canStepPrevWave()).toBe(true);
    expect(component.canStepNextWave()).toBe(false);
    component.stepFocusedWave(-1);
    fixture.detectChanges();

    expect(component.focusedWaveIndex()).toBe(0);
    expect(component.cameraMode()).toBe('manual');

    // Fit All clears focusedWaveIndex
    component.fitAllWaves();
    expect(component.focusedWaveIndex()).toBeNull();
  });
});