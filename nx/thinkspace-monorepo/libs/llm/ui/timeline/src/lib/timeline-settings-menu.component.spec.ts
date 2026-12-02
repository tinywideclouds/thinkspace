import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { TimelineSettingsMenuComponent } from './timeline-settings-menu.component';
import { describe, beforeEach, it, expect, vi } from 'vitest';

describe('TimelineSettingsMenuComponent', () => {
  let component: TimelineSettingsMenuComponent;
  let fixture: ComponentFixture<TimelineSettingsMenuComponent>;
  let componentRef: ComponentRef<TimelineSettingsMenuComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [TimelineSettingsMenuComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(TimelineSettingsMenuComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('fontScale', 100);
    componentRef.setInput('minScale', 80);
    componentRef.setInput('maxScale', 150);

    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('should toggle the dropdown menu when the settings button is clicked', () => {
    const trigger = fixture.nativeElement.querySelector(
      'button[aria-label="Timeline display settings"]'
    ) as HTMLButtonElement;

    expect(fixture.nativeElement.querySelector('[role="menu"]')).toBeNull();
    expect(trigger.getAttribute('aria-expanded')).toBe('false');

    trigger.click();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('[role="menu"]')).toBeTruthy();
    expect(trigger.getAttribute('aria-expanded')).toBe('true');

    trigger.click();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('[role="menu"]')).toBeNull();
  });

  it('should emit decreaseFont, resetFont, and increaseFont while keeping the menu open', () => {
    const decSpy = vi.spyOn(component.decreaseFont, 'emit');
    const resetSpy = vi.spyOn(component.resetFont, 'emit');
    const incSpy = vi.spyOn(component.increaseFont, 'emit');

    component.toggleMenu();
    fixture.detectChanges();

    const decreaseBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Decrease chat font size"]'
    ) as HTMLButtonElement;
    const resetBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Reset chat font size"]'
    ) as HTMLButtonElement;
    const increaseBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Increase chat font size"]'
    ) as HTMLButtonElement;

    decreaseBtn.click();
    resetBtn.click();
    increaseBtn.click();

    expect(decSpy).toHaveBeenCalledTimes(1);
    expect(resetSpy).toHaveBeenCalledTimes(1);
    expect(incSpy).toHaveBeenCalledTimes(1);
    expect(component.isOpen()).toBe(true);
  });

  it('should disable decrease at minScale and increase at maxScale', () => {
    component.toggleMenu();
    componentRef.setInput('fontScale', 80);
    fixture.detectChanges();

    const decreaseBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Decrease chat font size"]'
    ) as HTMLButtonElement;
    const increaseBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Increase chat font size"]'
    ) as HTMLButtonElement;

    expect(decreaseBtn.disabled).toBe(true);
    expect(increaseBtn.disabled).toBe(false);

    componentRef.setInput('fontScale', 150);
    fixture.detectChanges();

    expect(decreaseBtn.disabled).toBe(false);
    expect(increaseBtn.disabled).toBe(true);
  });

  it('should close the menu on Escape key or outside document click', () => {
    component.toggleMenu();
    fixture.detectChanges();
    expect(component.isOpen()).toBe(true);

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    fixture.detectChanges();
    expect(component.isOpen()).toBe(false);

    component.toggleMenu();
    fixture.detectChanges();
    expect(component.isOpen()).toBe(true);

    document.body.click();
    fixture.detectChanges();
    expect(component.isOpen()).toBe(false);
  });
});