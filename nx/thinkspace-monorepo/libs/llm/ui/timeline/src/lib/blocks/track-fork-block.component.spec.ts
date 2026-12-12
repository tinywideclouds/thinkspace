import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { TrackForkViewModel } from '@org/llm-domain-chat';
import { TrackForkBlockComponent } from './track-fork-block.component';

describe('TrackForkBlockComponent', () => {
  let component: TrackForkBlockComponent;
  let fixture: ComponentFixture<TrackForkBlockComponent>;
  let componentRef: ComponentRef<TrackForkBlockComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [TrackForkBlockComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(TrackForkBlockComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('renders outbound forked track signpost and emits switchTrack with targetTrack', async () => {
    const switchSpy = vi.spyOn(component.switchTrack, 'emit');
    const outbound: TrackForkViewModel = {
      id: 'track-fork:ev-1',
      direction: 'outbound',
      targetTrack: 'main-01a2370e',
      currentTrack: 'main',
      forkPointId: 'm-1',
      label: 'Forked conversation track main-01a2370e',
    };

    componentRef.setInput('fork', outbound);
    await fixture.whenStable();
    fixture.detectChanges();

    const btn = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
    expect(btn.textContent).toContain('Forked track');
    expect(btn.textContent).toContain('main-01a2370e');
    expect(btn.textContent).toContain('Open →');

    btn.click();
    expect(switchSpy).toHaveBeenCalledWith('main-01a2370e');
  });

  it('renders origin portal signpost and emits switchTrack back to parent track', async () => {
    const switchSpy = vi.spyOn(component.switchTrack, 'emit');
    const origin: TrackForkViewModel = {
      id: 'track-fork:anchor-1',
      direction: 'origin',
      targetTrack: 'main',
      currentTrack: 'main-01a2370e',
      forkPointId: 'm-1',
      label: 'Branched from main',
    };

    componentRef.setInput('fork', origin);
    await fixture.whenStable();
    fixture.detectChanges();

    const btn = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
    expect(btn.textContent).toContain('Branched from main');
    expect(btn.textContent).toContain('Switch ←');

    btn.click();
    expect(switchSpy).toHaveBeenCalledWith('main');
  });
});