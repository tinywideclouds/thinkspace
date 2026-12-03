import { ComponentFixture, TestBed } from '@angular/core/testing';
import { describe, beforeEach, it, expect } from 'vitest';
import { SkeletonBlockComponent } from './skeleton-block.component';

describe('SkeletonBlockComponent', () => {
  let fixture: ComponentFixture<SkeletonBlockComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [SkeletonBlockComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(SkeletonBlockComponent);
    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('renders two pulsing placeholder skeleton cards while history loads', () => {
    const cards = (fixture.nativeElement as HTMLElement).querySelectorAll('.animate-pulse');
    expect(cards.length).toBe(2);
  });
});