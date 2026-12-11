import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import {
  CitationSpan,
  UrlSourceStatus,
  parseCitationsMetadata,
  parseUrlSourcesMetadata,
} from '@org/llm-core-facade';
import { MessageChatItem } from '@org/llm-state-chat';
import { MarkdownComponent } from '@org/core-ui';
import {
  DiagnosticNodePanel,
  ParsedWorkerProposal,
} from '../../node-inspector.models';
import { tryParseWorkerModelJson } from '../../node-inspector.helpers';

@Component({
  selector: 'llm-model-node-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [MarkdownComponent],
  templateUrl: './model-node-panel.component.html',
})
export class ModelNodePanelComponent implements DiagnosticNodePanel<MessageChatItem> {
  public readonly item = input.required<MessageChatItem>();
  public readonly failureTrace = input<string | null>(null);

  public parsedProposal = computed<ParsedWorkerProposal | null>(() =>
    tryParseWorkerModelJson(this.item().content)
  );

  public citations = computed<CitationSpan[]>(() =>
    parseCitationsMetadata(this.item().metadata)
  );

  public urlSources = computed<UrlSourceStatus[]>(() =>
    parseUrlSourcesMetadata(this.item().metadata)
  );
}