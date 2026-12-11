import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import {
  TraceStep,
  hasStructuredTrace,
  parseVerificationTrace,
} from '@org/llm-core-facade';
import { CandidateResolutionChatItem } from '@org/llm-state-chat';
import { DiagnosticNodePanel } from '../../node-inspector.models';

@Component({
  selector: 'llm-candidate-node-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './candidate-node-panel.component.html',
})
export class CandidateNodePanelComponent
  implements DiagnosticNodePanel<CandidateResolutionChatItem>
{
  public readonly item = input.required<CandidateResolutionChatItem>();
  public readonly failureTrace = input<string | null>(null);

  public statusSummary = computed<string>(() => {
    const cur = this.item();
    const ver =
      cur.verificationStatus === 'verified'
        ? 'VERIFIED'
        : cur.verificationStatus === 'verify_failed'
          ? 'VERIFY FAILED'
          : cur.verificationStatus === 'no_changes'
            ? 'NO CHANGES'
            : '';
    const resStatus =
      cur.resolutionStatus ||
      (cur.verificationStatus ? 'pending' : cur.accepted ? 'accepted' : 'rejected');
    const resLabel =
      resStatus === 'accepted' || cur.accepted
        ? 'MERGED'
        : resStatus === 'rejected'
          ? 'REJECTED'
          : resStatus === 'superseded'
            ? 'SUPERSEDED'
            : 'PENDING REVIEW';
    return ver ? `${ver} · ${resLabel}` : resLabel;
  });

  public effectiveTrace = computed<string | null>(() => {
    return this.failureTrace() || this.item().reason || null;
  });

  public structuredSteps = computed<TraceStep[]>(() => {
    const trace = this.effectiveTrace();
    if (trace && hasStructuredTrace(trace)) {
      return parseVerificationTrace(trace);
    }
    return [];
  });
}