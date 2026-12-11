import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { TimelineGapItem } from '@org/llm-domain-chat';
import { TimelineGapBlockComponent } from './timeline-gap-block.component';

describe('TimelineGapBlockComponent', () => {
  let component: TimelineGapBlockComponent;
  let fixture: ComponentFixture<TimelineGapBlockComponent>;
  let componentRef: ComponentRef<TimelineGapBlockComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [TimelineGapBlockComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(TimelineGapBlockComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('renders intermediate gap label and emits loadGap when clicked', async () => {
    const gap: TimelineGapItem = {
      kind: 'timeline_gap',
      id: 'gap:ev-2:ev-10',
      afterEventId: 'ev-2',
      beforeEventId: 'ev-10',
    };
    componentRef.setInput('gap', gap);
    await fixture.whenStable();
    fixture.detectChanges();

    const emitSpy = vi.spyOn(component.loadGap, 'emit');
    const btn = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
    expect(btn.textContent).toContain('Intermediate messages hidden · Load gap');

    btn.click();
    expect(emitSpy).toHaveBeenCalledWith(gap);
  });

  it('renders trailing live-tail label when gap.isTrailing is true', async () => {
    const trailingGap: TimelineGapItem = {
      kind: 'timeline_gap',
      id: 'gap:ev-10:tail',
      afterEventId: 'ev-10',
      beforeEventId: '',
      isTrailing: true,
    };
    componentRef.setInput('gap', trailingGap);
    await fixture.whenStable();
    fixture.detectChanges();

    const btn = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
    expect(btn.textContent).toContain('Newer turns unloaded · Jump to live tail');
  });
});