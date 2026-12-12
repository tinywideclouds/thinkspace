import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  linkedSignal,
  output,
} from '@angular/core';
import {
  AgentRecord,
  EpicGraphPlan,
  FlowExecutionGraphEvent,
  TraceStep,
  parseVerificationTrace,
} from '@org/llm-domain-chat';
import { FileChangeSummary } from '@org/llm-domain-workbench';

export interface FlowInspectorItemView {
  id: string;
  type: 'flow_execution';
  timestamp: Temporal.Instant;
  tombstoned: boolean;
  tags?: string[];
  metadata?: Record<string, string>;
  edges?: Record<string, string>;
  content: string;
  flowId: string;
  taskId: string;
  task: string;
  status: FlowExecutionGraphEvent['status'];
  error: string;
  agents: AgentRecord[];
  epicPlan?: EpicGraphPlan;
}

@Component({
  selector: 'llm-flow-inspector',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './flow-inspector.component.html',
  host: {
    '(document:keydown.escape)': 'onEscape($event)',
  },
})
export class FlowInspectorComponent {
  public flowItem = input.required<FlowInspectorItemView>();
  public inspectorClosed = output<void>();

  public selectedAgentId = linkedSignal<FlowInspectorItemView, string | null>({
    source: this.flowItem,
    computation: (item, previous) => {
      const agents = item?.agents ?? [];
      if (agents.length === 0) {
        return null;
      }
      if (previous?.value && agents.some((a) => a.agentId === previous.value)) {
        return previous.value;
      }
      return agents[0].agentId;
    },
  });

  public activeAgent = computed<AgentRecord | null>(() => {
    const item = this.flowItem();
    const id = this.selectedAgentId();
    if (!item || !item.agents || !id) return null;
    return item.agents.find((agent) => agent.agentId === id) || null;
  });

  public activeAgentFiles = computed<FileChangeSummary[]>(() => {
    return this.activeAgent()?.files ?? [];
  });

  public parsedTraceSteps = computed<TraceStep[]>(() => {
    const agent = this.activeAgent();
    if (!agent || !agent.verificationTrace) return [];
    return parseVerificationTrace(agent.verificationTrace);
  });

  public onEscape(event?: Event): void {
    if (event?.defaultPrevented) return;
    event?.preventDefault();
    event?.stopPropagation();
    this.inspectorClosed.emit();
  }
}