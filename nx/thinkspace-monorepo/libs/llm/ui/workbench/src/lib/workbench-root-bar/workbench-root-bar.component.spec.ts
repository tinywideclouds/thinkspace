import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { WorkbenchRootBarComponent } from './workbench-root-bar.component';

describe('WorkbenchRootBarComponent', () => {
  let component: WorkbenchRootBarComponent;
  let fixture: ComponentFixture<WorkbenchRootBarComponent>;
  let componentRef: ComponentRef<WorkbenchRootBarComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [WorkbenchRootBarComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(WorkbenchRootBarComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('renders a compact label when only one root exists and switches to a select dropdown when multiple roots exist', () => {
    const rootSpy = vi.spyOn(component.rootSelected, 'emit');
    const orgSpy = vi.spyOn(component.organizeToggled, 'emit');

    componentRef.setInput('roots', [
      { id: 'main', name: 'Main Repo', runtime: 'local', thinkStates: ['golang'] },
    ]);
    componentRef.setInput('activeRootId', 'main');
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('select[aria-label="Select workbench source root"]')).toBeNull();
    expect(host.textContent).toContain('Main Repo');

    const orgBtn = host.querySelector(
      'button[aria-label="Organize workbench roots and ThinkStates"]'
    ) as HTMLButtonElement;
    orgBtn.click();
    expect(orgSpy).toHaveBeenCalledTimes(1);

    componentRef.setInput('roots', [
      { id: 'main', name: 'Go Backend', runtime: 'local', thinkStates: ['golang'] },
      { id: 'ng-ui', name: 'Angular UI', runtime: 'container', thinkStates: ['typescript'] },
    ]);
    fixture.detectChanges();

    const selectEl = host.querySelector(
      'select[aria-label="Select workbench source root"]'
    ) as HTMLSelectElement;
    expect(selectEl).toBeTruthy();
    selectEl.value = 'ng-ui';
    selectEl.dispatchEvent(new Event('change'));
    expect(rootSpy).toHaveBeenCalledWith('ng-ui');
  });
});