import { ChangeDetectionStrategy, Component, input } from '@angular/core';
import { CandidateProposalChatItem } from '@org/llm-core-facade';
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