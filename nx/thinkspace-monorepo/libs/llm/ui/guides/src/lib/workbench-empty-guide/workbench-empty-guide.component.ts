import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { GuideTopic } from '../chat-welcome-guide/chat-welcome-guide.component';

export type WorkbenchGuideMode = 'full' | 'minimal';

const DEFAULT_WORKBENCH_GUIDE_TOPICS: ReadonlyArray<GuideTopic> = [
  {
    id: 'chat-writes',
    icon: '💬',
    title: 'Create & Edit Files via Chat',
    summary:
      'Ask Chat to draft notes, scaffold code, or refactor modules. Once you attach files here, you can also pull them into any turn with !f.',
  },
  {
    id: 'candidates',
    icon: '🌿',
    title: 'Safe Candidate Branches & Diffs',
    summary:
      'Agent proposals land on isolated Git candidate branches first—inspect unified or split diffs in the Open and History tabs before merging to main.',
  },
  {
    id: 'roots',
    icon: '📦',
    title: 'Source Roots & Toolchains',
    summary:
      'Each ThinkSpace can host multiple Git source roots and ThinkState runtimes (Local or Container). Use Organize to add roots or configure verification.',
  },
];

@Component({
  selector: 'llm-workbench-empty-guide',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './workbench-empty-guide.component.html',
  host: { class: 'flex-1 flex flex-col min-h-0' },
})
export class WorkbenchEmptyGuideComponent {
  public mode = input<WorkbenchGuideMode>('full');
  public spaceName = input<string>('');
  public sourceRoot = input<string>('main');
  public activeRef = input<string>('main');
  public showCloneAction = input<boolean>(false);
  public topics = input<ReadonlyArray<GuideTopic>>(DEFAULT_WORKBENCH_GUIDE_TOPICS);

  public dismissed = output<void>();
  public dontShowAgain = output<void>();
  public showGuideRequested = output<void>();
  public goToChatRequested = output<void>();
  public organizeRequested = output<void>();
  public cloneRepoRequested = output<void>();

  public rootBadge = computed<string>(() => {
    const root = this.sourceRoot().trim() || 'main';
    const ref = this.activeRef().trim() || 'main';
    return `${root} · ${ref}`;
  });
}