import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { FileChangeRecord } from '@org/core-file-utils';
import { WorkbenchHistoryComponent } from './workbench-history.component';
import { WorkbenchHistoryEntry } from './workbench-history.models';

describe('WorkbenchHistoryComponent', () => {
  let component: WorkbenchHistoryComponent;
  let fixture: ComponentFixture<WorkbenchHistoryComponent>;
  let componentRef: ComponentRef<WorkbenchHistoryComponent>;

  const sampleEntry: WorkbenchHistoryEntry = {
    candidateId: 'cand-shuruppak',
    ref: 'proposal-cand-shuruppak',
    status: 'accepted',
    title: 'Instructions of Shuruppak 3-Part Edition',
    explanation: 'Accepted via roster review',
    timestampLabel: '7 Dec, 09:30',
    alternatives: [
      {
        candidateId: 'cand-alt-1',
        ref: 'proposal-cand-alt-1',
        label: 'agent-1',
        explanation: 'Superseded by synthesis',
      },
    ],
  };

  const sampleFiles: FileChangeRecord[] = [
    {
      path: 'sumerian/Illa/Shuruppak/part-1.md',
      status: 'added',
      blocks: [],
      additions: 201,
      deletions: 0,
    },
    {
      path: 'sumerian/Illa/Shuruppak/part-2.md',
      status: 'added',
      blocks: [],
      additions: 150,
      deletions: 0,
    },
    {
      path: 'sumerian/Illa/Shuruppak/part-3.md',
      status: 'added',
      blocks: [],
      additions: 166,
      deletions: 0,
    },
  ];

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [WorkbenchHistoryComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(WorkbenchHistoryComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('opens the icon-only options popover and emits includeRejectedToggled', () => {
    const toggleSpy = vi.spyOn(component.includeRejectedToggled, 'emit');
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('[role="menu"]')).toBeNull();

    const optionsBtn = host.querySelector('button[aria-label="History options"]') as HTMLButtonElement;
    optionsBtn.click();
    fixture.detectChanges();

    const menu = host.querySelector('[role="menu"]') as HTMLElement;
    expect(menu).toBeTruthy();
    expect(menu.textContent).toContain('Show rejected');

    const checkbox = menu.querySelector('input[type="checkbox"]') as HTMLInputElement;
    checkbox.dispatchEvent(new Event('change'));
    expect(toggleSpy).toHaveBeenCalledTimes(1);
  });

  it('renders expanded batch files, nested Other approaches, and emits fileSelected and alternativeToggled', () => {
    const fileSpy = vi.spyOn(component.fileSelected, 'emit');
    const altSpy = vi.spyOn(component.alternativeToggled, 'emit');

    const altFiles: FileChangeRecord[] = [
      {
        path: 'sumerian/Illa/Shuruppak/draft.md',
        status: 'added',
        blocks: [],
        additions: 90,
        deletions: 0,
      },
    ];

    componentRef.setInput('entries', [sampleEntry]);
    componentRef.setInput('expandedRef', sampleEntry.ref);
    componentRef.setInput(
      'filesByRef',
      new Map([
        [sampleEntry.ref, sampleFiles],
        ['proposal-cand-alt-1', altFiles],
      ])
    );
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('part-3.md');
    expect(host.textContent).toContain('Other approaches (1)');

    const altBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('agent-1')
    ) as HTMLButtonElement;
    altBtn.click();
    fixture.detectChanges();

    expect(altSpy).toHaveBeenCalledWith('proposal-cand-alt-1');
    expect(host.textContent).toContain('draft.md');

    const draftBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('draft.md')
    ) as HTMLButtonElement;
    draftBtn.click();
    expect(fileSpy).toHaveBeenCalledWith({
      path: 'sumerian/Illa/Shuruppak/draft.md',
      ref: 'proposal-cand-alt-1',
    });
  });
});