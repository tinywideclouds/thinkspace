import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { FileChangeRecord } from '@org/core-file-utils';
import { WorkbenchOpenFlowsComponent } from './workbench-open-flows.component';
import { WorkbenchOpenEntry } from '../workbench-history/workbench-history.models';

describe('WorkbenchOpenFlowsComponent', () => {
  let component: WorkbenchOpenFlowsComponent;
  let fixture: ComponentFixture<WorkbenchOpenFlowsComponent>;
  let componentRef: ComponentRef<WorkbenchOpenFlowsComponent>;

  const liveEntry: WorkbenchOpenEntry = {
    candidateId: 'cand-open-1',
    ref: 'candidate/cand-open-1',
    title: 'Active Draft Review',
    explanation: 'Awaiting merge or reject decision.',
    timestampLabel: '8 Dec, 10:00',
    hasActiveReviewGate: true,
  };

  const orphanedEntry: WorkbenchOpenEntry = {
    candidateId: 'cand-orphan-1',
    ref: 'candidate/cand-orphan-1',
    title: 'Unresolved Flow Proposal',
    explanation: 'Orphaned branch — flow did not close cleanly.',
    timestampLabel: '7 Dec, 18:00',
    hasActiveReviewGate: false,
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [WorkbenchOpenFlowsComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(WorkbenchOpenFlowsComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('renders empty state when there are no open or unresolved flows', () => {
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).textContent).toContain(
      'No open or unresolved flows'
    );
  });

  it('renders Merge/Discard controls for active review gates and emits resolveRequested and fileSelected', () => {
    const resolveSpy = vi.spyOn(component.resolveRequested, 'emit');
    const fileSpy = vi.spyOn(component.fileSelected, 'emit');

    const files: FileChangeRecord[] = [
      { path: 'src/handler.go', status: 'modified', blocks: [], additions: 12, deletions: 2 },
    ];

    componentRef.setInput('entries', [liveEntry, orphanedEntry]);
    componentRef.setInput('expandedRef', liveEntry.ref);
    componentRef.setInput('filesByRef', new Map([[liveEntry.ref, files]]));
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Awaiting Review');
    expect(host.textContent).toContain('Orphaned');

    const buttons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.trim() === 'Merge')?.click();
    expect(resolveSpy).toHaveBeenCalledWith({ entry: liveEntry, accepted: true });

    buttons.find((b) => b.textContent?.trim() === 'Discard')?.click();
    expect(resolveSpy).toHaveBeenCalledWith({ entry: liveEntry, accepted: false });

    buttons.find((b) => b.textContent?.includes('src/handler.go'))?.click();
    expect(fileSpy).toHaveBeenCalledWith({
      path: 'src/handler.go',
      ref: liveEntry.ref,
    });
  });
});