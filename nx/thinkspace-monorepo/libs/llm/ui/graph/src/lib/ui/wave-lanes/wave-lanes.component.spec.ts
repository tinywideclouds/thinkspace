import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';
import { WaveLaneColumn, WaveLanesComponent } from './wave-lanes.component';

describe('WaveLanesComponent', () => {
  let fixture: ComponentFixture<WaveLanesComponent>;
  let componentRef: ComponentRef<WaveLanesComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [WaveLanesComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(WaveLanesComponent);
    componentRef = fixture.componentRef;
  });

  it('renders Kahn wave columns with titles, subtitles, positions, and badges', () => {
    const lanes: WaveLaneColumn[] = [
      {
        key: 'wave-0',
        title: 'Wave 1 · Contracts',
        subtitle: '1 package',
        x: 0,
        width: 320,
        badge: 'GATE',
        accent: 'amber',
      },
      {
        key: 'wave-1',
        title: 'Wave 2 · Parallel Core',
        subtitle: '3 packages',
        x: 320,
        width: 320,
        badge: '3x',
        accent: 'indigo',
      },
    ];

    componentRef.setInput('lanes', lanes);
    fixture.detectChanges();

    const columns = Array.from(
      fixture.nativeElement.querySelectorAll('.border-r.border-dashed')
    ) as HTMLElement[];
    expect(columns).toHaveLength(2);
    expect(columns[0].style.left).toBe('0px');
    expect(columns[0].style.width).toBe('320px');
    expect(columns[1].style.left).toBe('320px');

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Wave 1 · Contracts');
    expect(text).toContain('GATE');
    expect(text).toContain('Wave 2 · Parallel Core');
    expect(text).toContain('3x');
  });
});