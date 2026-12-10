import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { TagRibbonComponent } from './tag-ribbon.component';
import { describe, beforeEach, it, expect } from 'vitest';

describe('TagRibbonComponent', () => {
  let component: TagRibbonComponent;
  let fixture: ComponentFixture<TagRibbonComponent>;
  let componentRef: ComponentRef<TagRibbonComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [TagRibbonComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(TagRibbonComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('tags', ['architecture', 'database']);

    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('creates the component', () => {
    expect(component).toBeTruthy();
  });

  it('deterministically generates color classes for tags', () => {
    const colors = component.ribbonColors();
    expect(colors.length).toBe(2);

    componentRef.setInput('tags', ['architecture', 'database']);
    fixture.detectChanges();

    expect(component.ribbonColors()).toEqual(colors);
  });

  it('renders a visual stripe for each tag', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    const stripes = compiled.querySelectorAll('.h-full.flex-1.rounded-full');

    expect(stripes.length).toBe(2);
  });

  it('handles empty tags safely', () => {
    componentRef.setInput('tags', []);
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    const stripes = compiled.querySelectorAll('.h-full.flex-1.rounded-full');

    expect(component.ribbonColors().length).toBe(0);
    expect(stripes.length).toBe(0);
  });
});