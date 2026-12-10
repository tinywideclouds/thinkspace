import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  viewChild,
  afterNextRender,
  inject,
  DestroyRef,
  output,
  signal,
  input,
  effect,
} from '@angular/core';

export type ScrollState = 'auto' | 'manual';
export type InitialScrollPosition = 'bottom' | 'top';

type DivElementRef = ElementRef<HTMLDivElement>;

const DEBUG_PREFETCH_CLASSES = [
  'ring-4',
  'ring-orange-500',
  'ring-dashed',
  'bg-orange-500/10',
  'relative',
];

@Component({
  selector: 'llm-scroll-viewport',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'block h-full w-full' },
  templateUrl: './scroll-viewport.component.html',
})
export class ScrollViewportComponent {
  public containerRef = viewChild.required<DivElementRef>('scrollContainer');
  public contentWrapperRef = viewChild.required<DivElementRef>('contentWrapper');
  public bottomSentinelRef = viewChild.required<DivElementRef>('bottomSentinel');

  public topContentAnchor = input<Element | null>(null);
  public prefetchAnchor = input<Element | null>(null);
  public isDebugMode = input<boolean>(false);
  /** Target reading measure in characters; scales width with --llm-font-scale */
  public maxMeasureCh = input<number>(88);
  /** Controls initial scroll position ('bottom' for chat feeds, 'top' for TOC drawers) */
  public initialScrollPosition = input<InitialScrollPosition>('bottom');
  /** Uses compact drawer padding instead of full-page reading margins */
  public compactPadding = input<boolean>(false);
  /** Dynamic left offset (px) to nudge centered content into free right-side space */
  public leftOffsetPx = input<number>(0);

  public loadPreviousPage = output<void>();
  public scrolledToBottom = output<void>();
  public contentGrowth = output<void>();
  public userScrolled = output<void>();

  public topContentVisible = signal<boolean>(false);
  public scrollState = signal<ScrollState>('auto');

  private destroyRef = inject(DestroyRef);
  private debugObserver: IntersectionObserver | null = null;
  private prefetchObserver: IntersectionObserver | null = null;
  private resizeObserver: ResizeObserver | null = null;
  private observedPrefetchElement: Element | null = null;
  private previousDebugPrefetchElement: Element | null = null;

  constructor() {
    effect(() => {
      const topAnchor = this.topContentAnchor();
      const container = this.containerRef()?.nativeElement;

      if (!container || typeof IntersectionObserver === 'undefined') return;

      if (!this.debugObserver) {
        this.debugObserver = new IntersectionObserver(
          (entries) => {
            entries.forEach((entry) => {
              if (entry.target === this.topContentAnchor()) {
                this.topContentVisible.set(entry.isIntersecting);
              }
            });
          },
          { root: container, threshold: [0, 0.1, 0.5, 0.9, 1] }
        );
      }

      this.debugObserver.disconnect();
      if (topAnchor) this.debugObserver.observe(topAnchor);
    });

    effect(() => {
      const anchor = this.prefetchAnchor();
      const debugActive = this.isDebugMode();

      if (this.previousDebugPrefetchElement && this.previousDebugPrefetchElement !== anchor) {
        this.previousDebugPrefetchElement.classList.remove(...DEBUG_PREFETCH_CLASSES);
        this.previousDebugPrefetchElement = null;
      }

      if (debugActive && anchor) {
        if (!anchor.classList.contains(DEBUG_PREFETCH_CLASSES[0])) {
          anchor.classList.add(...DEBUG_PREFETCH_CLASSES);
        }
        this.previousDebugPrefetchElement = anchor;
      } else if (!debugActive && this.previousDebugPrefetchElement) {
        this.previousDebugPrefetchElement.classList.remove(...DEBUG_PREFETCH_CLASSES);
        this.previousDebugPrefetchElement = null;
      }
    });

    effect(() => {
      const anchor = this.prefetchAnchor();
      const container = this.containerRef()?.nativeElement;

      if (!container || anchor === this.observedPrefetchElement || typeof IntersectionObserver === 'undefined') {
        return;
      }

      if (!this.prefetchObserver) {
        this.prefetchObserver = new IntersectionObserver(
          ([entry]) => {
            if (entry.isIntersecting) {
              this.loadPreviousPage.emit();
            }
          },
          { root: container, threshold: 0.1 }
        );
      }

      this.prefetchObserver.disconnect();
      this.observedPrefetchElement = anchor;
      if (anchor) {
        this.prefetchObserver.observe(anchor);
      }
    });

    afterNextRender(() => {
      if (this.initialScrollPosition() === 'top') {
        this.scrollToTop('instant');
      } else {
        this.scrollToBottom('instant');
      }
      this.setupObservers();
    });
  }

  public scrollToTop(behavior: ScrollBehavior = 'smooth'): void {
    const container = this.containerRef().nativeElement;
    container.scrollTo?.({ top: 0, behavior });
    this.scrollState.set('manual');
  }

  public scrollToBottom(behavior: ScrollBehavior = 'smooth'): void {
    const container = this.containerRef().nativeElement;
    container.scrollTo?.({ top: container.scrollHeight, behavior });
    this.scrollState.set('auto');
  }

  public scrollElementToTop(element: HTMLElement, behavior: ScrollBehavior = 'smooth'): void {
    const container = this.containerRef().nativeElement;
    container.scrollTo?.({ top: element.offsetTop, behavior });
  }

  private setupObservers(): void {
    const container = this.containerRef().nativeElement;
    const wrapper = this.contentWrapperRef().nativeElement;

    const bottomObserver =
      typeof IntersectionObserver !== 'undefined'
        ? new IntersectionObserver(
            ([entry]) => {
              if (this.initialScrollPosition() === 'top') {
                return;
              }
              if (entry.isIntersecting) {
                this.scrollState.set('auto');
                this.scrolledToBottom.emit();
              } else {
                this.scrollState.set('manual');
              }
            },
            { root: container, threshold: 0.1 }
          )
        : null;
    bottomObserver?.observe(this.bottomSentinelRef().nativeElement);

    if (typeof ResizeObserver !== 'undefined') {
      this.resizeObserver = new ResizeObserver(() => {
        this.contentGrowth.emit();
      });
      this.resizeObserver.observe(wrapper);
    }

    const onUserScrollIntent = () => {
      this.userScrolled.emit();
    };
    container.addEventListener('wheel', onUserScrollIntent, { passive: true });
    container.addEventListener('touchmove', onUserScrollIntent, { passive: true });
    container.addEventListener('pointerdown', onUserScrollIntent, { passive: true });

    this.destroyRef.onDestroy(() => {
      if (this.previousDebugPrefetchElement) {
        this.previousDebugPrefetchElement.classList.remove(...DEBUG_PREFETCH_CLASSES);
      }
      bottomObserver?.disconnect();
      this.resizeObserver?.disconnect();
      this.debugObserver?.disconnect();
      this.prefetchObserver?.disconnect();
      container.removeEventListener('wheel', onUserScrollIntent);
      container.removeEventListener('touchmove', onUserScrollIntent);
      container.removeEventListener('pointerdown', onUserScrollIntent);
    });
  }
}