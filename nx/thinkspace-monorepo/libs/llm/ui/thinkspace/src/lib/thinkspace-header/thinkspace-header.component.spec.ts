import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ThinkspaceHeaderComponent } from './thinkspace-header.component';

describe('ThinkspaceHeaderComponent', () => {
  let component: ThinkspaceHeaderComponent;
  let fixture: ComponentFixture<ThinkspaceHeaderComponent>;
  let componentRef: ComponentRef<ThinkspaceHeaderComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ThinkspaceHeaderComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ThinkspaceHeaderComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('activeSpaceLabel', 'Bronze Age Archives');
    componentRef.setInput('activeChatLabel', 'Hurrian Hymn No. 6');
    componentRef.setInput('connected', true);
    fixture.detectChanges();
  });

  it('uses a 3-column grid so the Chat/Workbench switcher stays centered, omits tag filter controls, and emits navigation & explorer events', () => {
    const host = fixture.nativeElement as HTMLElement;
    const header = host.querySelector('header') as HTMLElement;
    expect(header.className).toContain('grid-cols-[1fr_auto_1fr]');
    expect(host.textContent).not.toContain('Visual');

    const spaceSpy = vi.spyOn(component.spacePickerToggled, 'emit');
    const surfaceSpy = vi.spyOn(component.surfaceChanged, 'emit');
    const badgerSpy = vi.spyOn(component.badgerExplorerRequested, 'emit');
    const settingsSpy = vi.spyOn(component.settingsRequested, 'emit');

    (host.querySelector('button[aria-label="Switch ThinkSpace"]') as HTMLButtonElement).click();
    expect(spaceSpy).toHaveBeenCalledTimes(1);

    const wbBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Workbench')
    ) as HTMLButtonElement;
    wbBtn.click();
    expect(surfaceSpy).toHaveBeenCalledWith('workbench');

    (host.querySelector('button[aria-label="Open Badger Explorer"]') as HTMLButtonElement).click();
    expect(badgerSpy).toHaveBeenCalledTimes(1);

    (host.querySelector('button[aria-label="Open Space Settings"]') as HTMLButtonElement).click();
    expect(settingsSpy).toHaveBeenCalledTimes(1);
  });

  it('hides chat-only controls while keeping Badger Explorer & Settings visible when activeSurface is workbench', () => {
    componentRef.setInput('activeSurface', 'workbench');
    componentRef.setInput('workbenchRef', 'proposal-cand-1');
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('proposal-cand-1');
    expect(host.querySelector('button[aria-label="Enter Full Focus mode"]')).toBeNull();
    expect(host.querySelector('button[aria-label="Open Badger Explorer"]')).toBeTruthy();
  });
});