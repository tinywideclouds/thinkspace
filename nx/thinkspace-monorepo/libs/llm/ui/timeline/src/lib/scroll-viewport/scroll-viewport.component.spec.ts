import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ChangeDetectionStrategy, Component, signal } from '@angular/core';
import { ScrollViewportComponent } from './scroll-viewport.component';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { By } from '@angular/platform-browser';

@Component({
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [ScrollViewportComponent],
  template: `
    <div style="height: 500px; width: 400px;">
      <llm-scroll-viewport
        [topContentAnchor]="mockAnchor()"
        [prefetchAnchor]="prefetchMockAnchor()"
        [initialScrollPosition]="initialPos()"
        [compactPadding]="compact()"
        (loadPreviousPage)="onLoadPrevious()">
        <div class="mock-message" style="height: 100px;">Message 1</div>
        <div class="mock-message" style="height: 100px;">Message 2</div>
      </llm-scroll-viewport>
    </div>
  `,
})
class TestHostComponent {
  public mockAnchor = signal<HTMLElement | null>(null);
  public prefetchMockAnchor = signal<HTMLElement | null>(null);
  public initialPos = signal<'bottom' | 'top'>('bottom');
  public compact = signal<boolean>(false);
  public onLoadPrevious = vi.fn();
}

describe('ScrollViewportComponent', () => {
  let hostFixture: ComponentFixture<TestHostComponent>;
  let hostComponent: TestHostComponent;
  let viewportComponent: ScrollViewportComponent;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [TestHostComponent, ScrollViewportComponent],
    }).compileComponents();

    hostFixture = TestBed.createComponent(TestHostComponent);
    hostComponent = hostFixture.componentInstance;

    const viewportDebug = hostFixture.debugElement.query(By.directive(ScrollViewportComponent));
    viewportComponent = viewportDebug.componentInstance;

    await hostFixture.whenStable();
    hostFixture.detectChanges();
  });

  it('creates the component and binds its structural sentinels in bottom auto-scroll mode', () => {
    expect(viewportComponent).toBeTruthy();
    expect(viewportComponent.containerRef()).toBeTruthy();
    expect(viewportComponent.bottomSentinelRef()).toBeTruthy();
    expect(viewportComponent.scrollState()).toBe('auto');
  });

  it('supports compactPadding and top scroll positioning for TOC drawers', () => {
    hostComponent.compact.set(true);
    hostFixture.detectChanges();

    const wrapperEl = viewportComponent.contentWrapperRef().nativeElement;
    expect(wrapperEl.className).toContain('px-3');
    expect(wrapperEl.style.maxWidth).toBe('100%');

    viewportComponent.scrollToTop('instant');
    expect(viewportComponent.scrollState()).toBe('manual');
  });
});