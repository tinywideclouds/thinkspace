import { ChangeDetectionStrategy, Component, input } from '@angular/core';
import { MessageChatItem } from '@org/llm-core-facade';
import { InspectorNodePanel } from '../../node-inspector.models';

@Component({
  selector: 'llm-prompt-node-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './prompt-node-panel.component.html',
})
export class PromptNodePanelComponent implements InspectorNodePanel<MessageChatItem> {
  public readonly item = input.required<MessageChatItem>();
}