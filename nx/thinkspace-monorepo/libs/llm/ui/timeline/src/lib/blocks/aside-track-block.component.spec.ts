import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { AsideTrackViewModel, ChatItem, Turn } from '@org/llm-domain-chat';
import { AsideTrackBlockComponent } from './aside-track-block.component';

describe('AsideTrackBlockComponent', () => {
  let component: AsideTrackBlockComponent;
  let fixture: ComponentFixture<AsideTrackBlockComponent>;
  let componentRef: ComponentRef<AsideTrackBlockComponent>;

  const makeTurn = (id: string, promptText: string, replyText?: string): Turn => {
    const ts = Temporal.Now.instant();
    const leader: ChatItem = {
      id: `${id}-p`,
      type: 'prompt',
      content: promptText,
      timestamp: ts,
      tombstoned: false,
    };
    const blocks: ChatItem[] = replyText
      ? [
          {
            id: `${id}-m`,
            type: 'model',
            content: replyText,
            timestamp: ts,
            tombstoned: false,
          },
        ]
      : [];
    return { id, leader, blocks, tags: [] };
  };

  const makeTrack = (overrides: Partial<AsideTrackViewModel> = {}): AsideTrackViewModel => ({
    id: 'aside-track:aside-0195',
    asideBranch: 'aside-0195',
    forkPointId: 'ev-1',
    asideTurns: [makeTurn('a1', 'What was the modern name for Nimrud?', 'Kalhu.')],
    parallelMainTurns: [],
    isMainRunningHere: false,
    mainActivityLabel: null,
    isAsideRunning: false,
    asideActivityLabel: null,
    asideError: null,
    isRejoining: false,
    expanded: false,
    resolution: 'ignored',
    createdDuringMainTurn: false,
    summaryText: '',
    ...overrides,
  });

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [AsideTrackBlockComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(AsideTrackBlockComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('renders collapsed aside pill with turn count, status badge, and preview label, and emits switchToAside', async () => {
    const switchSpy = vi.spyOn(component.switchToAside, 'emit');

    componentRef.setInput(
      'track',
      makeTrack({
        expanded: false,
        resolution: 'aside_digest',
        summaryText: 'Distilled Nimrud geography note',
        parallelMainTurns: [makeTurn('m1', 'Main prompt', 'Main reply')],
      })
    );
    await fixture.whenStable();
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('1 turn');
    expect(host.textContent).toContain('Digest');
    expect(host.textContent).toContain('Distilled Nimrud geography note');
    expect(host.textContent).toContain('Main prompt');

    const pillBtn = host.querySelector('button[aria-expanded="false"]') as HTMLButtonElement;
    pillBtn.click();
    expect(switchSpy).toHaveBeenCalledWith('aside-0195');
  });

  it('keeps parallelMainTurns visible in the DOM even when the aside lane is expanded', async () => {
    componentRef.setInput(
      'track',
      makeTrack({
        expanded: true,
        isMainRunningHere: true,
        parallelMainTurns: [
          makeTurn('m-new', 'Newly submitted main prompt while aside was expanded'),
        ],
      })
    );
    await fixture.whenStable();
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Newly submitted main prompt while aside was expanded');
    expect(host.textContent).toContain('Main · Thinking…');
  });

  it('renders lazy-load indicator when expanded with empty turns and isLoadingSubGraph is true', async () => {
    componentRef.setInput(
      'track',
      makeTrack({
        expanded: true,
        asideTurns: [],
        isLoadingSubGraph: true,
      })
    );
    await fixture.whenStable();
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Loading aside turns...');
    expect(host.textContent).not.toContain('Aside lane open');
  });

  it('renders expanded aside lane, disables promotion while main turn is running, and emits promoteAside, cancelAsideRequested, and switchToMain', async () => {
    const foldSpy = vi.spyOn(component.switchToMain, 'emit');
    const promoteSpy = vi.spyOn(component.promoteAside, 'emit');
    const cancelSpy = vi.spyOn(component.cancelAsideRequested, 'emit');

    componentRef.setInput(
      'track',
      makeTrack({
        expanded: true,
        isMainRunningHere: true,
        mainActivityLabel: 'Synthesizing...',
        isAsideRunning: true,
        asideActivityLabel: 'Checking Ugarit tablets...',
        asideError: 'Transient timeout warning',
      })
    );
    await fixture.whenStable();
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Checking Ugarit tablets...');
    expect(host.textContent).toContain('Transient timeout warning');
    expect(host.textContent).toContain('Main · Thinking…');

    const buttons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];
    const stopBtn = buttons.find((b) => b.textContent?.trim() === 'Stop') as HTMLButtonElement;
    stopBtn.click();
    expect(cancelSpy).toHaveBeenCalledWith('aside-0195');

    const digestBtnBlocked = buttons.find((b) =>
      b.textContent?.includes('+ Use Digest')
    ) as HTMLButtonElement;
    expect(digestBtnBlocked.disabled).toBe(true);

    componentRef.setInput(
      'track',
      makeTrack({
        expanded: true,
        isMainRunningHere: false,
        isAsideRunning: false,
      })
    );
    fixture.detectChanges();

    const unlockedButtons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];
    const digestBtn = unlockedButtons.find((b) =>
      b.textContent?.includes('+ Use Digest')
    ) as HTMLButtonElement;
    const spliceBtn = unlockedButtons.find((b) =>
      b.textContent?.includes('+ Keep Context')
    ) as HTMLButtonElement;
    const foldBtn = unlockedButtons.find((b) =>
      b.textContent?.includes('Fold Aside')
    ) as HTMLButtonElement;

    expect(digestBtn.disabled).toBe(false);
    digestBtn.click();
    expect(promoteSpy).toHaveBeenCalledWith({
      asideBranch: 'aside-0195',
      mode: 'aside_digest',
    });

    spliceBtn.click();
    expect(promoteSpy).toHaveBeenCalledWith({
      asideBranch: 'aside-0195',
      mode: 'splice',
    });

    foldBtn.click();
    expect(foldSpy).toHaveBeenCalledWith('aside-0195');
  });
});