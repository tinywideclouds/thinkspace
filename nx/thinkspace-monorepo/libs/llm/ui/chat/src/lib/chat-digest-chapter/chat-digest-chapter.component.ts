import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { DigestMeta } from '@org/llm-core-facade';

@Component({
  selector: 'llm-chat-digest-chapter',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-digest-chapter.component.html',
})
export class ChatDigestChapterComponent {
  public digest = input.required<DigestMeta>();
  public chapterNumber = input<number | null>(null);
  public expanded = input<boolean>(false);
  public loading = input<boolean>(false);

  public toggled = output<string>();
  public tagClicked = output<string>();

  public turnCount = computed<number>(
    () => this.digest().summarizedEvents?.length ?? 0
  );

  public canExpand = computed<boolean>(() => this.turnCount() > 0);

  public onToggle(): void {
    if (!this.canExpand()) {
      return;
    }
    this.toggled.emit(this.digest().id);
  }

  public onTagClick(event: Event, tag: string): void {
    event.stopPropagation();
    this.tagClicked.emit(tag);
  }
}