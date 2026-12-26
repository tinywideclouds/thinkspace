import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ChatWelcomeGuideComponent } from './chat-welcome-guide.component';

describe('ChatWelcomeGuideComponent', () => {
  let component: ChatWelcomeGuideComponent;
  let fixture: ComponentFixture<ChatWelcomeGuideComponent>;
  let componentRef: ComponentRef<ChatWelcomeGuideComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatWelcomeGuideComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatWelcomeGuideComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('spaceName', 'Bronze Age Notes');
    componentRef.setInput('chatName', 'thoughts');
    componentRef.setInput('thinkState', 'concept');
    componentRef.setInput('sourceRoot', 'main');
    fixture.detectChanges();
  });

  it('renders full workspace, flow, slash, and bang command guide with close button and permanent hide action', () => {
    const dismissSpy = vi.spyOn(component.dismissed, 'emit');
    const dontShowSpy = vi.spyOn(component.dontShowAgain, 'emit');
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('Welcome to Bronze Age Notes');
    expect(host.textContent).toContain('concept · main');
    expect(host.textContent).toContain('Flows, Operation Graphs & Decision Gates');
    expect(host.textContent).toContain('/architect');
    expect(host.textContent).toContain('!f');

    const closeBtn = host.querySelector('button[aria-label="Close guide"]') as HTMLButtonElement;
    expect(closeBtn).toBeTruthy();
    closeBtn.click();
    expect(dismissSpy).toHaveBeenCalledTimes(1);

    const hideBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes("Don't show automatically on new ThinkSpaces")
    ) as HTMLButtonElement;
    expect(hideBtn).toBeTruthy();
    hideBtn.click();
    expect(dontShowSpy).toHaveBeenCalledTimes(1);
  });

  it('renders compact quick-reference strip in minimal mode and reopens the full guide on demand', () => {
    const showGuideSpy = vi.spyOn(component.showGuideRequested, 'emit');
    componentRef.setInput('mode', 'minimal');
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('thoughts');
    expect(host.textContent).toContain('concept · main');
    expect(host.textContent).toContain('!f');
    expect(host.querySelector('button[aria-label="Close guide"]')).toBeNull();

    const helpBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Open Full Chat & Flow Guide')
    ) as HTMLButtonElement;
    expect(helpBtn).toBeTruthy();
    helpBtn.click();
    expect(showGuideSpy).toHaveBeenCalledTimes(1);
  });
});