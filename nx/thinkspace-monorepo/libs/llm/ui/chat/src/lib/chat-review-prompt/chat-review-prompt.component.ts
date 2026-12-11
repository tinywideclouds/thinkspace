import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  linkedSignal,
  output,
  signal,
} from '@angular/core';
import {
  CandidateReviewOption,
  CandidateReviewRequest,
} from '@org/llm-domain-chat';
import { FileChangeSummary } from '@org/llm-domain-workbench';

export interface ReviewDecisionEvent {
  selectedBranch: string;
  accepted: boolean;
  reason: string;
}

export interface ReviewFileInspectEvent {
  candidateId: string;
  branchRef: string;
  file: FileChangeSummary;
}

@Component({
  selector: 'llm-chat-review-prompt',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-review-prompt.component.html',
})
export class ChatReviewPromptComponent {
  public review = input<CandidateReviewRequest | null>(null);
  public branch = input<string>('');

  public reviewDecided = output<ReviewDecisionEvent>();
  public fileClicked = output<ReviewFileInspectEvent>();

  public reason = signal<string>('');

  public options = computed<CandidateReviewOption[]>(() => {
    const rev = this.review();
    if (rev && rev.candidates.length > 0) {
      return rev.candidates;
    }
    const single = rev?.branch || this.branch();
    if (!single) {
      return [];
    }
    return [
      {
        candidateId: single.replace(/^candidate\//, ''),
        branchRef: single,
        agentId: single.includes('synthesis') ? 'synthesis' : 'candidate',
        passed: true,
        isSynthesis: single.includes('synthesis'),
        verificationTrace: '',
        files: [],
      },
    ];
  });

  public selectedBranch = linkedSignal<CandidateReviewOption[], string>({
    source: this.options,
    computation: (opts, previous) => {
      if (opts.length === 0) {
        return '';
      }
      if (previous?.value && opts.some((o) => o.branchRef === previous.value)) {
        return previous.value;
      }
      const firstPassing = opts.find((o) => o.passed);
      return (firstPassing ?? opts[0]).branchRef;
    },
  });

  public promptText = computed<string>(() => {
    return (
      this.review()?.prompt ||
      'Select a candidate branch to merge into the timeline, or reject all.'
    );
  });

  public selectOption(branchRef: string): void {
    this.selectedBranch.set(branchRef);
  }

  public updateReason(event: Event): void {
    const target = event.target as HTMLInputElement;
    this.reason.set(target.value);
  }

  public onFileBadgeClick(opt: CandidateReviewOption, file: FileChangeSummary): void {
    this.selectOption(opt.branchRef);
    this.fileClicked.emit({
      candidateId: opt.candidateId,
      branchRef: opt.branchRef,
      file,
    });
  }

  public decide(accepted: boolean): void {
    this.reviewDecided.emit({
      selectedBranch: accepted ? this.selectedBranch() : '',
      accepted,
      reason: this.reason().trim(),
    });
  }
}