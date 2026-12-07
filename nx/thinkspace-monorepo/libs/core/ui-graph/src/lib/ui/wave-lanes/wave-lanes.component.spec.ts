import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { WaveLaneColumn, WaveLanesComponent } from './wave-lanes.component';

describe('WaveLanesComponent', () => {
  let component: WaveLanesComponent;
  let fixture: ComponentFixture<WaveLanesComponent>;
  let componentRef: ComponentRef<WaveLanesComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [WaveLanesComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(WaveLanesComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('renders Kahn wave columns with operational statuses and emits laneSelected when a phase header is clicked', () => {
    const lanes: WaveLaneColumn[] = [
      {
        key: 'wave-0',
        index: 0,
        title: 'Phase 1',
        subtitle: '1 package',
        x: 0,
        width: 348,
        badge: 'Done',
        status: 'done',
      },
      {
        key: 'wave-1',
        index: 1,
        title: 'Phase 2',
        subtitle: '3 parallel packages',
        x: 348,
        width: 348,
        badge: 'Has Issue',
        status: 'has_issue',
        isFocused: true,
      },
    ];

    componentRef.setInput('lanes', lanes);
    fixture.detectChanges();

    const selectSpy = vi.spyOn(component.laneSelected, 'emit');
    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button'),
    ) as HTMLButtonElement[];

    expect(buttons).toHaveLength(2);
    expect(fixture.nativeElement.textContent).toContain('Done');
    expect(fixture.nativeElement.textContent).toContain('Has Issue');

    buttons[1].click();
    expect(selectSpy).toHaveBeenCalledWith(1);
  });
});
