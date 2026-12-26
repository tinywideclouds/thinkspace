import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { WorkbenchEmptyGuideComponent } from './workbench-empty-guide.component';

describe('WorkbenchEmptyGuideComponent', () => {
  let component: WorkbenchEmptyGuideComponent;
  let fixture: ComponentFixture<WorkbenchEmptyGuideComponent>;
  let componentRef: ComponentRef<WorkbenchEmptyGuideComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [WorkbenchEmptyGuideComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(WorkbenchEmptyGuideComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('spaceName', 'Early Mediterranean');
    componentRef.setInput('sourceRoot', 'main');
    componentRef.setInput('activeRef', 'main');
    fixture.detectChanges();
  });

  it('renders full empty-workbench guide with close button, action buttons, optional clone slot, and permanent hide action', () => {
    const dismissSpy = vi.spyOn(component.dismissed, 'emit');
    const chatSpy = vi.spyOn(component.goToChatRequested, 'emit');
    const orgSpy = vi.spyOn(component.organizeRequested, 'emit');
    const cloneSpy = vi.spyOn(component.cloneRepoRequested, 'emit');
    const hideSpy = vi.spyOn(component.dontShowAgain, 'emit');

    componentRef.setInput('showCloneAction', true);
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('No files in Early Mediterranean yet');
    expect(host.textContent).toContain('main · main');
    expect(host.textContent).toContain('Safe Candidate Branches & Diffs');

    (host.querySelector('button[aria-label="Close workbench guide"]') as HTMLButtonElement).click();
    expect(dismissSpy).toHaveBeenCalledTimes(1);

    const buttons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.includes('Ask Chat to Create Files'))?.click();
    expect(chatSpy).toHaveBeenCalledTimes(1);

    buttons.find((b) => b.textContent?.includes('Organize Roots'))?.click();
    expect(orgSpy).toHaveBeenCalledTimes(1);

    buttons.find((b) => b.textContent?.includes('Clone Git Repository'))?.click();
    expect(cloneSpy).toHaveBeenCalledTimes(1);

    buttons.find((b) => b.textContent?.includes("Don't show automatically"))?.click();
    expect(hideSpy).toHaveBeenCalledTimes(1);
  });

  it('renders minimal empty-root state and emits showGuideRequested on demand', () => {
    const showSpy = vi.spyOn(component.showGuideRequested, 'emit');
    componentRef.setInput('mode', 'minimal');
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('button[aria-label="Close workbench guide"]')).toBeNull();
    expect(host.textContent).toContain('No files in this root yet');

    const helpBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('How Workbench works')
    ) as HTMLButtonElement;
    expect(helpBtn).toBeTruthy();
    helpBtn.click();
    expect(showSpy).toHaveBeenCalledTimes(1);
  });
});