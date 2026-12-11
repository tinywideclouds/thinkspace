import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import {
  AgentRecord,
  TraceStep,
  hasStructuredTrace,
  parseVerificationTrace,
  summarizeTraceOrInstruction,
} from '@org/llm-core-facade';
import { FlowExecutionChatItem } from '@org/llm-state-chat';
import { InspectorNodePanel } from '../../node-inspector.models';

@Component({
  selector: 'llm-flow-node-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './flow-node-panel.component.html',
})
export class FlowNodePanelComponent implements InspectorNodePanel<FlowExecutionChatItem> {
  public readonly item = input.required<FlowExecutionChatItem>();
  public readonly selectedAgentId = input<string | null>(null);

  public readonly agentSelected = output<string>();

  public activeAgent = computed<AgentRecord | null>(() => {
    const agents = this.item().agents || [];
    if (agents.length === 0) return null;
    const targetId = this.selectedAgentId();
    return agents.find((a) => a.agentId === targetId) ?? agents[0];
  });

  public traceSummary = computed<string | undefined>(() => {
    const agent = this.activeAgent();
    if (!agent) return undefined;
    return summarizeTraceOrInstruction(agent.verificationTrace, agent.instruction);
  });

  public structuredSteps = computed<TraceStep[]>(() => {
    const agent = this.activeAgent();
    if (agent?.verificationTrace && hasStructuredTrace(agent.verificationTrace)) {
      return parseVerificationTrace(agent.verificationTrace);
    }
    return [];
  });
}