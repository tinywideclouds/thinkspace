import { Component, computed, input } from '@angular/core';
import { CommonModule } from '@angular/common';
import { MessageChatItem } from '@org/llm-state-chat';
import { MarkdownComponent } from '@org/llm-ui-core';
import {
  DiagnosticNodePanel,
  ParsedWorkerProposal,
  tryParseWorkerModelJson,
} from '../../node-inspector.models';

@Component({
  selector: 'llm-model-node-panel',
  standalone: true,
  imports: [CommonModule, MarkdownComponent],
  templateUrl: './model-node-panel.component.html',
})
export class ModelNodePanelComponent implements DiagnosticNodePanel<MessageChatItem> {
  public readonly item = input.required<MessageChatItem>();
  public readonly failureTrace = input<string | null>(null);

  public parsedProposal = computed<ParsedWorkerProposal | null>(() =>
    tryParseWorkerModelJson(this.item().content)
  );
}