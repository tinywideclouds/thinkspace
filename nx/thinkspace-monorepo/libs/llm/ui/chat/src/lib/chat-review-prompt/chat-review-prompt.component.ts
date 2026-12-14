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
  CandidatePathConflict,
  CandidateReviewOption,
  CandidateReviewRequest,
  detectCandidateReviewConflicts,
  findDisjointCandidateBranches,
} from '@org/llm-domain-chat';
import { FileChangeSummary } from '@org/llm-domain-workbench';

export interface ReviewDecisionEvent {
  selectedBranch: string;
  selectedBranches?: string[];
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

  public selectedBranches = linkedSignal<CandidateReviewOption[], string[]>({
    source: this.options,
    computation: (opts, previous) => {
      if (opts.length === 0) {
        return [];
      }
      const validRefs = new Set(opts.map((o) => o.branchRef));
      const kept = (previous?.value ?? []).filter((ref) => validRefs.has(ref));
      if (kept.length > 0) {
        return kept;
      }
      const firstPassing = opts.find((o) => o.passed);
      return [(firstPassing ?? opts[0]).branchRef];
    },
  });

  public selectedBranch = computed<string>(() => this.selectedBranches()[0] ?? '');

  public disjointBranches = computed<string[]>(() =>
    findDisjointCandidateBranches(this.options())
  );

  public allDisjointSelected = computed<boolean>(() => {
    const disj = this.disjointBranches();
    const cur = this.selectedBranches();
    if (disj.length < 2 || cur.length !== disj.length) {
      return false;
    }
    const curSet = new Set(cur);
    return disj.every((ref) => curSet.has(ref));
  });

  public conflicts = computed<CandidatePathConflict[]>(() =>
    detectCandidateReviewConflicts(this.options(), this.selectedBranches())
  );

  public hasConflicts = computed<boolean>(() => this.conflicts().length > 0);

  public canSubmitMerge = computed<boolean>(
    () => this.selectedBranches().length > 0 && !this.hasConflicts()
  );

  public promptText = computed<string>(() => {
    return (
      this.review()?.prompt ||
      'Select candidate branch(es) to merge into the timeline, or reject all.'
    );
  });

  public isSelected(branchRef: string): boolean {
    return this.selectedBranches().includes(branchRef);
  }

  public selectOption(branchRef: string): void {
    this.selectedBranches.set(branchRef ? [branchRef] : []);
  }

  public toggleOption(branchRef: string): void {
    if (!branchRef) return;
    if (this.options().length <= 1) {
      this.selectedBranches.set([branchRef]);
      return;
    }
    this.selectedBranches.update((cur) => {
      if (cur.includes(branchRef)) {
        return cur.filter((ref) => ref !== branchRef);
      }
      return [...cur, branchRef];
    });
  }

  public selectAllDisjoint(): void {
    const disj = this.disjointBranches();
    if (disj.length >= 2) {
      this.selectedBranches.set([...disj]);
    }
  }

  public updateReason(event: Event): void {
    const target = event.target as HTMLInputElement;
    this.reason.set(target.value);
  }

  public onFileBadgeClick(opt: CandidateReviewOption, file: FileChangeSummary): void {
    if (!this.isSelected(opt.branchRef)) {
      this.selectOption(opt.branchRef);
    }
    this.fileClicked.emit({
      candidateId: opt.candidateId,
      branchRef: opt.branchRef,
      file,
    });
  }

  public decide(accepted: boolean): void {
    if (accepted && !this.canSubmitMerge()) {
      return;
    }
    const chosen = accepted ? this.selectedBranches() : [];
    const out: ReviewDecisionEvent = {
      selectedBranch: chosen[0] ?? '',
      accepted,
      reason: this.reason().trim(),
    };
    if (chosen.length > 1) {
      out.selectedBranches = chosen;
    }
    this.reviewDecided.emit(out);
  }
}