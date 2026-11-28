import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef, signal } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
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

  it('allows interactive blueprint tuning (agentCount, Reset, and Approve & Launch) in editable mode', () => {
    componentRef.setInput('plan', samplePlan);
    componentRef.setInput('editable', true);
    fixture.detectChanges();

    expect(component.selectedPackage()?.id).toBe('wp-role-specs');
    expect(component.isModified()).toBe(false);

    // Select wp-assembler and tune agentCount from 2 -> 1
    component.onSelectPackage(samplePlan.packages[1]);
    component.onPackageUpdated({ ...samplePlan.packages[1], agentCount: 1 });
    fixture.detectChanges();

    expect(component.isModified()).toBe(true);
    expect(component.workingPlan().packages[1].agentCount).toBe(1);

    const decisionSpy = vi.spyOn(component.planDecided, 'emit');
    component.reviewReason.set('1 agent is sufficient');
    component.submitDecision(true);

    expect(decisionSpy).toHaveBeenCalledWith({
      approved: true,
      tunedPlan: expect.objectContaining({
        packages: [
          expect.objectContaining({ id: 'wp-role-specs', agentCount: 1 }),
          expect.objectContaining({ id: 'wp-assembler', agentCount: 1 }),
        ],
      }),
      reason: '1 agent is sufficient',
    });
  });

  it('renders live operational progress, opens FileViewer on target file click, and emits openExecutionTrace', async () => {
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

    expect(component.completedCount()).toBe(1);
    expect(fixture.nativeElement.textContent).toContain('1/2 merged');

    const traceSpy = vi.spyOn(component.openExecutionTrace, 'emit');
    const traceBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b: any) => b.textContent?.includes('Execution Trace')) as HTMLButtonElement;
    traceBtn.click();
    expect(traceSpy).toHaveBeenCalledWith('epic-0017-guided');

    // Click completed wp-role-specs and inspect its target file
    component.onSelectPackage(runningPlan.packages[0]);
    fixture.detectChanges();

    await component.onInspectFile({
      path: 'internal/thinkstate/config.go',
      status: 'modified',
      ref: 'candidate/cand-wp-role-specs-v1',
      candidateId: 'cand-wp-role-specs-v1',
    });
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('llm-file-viewer')).toBeTruthy();
    expect(inspectFileSpy).toHaveBeenCalledWith(
      'internal/thinkstate/config.go',
      'candidate/cand-wp-role-specs-v1',
      'main'
    );
  });
});