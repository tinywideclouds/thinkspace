import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  input,
  output,
  signal,
  untracked,
} from '@angular/core';
import {
  TraceStep,
  extractAttemptPrefix,
  hasStructuredTrace,
  parseVerificationTrace,
} from '@org/llm-domain-chat';

export interface FlowTrackerLogItem {
  id: string;
  timestamp: number;
  level: string;
  message: string;
}

export interface FlowTrackerTimelineEntry {
  id: string;
  timestamp: number;
  message: string;
  isError: boolean;
}

export interface FlowTrackerAgentView {
  agentId: string;
  agentIndex: number;
  instruction: string;
  status: string;
  attempt: number;
  trace: string;
  passed: boolean;
  timeline: FlowTrackerTimelineEntry[];
}

export interface FlowTrackerFlowView {
  flowId: string;
  taskId: string;
  agentCount: number;
  completedCount: number;
  status: 'running' | 'completed';
  agents: ReadonlyMap<string, FlowTrackerAgentView>;
}

interface EnrichedTimelineEntry extends FlowTrackerTimelineEntry {
  timeLabel: string;
  isStructuredError: boolean;
  attemptPrefix: string;
  steps: TraceStep[];
}

interface EnrichedAgentView extends FlowTrackerAgentView {
  tabKey: string;
  formattedStatus: string;
}

function formatTimeHHMMSS(epochMs: number): string {
  const date = new Date(epochMs);
  const hh = String(date.getHours()).padStart(2, '0');
  const mm = String(date.getMinutes()).padStart(2, '0');
  const ss = String(date.getSeconds()).padStart(2, '0');
  return `${hh}:${mm}:${ss}`;
}

@Component({
  selector: 'llm-flow-tracker',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './flow-tracker.component.html',
})
export class FlowTrackerComponent {
  public systemLogs = input.required<FlowTrackerLogItem[]>();
  public flows = input.required<ReadonlyMap<string, FlowTrackerFlowView>>();
  public retainLogs = input.required<boolean>();

  public toggleRetainLogs = output<void>();
  public manualClearLogs = output<void>();

  public activeTab = signal<string>('manager');

  constructor() {
    effect(() => {
      const tab = this.activeTab();
      const agent = this.activeAgentData();
      if (tab !== 'manager' && !agent) {
        untracked(() => this.activeTab.set('manager'));
      }
    });
  }

  public formattedSystemLogs = computed(() =>
    this.systemLogs().map((log) => ({
      ...log,
      timeLabel: formatTimeHHMMSS(log.timestamp),
    }))
  );

  public flowsArray = computed(() => {
    return Array.from(this.flows().values())
      .map((flow) => ({
        ...flow,
        agentsArray: Array.from(flow.agents.values())
          .sort((a, b) => a.agentIndex - b.agentIndex)
          .map(
            (agent): EnrichedAgentView => ({
              ...agent,
              tabKey: `${flow.flowId}::${agent.agentId}`,
              formattedStatus: agent.status.split('_').join(' '),
            })
          ),
      }))
      .sort(
        (a, b) =>
          (a.status === 'running' ? 0 : 1) - (b.status === 'running' ? 0 : 1)
      );
  });

  public activeAgentData = computed(() => {
    const targetKey = this.activeTab();
    if (targetKey === 'manager') return null;

    for (const flow of this.flowsArray()) {
      const found = flow.agentsArray.find(
        (a) => a.tabKey === targetKey || a.agentId === targetKey
      );
      if (found) {
        const enrichedTimeline: EnrichedTimelineEntry[] = found.timeline.map(
          (entry) => {
            const structured = entry.isError && hasStructuredTrace(entry.message);
            return {
              ...entry,
              timeLabel: formatTimeHHMMSS(entry.timestamp),
              isStructuredError: structured,
              attemptPrefix: structured ? extractAttemptPrefix(entry.message) : '',
              steps: structured ? parseVerificationTrace(entry.message) : [],
            };
          }
        );
        return {
          ...found,
          enrichedTimeline,
        };
      }
    }
    return null;
  });
}