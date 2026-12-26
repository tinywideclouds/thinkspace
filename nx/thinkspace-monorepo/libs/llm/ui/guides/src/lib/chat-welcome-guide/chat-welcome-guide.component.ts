import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

export type ChatGuideMode = 'full' | 'minimal';

export interface GuideTopic {
  id: string;
  icon: string;
  eyebrow?: string;
  title: string;
  summary: string;
  bullets?: ReadonlyArray<string>;
  tip?: string;
}

export interface GuideCommandEntry {
  syntax: string;
  label: string;
  description: string;
  example?: string;
}

const DEFAULT_SLASH_COMMANDS: ReadonlyArray<GuideCommandEntry> = [
  {
    syntax: '/chat',
    label: 'Fast Conversational Turn',
    description: 'Direct dialogue, brainstorming, and Q&A without spinning up multi-agent flows.',
  },
  {
    syntax: '/architect',
    label: 'Lead Architect Escalation',
    description: 'Deep structural analysis, planning, and multi-file candidate proposals.',
  },
  {
    syntax: '/guided',
    label: 'Guided Multi-Wave Epic',
    description: 'Breaks large work into ordered phases that report milestones and pause at phase gates.',
  },
  {
    syntax: '/epic',
    label: 'Autonomous Epic Batch',
    description: 'Runs multi-package waves end-to-end when enabled in Space Workflow Settings.',
  },
  {
    syntax: '/aside',
    label: 'Parallel Side Thread',
    description: 'Forks a lightweight tangent (even mid-turn!) that you can later park, distill, or splice back.',
  },
];

const DEFAULT_BANG_COMMANDS: ReadonlyArray<GuideCommandEntry> = [
  {
    syntax: '!f',
    label: 'Attach Workbench File',
    description: 'Fuzzy-search files in your active Source Root and inject them directly into turn context.',
    example: '!f server.go',
  },
  {
    syntax: '!w',
    label: 'Attach Wikipedia Reference',
    description: 'Search and pull external encyclopedic background material straight into your prompt.',
    example: '!w Late Bronze Age',
  },
];

const DEFAULT_CHAT_GUIDE_TOPICS: ReadonlyArray<GuideTopic> = [
  {
    id: 'workbench',
    icon: '🗂️',
    eyebrow: 'Git-Backed Workspace',
    title: 'How Chat & Workbench Operate Together',
    summary:
      'Chat is wired directly to your ThinkSpace Workbench—every Source Root is a real Git repository.',
    bullets: [
      'Ask Chat to draft notes, scaffold modules, or refactor existing files—writes never overwrite main blindly.',
      'Proposals land on isolated candidate branches (candidate/*) where automated build/test checks run first.',
      'Switch to Workbench at the top bar anytime to browse trees, pin reference tabs, or compare split diffs.',
    ],
  },
  {
    id: 'flows',
    icon: '🕸️',
    eyebrow: 'Transparent Execution',
    title: 'Flows, Operation Graphs & Decision Gates',
    summary:
      'Complex requests escalate into structured Flows rather than hiding behind a black-box spinner.',
    bullets: [
      'Click any Flow card in the timeline (or switch Linear → Graph in the header) to inspect the full DAG of operations.',
      'Adjust human decision points in-flight: prune or edit Worker Context Previews, tune parallel branch instructions, and pick Fan-In / Adversarial Audit strategies.',
      'Review surviving candidates side-by-side in Chat or Workbench Open Flows before merging.',
    ],
  },
  {
    id: 'memory',
    icon: '🧭',
    eyebrow: 'Long-Horizon Context',
    title: 'Asides, Digests & Context Control',
    summary:
      'Keep long research and engineering sessions sharp without losing the thread or polluting context.',
    bullets: [
      'Need to check a detail while a heavy Flow is running? Open an Aside thread, explore, then distill a summary or splice turns onto main.',
      'Older turns automatically roll up into Digest Chapters in the left TOC drawer—click any chapter to jump back.',
      'Use Visual vs. Context tag filtering in the header or Pin turns/digests in Edit mode to control exactly what the LLM sees.',
    ],
  },
];

@Component({
  selector: 'llm-chat-welcome-guide',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-welcome-guide.component.html',
  host: { class: 'block w-full' },
})
export class ChatWelcomeGuideComponent {
  public mode = input<ChatGuideMode>('full');
  public spaceName = input<string>('');
  public chatName = input<string>('');
  public thinkState = input<string>('');
  public sourceRoot = input<string>('main');
  public topics = input<ReadonlyArray<GuideTopic>>(DEFAULT_CHAT_GUIDE_TOPICS);
  public slashCommands = input<ReadonlyArray<GuideCommandEntry>>(DEFAULT_SLASH_COMMANDS);
  public bangCommands = input<ReadonlyArray<GuideCommandEntry>>(DEFAULT_BANG_COMMANDS);

  public dismissed = output<void>();
  public dontShowAgain = output<void>();
  public showGuideRequested = output<void>();

  public contextBadge = computed<string>(() => {
    const parts: string[] = [];
    const ts = this.thinkState().trim();
    const root = this.sourceRoot().trim();
    if (ts && ts !== 'intake') {
      parts.push(ts);
    }
    if (root) {
      parts.push(root);
    }
    return parts.join(' · ');
  });
}