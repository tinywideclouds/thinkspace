import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { AsideTrackViewModel, BranchJoinMode } from '@org/llm-domain-chat';
import {
  FlowExecutionItemView,
  FlowFileInspectEvent,
} from '@org/llm-ui-chat';
import {
  BlockRouterComponent,
  TimelineBlockRenderContext,
} from './block-router/block-router.component';
import { OpenRecipeModalEvent } from './model-message-block/model-message-block.component';
import { PromptInlineEditEvent } from './user-message-block.component';

export type { AsideTrackViewModel };

@Component({
  selector: 'llm-aside-track-block',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [BlockRouterComponent],
  host: { class: 'block w-full my-2' },
  template: `
    @let vm = track();

    @if (!vm.expanded) {
      <div class="flex flex-col gap-2 w-full">
        <div class="flex items-center gap-3 w-full py-1 select-none">
          <div class="flex-1 border-t border-dashed border-teal-300/90"></div>

          <button
            type="button"
            (click)="switchToAside.emit(vm.asideBranch)"
            [attr.aria-expanded]="false"
            class="px-3.5 py-1 rounded-full bg-teal-50/90 hover:bg-teal-100 border border-teal-300 text-xs font-mono font-semibold text-teal-900 shadow-2xs cursor-pointer transition-colors flex items-center gap-2 max-w-full">
            <span class="font-bold">⑂ Aside</span>
            @if (turnCount() > 0) {
              <span class="text-teal-700/90">
                · {{ turnCount() }} {{ turnCount() === 1 ? 'turn' : 'turns' }}
              </span>
            }
            <span class="px-1.5 py-0.2 rounded-full text-[10px] uppercase tracking-wider bg-white/90 border border-teal-200 text-teal-800">
              {{ statusBadge() }}
            </span>
            @if (previewLabel()) {
              <span class="hidden sm:inline text-teal-800/80 font-sans font-normal truncate max-w-[26ch]">
                — {{ previewLabel() }}
              </span>
            }
            <span class="text-[10px] text-teal-700">▸</span>
          </button>

          <div class="flex-1 border-t border-dashed border-teal-300/90"></div>
        </div>

        @if (vm.parallelMainTurns.length > 0) {
          <div class="relative flex items-stretch gap-3 w-full">
            <div class="flex-1 min-w-0 flex flex-col gap-3">
              @for (mTurn of vm.parallelMainTurns; track mTurn.id) {
                <div class="flex flex-col gap-2 pl-2">
                  <llm-block-router
                    [chatItem]="mTurn.leader"
                    [renderContext]="renderContext()"
                    (tagHover)="tagHover.emit($event)"
                    (tagClick)="tagClick.emit($event)"
                    (retryRequested)="retryRequested.emit($event)"
                    (inlineEditSaved)="inlineEditSaved.emit($event)"
                    (forkRequested)="forkRequested.emit($event)"
                    (openRecipeModalRequested)="openRecipeModalRequested.emit($event)"
                    (inspectFlowRequested)="inspectFlowRequested.emit($event)"
                    (viewGraphRequested)="viewGraphRequested.emit($event)"
                    (flowFileClicked)="flowFileClicked.emit($event)"
                    (approvePlanRequested)="approvePlanRequested.emit()"
                    (approveWorkerReviewRequested)="approveWorkerReviewRequested.emit()"
                    (cancelFlowRequested)="cancelFlowRequested.emit($event)">
                  </llm-block-router>
                  @for (b of mTurn.blocks; track b.id) {
                    <llm-block-router
                      [chatItem]="b"
                      [renderContext]="renderContext()"
                      (tagHover)="tagHover.emit($event)"
                      (tagClick)="tagClick.emit($event)"
                      (retryRequested)="retryRequested.emit($event)"
                      (inlineEditSaved)="inlineEditSaved.emit($event)"
                      (forkRequested)="forkRequested.emit($event)"
                      (openRecipeModalRequested)="openRecipeModalRequested.emit($event)"
                      (inspectFlowRequested)="inspectFlowRequested.emit($event)"
                      (viewGraphRequested)="viewGraphRequested.emit($event)"
                      (flowFileClicked)="flowFileClicked.emit($event)"
                      (approvePlanRequested)="approvePlanRequested.emit()"
                      (approveWorkerReviewRequested)="approveWorkerReviewRequested.emit()"
                      (cancelFlowRequested)="cancelFlowRequested.emit($event)">
                    </llm-block-router>
                  }
                </div>
              }
            </div>

            <div class="shrink-0 flex flex-col items-center py-1 select-none">
              <div class="w-0.5 flex-1 bg-teal-300/80 rounded-full"></div>
              <button
                type="button"
                (click)="switchToAside.emit(vm.asideBranch)"
                title="Switch timeline view to Aside path"
                class="my-1.5 px-2.5 py-1 rounded-full bg-teal-50 hover:bg-teal-100 border border-teal-300 text-[11px] font-mono font-bold text-teal-900 shadow-2xs cursor-pointer transition-colors whitespace-nowrap">
                ⑂ Aside · {{ turnCount() || 1 }}
              </button>
              <div class="w-0.5 flex-1 bg-teal-300/80 rounded-full"></div>
            </div>
          </div>
        }
      </div>
    } @else {
      <div class="flex flex-col w-full">
        <div class="flex items-center gap-3 w-full py-1 select-none">
          <div class="flex-1 border-t border-teal-300"></div>
          <div class="px-3 py-0.5 rounded-full bg-teal-100/90 border border-teal-300 text-[11px] font-mono font-bold text-teal-950 flex items-center gap-2">
            <span>⑂ Aside Fork</span>
            <span class="text-[10px] font-normal text-teal-800">
              ({{ vm.resolution === 'aside_digest' ? 'distilled' : vm.resolution === 'splice' ? 'kept in context' : 'off-record from main' }})
            </span>
          </div>
          <div class="flex-1 border-t border-teal-300"></div>
        </div>

        <div class="relative flex items-stretch gap-3 w-full my-1.5">
          <div class="flex-1 min-w-0 rounded-xl border-l-4 border-teal-400 border border-teal-200/90 bg-teal-50/35 p-3.5 flex flex-col gap-3 shadow-2xs">
            @if (vm.isLoadingSubGraph && vm.asideTurns.length === 0) {
              <div class="flex items-center gap-2 text-xs font-mono text-teal-800 animate-pulse px-1 py-2">
                <span class="w-2 h-2 rounded-full bg-teal-500 shrink-0"></span>
                <span>Loading aside turns...</span>
              </div>
            } @else if (vm.asideTurns.length === 0 && !vm.isAsideRunning) {
              <div class="text-xs text-teal-900/75 italic px-1 py-2">
                Aside lane open — ask a side question below without adding clutter to the main conversation context.
              </div>
            }

            @for (aTurn of vm.asideTurns; track aTurn.id) {
              <div class="flex flex-col gap-2">
                <llm-block-router
                  [chatItem]="aTurn.leader"
                  [renderContext]="renderContext()"
                  (tagHover)="tagHover.emit($event)"
                  (tagClick)="tagClick.emit($event)"
                  (retryRequested)="retryRequested.emit($event)"
                  (inlineEditSaved)="inlineEditSaved.emit($event)"
                  (forkRequested)="forkRequested.emit($event)"
                  (openRecipeModalRequested)="openRecipeModalRequested.emit($event)"
                  (inspectFlowRequested)="inspectFlowRequested.emit($event)"
                  (viewGraphRequested)="viewGraphRequested.emit($event)"
                  (flowFileClicked)="flowFileClicked.emit($event)"
                  (approvePlanRequested)="approvePlanRequested.emit()"
                  (approveWorkerReviewRequested)="approveWorkerReviewRequested.emit()"
                  (cancelFlowRequested)="cancelFlowRequested.emit($event)">
                </llm-block-router>
                @for (block of aTurn.blocks; track block.id) {
                  <llm-block-router
                    [chatItem]="block"
                    [renderContext]="renderContext()"
                    (tagHover)="tagHover.emit($event)"
                    (tagClick)="tagClick.emit($event)"
                    (retryRequested)="retryRequested.emit($event)"
                    (inlineEditSaved)="inlineEditSaved.emit($event)"
                    (forkRequested)="forkRequested.emit($event)"
                    (openRecipeModalRequested)="openRecipeModalRequested.emit($event)"
                    (inspectFlowRequested)="inspectFlowRequested.emit($event)"
                    (viewGraphRequested)="viewGraphRequested.emit($event)"
                    (flowFileClicked)="flowFileClicked.emit($event)"
                    (approvePlanRequested)="approvePlanRequested.emit()"
                    (approveWorkerReviewRequested)="approveWorkerReviewRequested.emit()"
                    (cancelFlowRequested)="cancelFlowRequested.emit($event)">
                  </llm-block-router>
                }
              </div>
            }

            @if (vm.isAsideRunning) {
              <div
                role="status"
                aria-live="polite"
                class="px-3.5 py-2 rounded-lg bg-white/90 border border-teal-300 flex items-center justify-between gap-2 text-xs font-mono text-teal-800">
                <div class="flex items-center gap-2 min-w-0 animate-pulse">
                  <span class="w-2 h-2 rounded-full bg-teal-500 shrink-0"></span>
                  <span class="truncate">{{ vm.asideActivityLabel || 'Thinking on aside...' }}</span>
                </div>
                <button
                  type="button"
                  (click)="cancelAsideRequested.emit(vm.asideBranch)"
                  class="px-2 py-0.5 rounded bg-white hover:bg-red-50 text-red-700 border border-red-200 font-sans text-[11px] font-bold cursor-pointer">
                  Stop
                </button>
              </div>
            }

            @if (vm.asideError) {
              <div class="px-3 py-2 rounded-lg bg-amber-50 border border-amber-300 text-xs text-amber-950 font-mono">
                ⚠ {{ vm.asideError }}
              </div>
            }

            <div class="pt-2 border-t border-teal-200/80 flex flex-wrap items-center justify-between gap-2">
              <button
                type="button"
                (click)="switchToMain.emit(vm.asideBranch)"
                class="px-3 py-1 rounded-md bg-white hover:bg-teal-100/70 border border-teal-300 text-xs font-bold text-teal-900 cursor-pointer transition-colors">
                {{ vm.resolution === 'ignored' ? '▾ Fold Aside (Ignore in Main)' : '▾ Fold Aside' }}
              </button>

              @if (vm.resolution === 'ignored' && vm.asideTurns.length > 0) {
                <div class="flex flex-wrap items-center gap-1.5">
                  <button
                    type="button"
                    [disabled]="vm.isMainRunningHere || vm.isAsideRunning || vm.isRejoining"
                    (click)="promoteAside.emit({ asideBranch: vm.asideBranch, mode: 'aside_digest' })"
                    [title]="vm.isMainRunningHere ? 'Available as soon as the main turn finishes' : 'Distill this aside into a compact Digest for main context'"
                    class="px-2.5 py-1 rounded-md bg-teal-700 hover:bg-teal-800 disabled:opacity-45 disabled:cursor-not-allowed text-white text-xs font-bold cursor-pointer transition-colors">
                    {{ vm.isRejoining ? 'Merging...' : '+ Use Digest' }}
                  </button>
                  <button
                    type="button"
                    [disabled]="vm.isMainRunningHere || vm.isAsideRunning || vm.isRejoining"
                    (click)="promoteAside.emit({ asideBranch: vm.asideBranch, mode: 'splice' })"
                    [title]="vm.isMainRunningHere ? 'Available as soon as the main turn finishes' : 'Stitch raw aside turns directly into main conversation context'"
                    class="px-2.5 py-1 rounded-md bg-white hover:bg-teal-50 disabled:opacity-45 disabled:cursor-not-allowed text-teal-900 border border-teal-300 text-xs font-semibold cursor-pointer transition-colors">
                    + Keep Context
                  </button>
                </div>
              }
            </div>
          </div>

          @if (hasParallelMain()) {
            <div class="shrink-0 flex flex-col items-center py-1 select-none">
              <div
                [class]="vm.isMainRunningHere
                  ? 'w-0.5 flex-1 rounded-full bg-blue-400 animate-pulse'
                  : 'w-0.5 flex-1 rounded-full bg-slate-300'">
              </div>
              <button
                type="button"
                (click)="switchToMain.emit(vm.asideBranch)"
                title="Switch back to Main timeline"
                [class]="vm.isMainRunningHere
                  ? 'my-1.5 px-2.5 py-1 rounded-full border text-[11px] font-mono font-bold shadow-2xs cursor-pointer transition-colors whitespace-nowrap flex items-center gap-1.5 bg-blue-50 hover:bg-blue-100 border-blue-300 text-blue-800'
                  : 'my-1.5 px-2.5 py-1 rounded-full border text-[11px] font-mono font-bold shadow-2xs cursor-pointer transition-colors whitespace-nowrap flex items-center gap-1.5 bg-white hover:bg-gray-100 border-slate-300 text-slate-700'">
                @if (vm.isMainRunningHere) {
                  <span class="w-1.5 h-1.5 rounded-full bg-blue-600 animate-ping"></span>
                  <span>Main · Thinking…</span>
                } @else {
                  <span>Main · {{ vm.parallelMainTurns.length }} {{ vm.parallelMainTurns.length === 1 ? 'turn' : 'turns' }} →</span>
                }
              </button>
              <div
                [class]="vm.isMainRunningHere
                  ? 'w-0.5 flex-1 rounded-full bg-blue-400 animate-pulse'
                  : 'w-0.5 flex-1 rounded-full bg-slate-300'">
              </div>
            </div>
          }
        </div>

        @if (vm.parallelMainTurns.length > 0) {
          <div class="flex flex-col gap-3 mt-2 pl-2">
            @for (mTurn of vm.parallelMainTurns; track mTurn.id) {
              <div class="flex flex-col gap-2">
                <llm-block-router
                  [chatItem]="mTurn.leader"
                  [renderContext]="renderContext()"
                  (tagHover)="tagHover.emit($event)"
                  (tagClick)="tagClick.emit($event)"
                  (retryRequested)="retryRequested.emit($event)"
                  (inlineEditSaved)="inlineEditSaved.emit($event)"
                  (forkRequested)="forkRequested.emit($event)"
                  (openRecipeModalRequested)="openRecipeModalRequested.emit($event)"
                  (inspectFlowRequested)="inspectFlowRequested.emit($event)"
                  (viewGraphRequested)="viewGraphRequested.emit($event)"
                  (flowFileClicked)="flowFileClicked.emit($event)"
                  (approvePlanRequested)="approvePlanRequested.emit()"
                  (approveWorkerReviewRequested)="approveWorkerReviewRequested.emit()"
                  (cancelFlowRequested)="cancelFlowRequested.emit($event)">
                </llm-block-router>
                @for (b of mTurn.blocks; track b.id) {
                  <llm-block-router
                    [chatItem]="b"
                    [renderContext]="renderContext()"
                    (tagHover)="tagHover.emit($event)"
                    (tagClick)="tagClick.emit($event)"
                    (retryRequested)="retryRequested.emit($event)"
                    (inlineEditSaved)="inlineEditSaved.emit($event)"
                    (forkRequested)="forkRequested.emit($event)"
                    (openRecipeModalRequested)="openRecipeModalRequested.emit($event)"
                    (inspectFlowRequested)="inspectFlowRequested.emit($event)"
                    (viewGraphRequested)="viewGraphRequested.emit($event)"
                    (flowFileClicked)="flowFileClicked.emit($event)"
                    (approvePlanRequested)="approvePlanRequested.emit()"
                    (approveWorkerReviewRequested)="approveWorkerReviewRequested.emit()"
                    (cancelFlowRequested)="cancelFlowRequested.emit($event)">
                  </llm-block-router>
                }
              </div>
            }
          </div>
        }
      </div>
    }
  `,
})
export class AsideTrackBlockComponent {
  public track = input.required<AsideTrackViewModel>();
  public renderContext = input<TimelineBlockRenderContext>({});

  public switchToAside = output<string>();
  public switchToMain = output<string>();
  public promoteAside = output<{ asideBranch: string; mode: BranchJoinMode }>();
  public cancelAsideRequested = output<string>();

  public tagHover = output<string | null>();
  public tagClick = output<string>();
  public retryRequested = output<string>();
  public inlineEditSaved = output<PromptInlineEditEvent>();
  public forkRequested = output<string>();
  public openRecipeModalRequested = output<OpenRecipeModalEvent>();
  public inspectFlowRequested = output<FlowExecutionItemView>();
  public viewGraphRequested = output<string>();
  public flowFileClicked = output<FlowFileInspectEvent>();
  public approvePlanRequested = output<void>();
  public approveWorkerReviewRequested = output<void>();
  public cancelFlowRequested = output<FlowExecutionItemView>();

  public turnCount = computed<number>(() => this.track().asideTurns.length);

  public hasParallelMain = computed<boolean>(() => {
    const vm = this.track();
    return vm.isMainRunningHere || vm.parallelMainTurns.length > 0;
  });

  public statusBadge = computed<string>(() => {
    const res = this.track().resolution;
    if (res === 'aside_digest') return 'Digest';
    if (res === 'splice') return 'In Context';
    return 'Ignored';
  });

  public previewLabel = computed<string>(() => {
    const vm = this.track();
    if (vm.summaryText) {
      return vm.summaryText;
    }
    const firstTurn = vm.asideTurns[0];
    return firstTurn?.leader?.content?.trim() || '';
  });
}