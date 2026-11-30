import { Component, input } from '@angular/core';
import { CommonModule } from '@angular/common';
import { CandidateProposalChatItem } from '@org/llm-state-chat';
import { InspectorNodePanel } from '../../node-inspector.models';

@Component({
  selector: 'llm-proposal-node-panel',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './proposal-node-panel.component.html',
})
export class ProposalNodePanelComponent
  implements InspectorNodePanel<CandidateProposalChatItem>
{
  public readonly item = input.required<CandidateProposalChatItem>();
}