import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { AttentionFocus } from '@org/llm-core-facade';

@Component({
  selector: 'llm-focus-hud',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './focus-hud.component.html',
  styleUrl: './focus-hud.component.scss',
})
export class FocusHudComponent {
  public readonly focus = input<AttentionFocus | null>(null);
  public readonly activeHoverTag = input<string | null>(null);

  public readonly tagHovered = output<string | null>();
  public readonly tagClicked = output<string>();
}