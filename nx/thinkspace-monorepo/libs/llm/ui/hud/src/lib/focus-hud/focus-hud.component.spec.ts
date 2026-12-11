import { ComponentFixture, TestBed } from '@angular/core/testing';
import { FocusHudComponent } from './focus-hud.component';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { AttentionFocus } from '@org/llm-core-facade';

describe('FocusHudComponent', () => {
  let component: FocusHudComponent;
  let fixture: ComponentFixture<FocusHudComponent>;
  let componentRef: ComponentRef<FocusHudComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [FocusHudComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(FocusHudComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    const mockFocus: AttentionFocus = {
      primaryFocus: ['architecture'],
      relatedContext: ['auth'],
      dormantLenses: ['database'],
    };

    componentRef.setInput('focus', mockFocus);
    componentRef.setInput('activeHoverTag', null);
    fixture.detectChanges();
  });

  it('renders accessible tag buttons for primaryFocus and relatedContext', () => {
    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];
    expect(buttons.map((b) => b.textContent?.trim())).toEqual(['#architecture', '#auth']);
  });

  it('emits tagHovered on mouseenter/mouseleave and tagClicked on button click', () => {
    const hoverSpy = vi.spyOn(component.tagHovered, 'emit');
    const clickSpy = vi.spyOn(component.tagClicked, 'emit');

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons[1].dispatchEvent(new MouseEvent('mouseenter'));
    expect(hoverSpy).toHaveBeenCalledWith('auth');

    buttons[1].dispatchEvent(new MouseEvent('mouseleave'));
    expect(hoverSpy).toHaveBeenCalledWith(null);

    buttons[0].click();
    expect(clickSpy).toHaveBeenCalledWith('architecture');
  });
});