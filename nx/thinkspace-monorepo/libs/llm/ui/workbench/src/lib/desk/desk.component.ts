import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { FileContextMetaData } from '@org/llm-domain-chat';

@Component({
  selector: 'llm-desk',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './desk.component.html',
  styleUrl: './desk.component.scss',
})
export class DeskComponent {
  public readonly items = input<FileContextMetaData[]>([]);
  public readonly fileSelected = output<string>();
}