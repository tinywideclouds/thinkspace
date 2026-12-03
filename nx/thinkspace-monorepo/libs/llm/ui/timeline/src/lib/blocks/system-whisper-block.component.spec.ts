import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';
import { SystemWhisperBlockComponent } from './system-whisper-block.component';

describe('SystemWhisperBlockComponent', () => {
  let fixture: ComponentFixture<SystemWhisperBlockComponent>;
  let componentRef: ComponentRef<SystemWhisperBlockComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [SystemWhisperBlockComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(SystemWhisperBlockComponent);
    componentRef = fixture.componentRef;
    componentRef.setInput('content', 'Phase 1 merged onto main');
    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('renders the system whisper content with lightning prefix', () => {
    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('⚡ Phase 1 merged onto main');
  });
});