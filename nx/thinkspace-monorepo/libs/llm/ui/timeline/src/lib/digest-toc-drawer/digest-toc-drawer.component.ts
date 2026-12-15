import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  output,
  viewChild,
} from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { TocDigestEntry } from '@org/llm-domain-chat';
import { ScrollViewportComponent } from '../scroll-viewport/scroll-viewport.component';

export interface DigestPinChangeEvent {
  digestId: string;
  pinUI?: boolean;
  pinContext?: boolean;
}

@Component({
  selector: 'llm-digest-toc-drawer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [NgTemplateOutlet, ScrollViewportComponent],
  host: { class: 'block h-full' },
  templateUrl: './digest-toc-drawer.component.html',
})
export class DigestTocDrawerComponent {
  private hostEl = inject(ElementRef<HTMLElement>);

  public viewport = viewChild<ScrollViewportComponent>('tocViewport');

  public isOpen = input<boolean>(false);
  /** When true, renders purely as an inner panel inside <ui-left-drawer> without its own outer <aside> */
  public embedded = input<boolean>(false);
  public followHud = input<boolean>(true);
  public pinnedEntries = input<TocDigestEntry[]>([]);
  public primaryEntries = input<TocDigestEntry[]>([]);
  public otherEntries = input<TocDigestEntry[]>([]);
  public hasMoreDigests = input<boolean>(false);
  public isLoadingMore = input<boolean>(false);

  public openToggled = output<void>();
  public followHudToggled = output<void>();
  public headingClicked = output<string>();
  public jumpToDigestRequested = output<string>();
  public tagClicked = output<string>();
  public pinChanged = output<DigestPinChangeEvent>();
  public loadPreviousDigests = output<void>();

  public totalCount = computed<number>(
    () =>
      this.pinnedEntries().length +
      this.primaryEntries().length +
      this.otherEntries().length
  );

  private prependSnapshot: { scrollHeight: number; scrollTop: number } | null = null;
  private wasOpen = false;

  constructor() {
    effect(() => {
      const openNow = this.embedded() || this.isOpen();
      const vp = this.viewport();
      if (openNow && !this.wasOpen && vp) {
        queueMicrotask(() => vp.scrollToBottom('instant'));
      }
      this.wasOpen = openNow;
    });

    effect(() => {
      const count = this.totalCount();
      const loading = this.isLoadingMore();
      const vp = this.viewport();
      if (!loading && this.prependSnapshot && vp && count > 0) {
        const snap = this.prependSnapshot;
        this.prependSnapshot = null;
        queueMicrotask(() => {
          const el = vp.containerRef().nativeElement;
          const heightDelta = el.scrollHeight - snap.scrollHeight;
          if (heightDelta > 0) {
            el.scrollTop = snap.scrollTop + heightDelta;
          }
        });
      }
    });
  }

  public getPanelWidth(): number {
    const aside = this.hostEl.nativeElement.querySelector('aside') as HTMLElement | null;
    return aside?.offsetWidth || this.hostEl.nativeElement.offsetWidth || 0;
  }

  public onLoadOlderClick(): void {
    const vp = this.viewport();
    if (vp) {
      const el = vp.containerRef().nativeElement;
      this.prependSnapshot = {
        scrollHeight: el.scrollHeight,
        scrollTop: el.scrollTop,
      };
      vp.scrollState.set('manual');
    }
    this.loadPreviousDigests.emit();
  }

  public onViewportContentGrowth(): void {
    if (this.prependSnapshot || this.isLoadingMore()) {
      return;
    }
    const vp = this.viewport();
    if (vp && vp.scrollState() === 'auto') {
      vp.scrollToBottom('instant');
    }
  }

  public onDigestBodyClick(entry: TocDigestEntry): void {
    if (entry.digest.summarizedEvents.length === 0) return;
    this.jumpToDigestRequested.emit(entry.digest.id);
  }

  public onTagClick(event: Event, tag: string): void {
    event.stopPropagation();
    this.tagClicked.emit(tag);
  }

  public onPinUiClick(event: Event, entry: TocDigestEntry): void {
    event.stopPropagation();
    this.pinChanged.emit({
      digestId: entry.digest.id,
      pinUI: !entry.pinnedUI,
    });
  }

  public onPinContextClick(event: Event, entry: TocDigestEntry): void {
    event.stopPropagation();
    this.pinChanged.emit({
      digestId: entry.digest.id,
      pinContext: !entry.pinnedContext,
    });
  }
}