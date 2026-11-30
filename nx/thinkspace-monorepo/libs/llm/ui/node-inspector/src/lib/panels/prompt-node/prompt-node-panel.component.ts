import { Component, input } from '@angular/core';
import { CommonModule } from '@angular/common';
import { MessageChatItem } from '@org/llm-state-chat';
import { InspectorNodePanel } from '../../node-inspector.models';

@Component({
  selector: 'llm-prompt-node-panel',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './prompt-node-panel.component.html',
})
export class PromptNodePanelComponent implements InspectorNodePanel<MessageChatItem> {
  public readonly item = input.required<MessageChatItem>();
}