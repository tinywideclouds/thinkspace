import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { WorkPackage } from '@org/llm-core-facade';
import { WorkPackageInspectorComponent } from './work-package-inspector.component';

describe('WorkPackageInspectorComponent', () => {
  let component: WorkPackageInspectorComponent;
  let fixture: ComponentFixture<WorkPackageInspectorComponent>;
  let componentRef: ComponentRef<WorkPackageInspectorComponent>;

  const wp1: WorkPackage = {
    id: 'wp-1',
    title: 'Role Specs',
    instruction: 'Add ModelSpec',
    dependsOn: [],
    targetFiles: ['internal/thinkstate/config.go'],
    agentCount: 1,
    requireGate: false,
    status: 'pending',
    attempt: 0,
  };

  const wp2: WorkPackage = {
    id: 'wp-2',
    title: 'Gemini Adapter',
    instruction: 'Map thinking levels',
    dependsOn: ['wp-1'],
    targetFiles: ['internal/llm/gemini/adapter.go'],
    agentCount: 1,
    requireGate: false,
    status: 'completed',
    candidateId: 'cand-wp-2-v2',
    recoveryGuidance: 'wave_reviewer: filter part.Thought',
    attempt: 2,
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [WorkPackageInspectorComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(WorkPackageInspectorComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('emits updated WorkPackage on edits, preserves trailing newlines in targetFiles textarea while typing, and supports collapsing sections', () => {
    componentRef.setInput('item', wp2);
    componentRef.setInput('allPackages', [wp1, wp2]);
    componentRef.setInput('editable', true);
    fixture.detectChanges();

    const updateSpy = vi.spyOn(component.packageUpdated, 'emit');
    const collapseSpy = vi.spyOn(component.collapseToggled, 'emit');

    component.setAgentCount(2);
    expect(updateSpy).toHaveBeenCalledWith(expect.objectContaining({ id: 'wp-2', agentCount: 2 }));

    component.toggleRequireGate();
    expect(updateSpy).toHaveBeenCalledWith(expect.objectContaining({ id: 'wp-2', requireGate: true }));

    component.toggleDependency('wp-1');
    expect(updateSpy).toHaveBeenCalledWith(expect.objectContaining({ id: 'wp-2', dependsOn: [] }));

    // Pressing Enter in targetFiles textarea preserves trailing newline in draft even after parent echoes parsed array
    const filesTextarea = fixture.nativeElement.querySelector(
      '#wpFilesInput'
    ) as HTMLTextAreaElement;
    filesTextarea.value = 'internal/llm/gemini/adapter.go\n';
    filesTextarea.dispatchEvent(new Event('input'));
    componentRef.setInput('item', {
      ...wp2,
      targetFiles: ['internal/llm/gemini/adapter.go'],
    });
    fixture.detectChanges();
    expect(filesTextarea.value).toBe('internal/llm/gemini/adapter.go\n');

    component.toggleSection('instruction');
    fixture.detectChanges();
    expect(component.isSectionCollapsed('instruction')).toBe(true);
    expect(fixture.nativeElement.querySelector('#wpInstructionInput')).toBeNull();

    const headerCollapseBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Collapse package inspector"]'
    ) as HTMLButtonElement;
    headerCollapseBtn.click();
    expect(collapseSpy).toHaveBeenCalledTimes(1);
  });

  it('renders operational status, wave_reviewer guidance, drill-down button, and file inspection in read-only mode', () => {
    componentRef.setInput('item', wp2);
    componentRef.setInput('editable', false);
    componentRef.setInput('canOpenExecutionTrace', true);
    fixture.detectChanges();

    const traceSpy = vi.spyOn(component.openExecutionTrace, 'emit');
    const fileSpy = vi.spyOn(component.requestFileInspect, 'emit');

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('wave_reviewer: filter part.Thought');
    expect(text).toContain('candidate/cand-wp-2-v2');

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.includes('View Full Epic Execution Trace'))?.click();
    expect(traceSpy).toHaveBeenCalledWith('wp-2');

    buttons.find((b) => b.textContent?.includes('internal/llm/gemini/adapter.go'))?.click();
    expect(fileSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        path: 'internal/llm/gemini/adapter.go',
        ref: 'candidate/cand-wp-2-v2',
        candidateId: 'cand-wp-2-v2',
      })
    );
  });
});