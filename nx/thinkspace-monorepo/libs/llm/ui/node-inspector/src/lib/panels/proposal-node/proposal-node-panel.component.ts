import { ChangeDetectionStrategy, Component, input } from '@angular/core';
import { CandidateProposalChatItem } from '@org/llm-domain-chat';
import { InspectorNodePanel } from '../../node-inspector.models';

@Component({
  selector: 'llm-proposal-node-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './proposal-node-panel.component.html',
})
export class ProposalNodePanelComponent
  implements InspectorNodePanel<CandidateProposalChatItem>
{
  public readonly item = input.required<CandidateProposalChatItem>();
}