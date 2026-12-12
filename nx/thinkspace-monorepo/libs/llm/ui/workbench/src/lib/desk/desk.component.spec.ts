import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { FileContextMetaData } from '@org/llm-domain-chat';
import { DeskComponent } from './desk.component';

describe('DeskComponent', () => {
  let component: DeskComponent;
  let fixture: ComponentFixture<DeskComponent>;
  let componentRef: ComponentRef<DeskComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [DeskComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(DeskComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    const mockItems: FileContextMetaData[] = [
      { path: 'src/main.ts', level: 'structural', tokenCount: 150 },
    ];

    componentRef.setInput('items', mockItems);
    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('renders accessible file buttons and emits fileSelected on click', () => {
    const spy = vi.spyOn(component.fileSelected, 'emit');
    const btn = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
    expect(btn).toBeTruthy();
    expect(btn.textContent).toContain('src/main.ts');

    btn.click();
    expect(spy).toHaveBeenCalledWith('src/main.ts');
  });
});