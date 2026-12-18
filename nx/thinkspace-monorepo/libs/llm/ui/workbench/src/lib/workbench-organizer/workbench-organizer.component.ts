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
  SaveThinkStateConfigRequest,
  ThinkStateScaffoldPreview,
} from '@org/llm-domain-thinkspace';
import {
  CreateSourceRootInput,
  DEFAULT_SOURCE_ROOT_ID,
  SourceRoot,
  UpdateSourceRootInput,
  WorkbenchRuntimeKind,
} from '@org/llm-domain-workbench';

export interface OrganizerUpdateRootEvent {
  rootId: string;
  patch: UpdateSourceRootInput;
}

export interface OrganizerInspectThinkStateEvent {
  sourceRoot: string;
  thinkState: string;
}

export interface OrganizerSaveThinkStateEvent {
  thinkState: string;
  request: SaveThinkStateConfigRequest;
}

export interface OrganizerStartChatOnRootEvent {
  sourceRoot: string;
  thinkState?: string;
}

function slugifyRootId(raw: string): string {
  return raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40);
}

@Component({
  selector: 'llm-workbench-organizer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './workbench-organizer.component.html',
  host: { class: 'flex-1 flex flex-col min-h-0 overflow-hidden' },
})
export class WorkbenchOrganizerComponent {
  public spaceName = input<string>('');
  public roots = input<ReadonlyArray<SourceRoot>>([]);
  public activeRootId = input<string>(DEFAULT_SOURCE_ROOT_ID);
  public availableThinkStates = input<ReadonlyArray<string>>([]);
  public scaffoldPreview = input<ThinkStateScaffoldPreview | null>(null);
  public isBusy = input<boolean>(false);
  public errorMessage = input<string | null>(null);

  public createRootRequested = output<CreateSourceRootInput>();
  public updateRootRequested = output<OrganizerUpdateRootEvent>();
  public inspectThinkStateRequested = output<OrganizerInspectThinkStateEvent>();
  public saveThinkStateRequested = output<OrganizerSaveThinkStateEvent>();
  public browseRootFiles = output<string>();
  public startChatOnRootRequested = output<OrganizerStartChatOnRootEvent>();
  public closed = output<void>();

  public showAddForm = signal<boolean>(false);
  public newRootName = signal<string>('');
  public newRootId = signal<string>('');
  public newRootRepoUrl = signal<string>('');
  public newRootBranch = signal<string>('main');
  public newRootRuntime = signal<WorkbenchRuntimeKind>('local');
  public selectedNewThinkStates = signal<Set<string>>(new Set());

  public draftYaml = linkedSignal<ThinkStateScaffoldPreview | null, string>({
    source: this.scaffoldPreview,
    computation: (prev) => prev?.configYaml ?? '',
  });

  public draftSafeLocal = linkedSignal<ThinkStateScaffoldPreview | null, boolean>({
    source: this.scaffoldPreview,
    computation: (prev) => Boolean(prev?.localSafeMode),
  });

  public effectiveRoots = computed<ReadonlyArray<SourceRoot>>(() => {
    const list = this.roots();
    return list.length > 0
      ? list
      : [{ id: DEFAULT_SOURCE_ROOT_ID, name: 'Main', runtime: 'local', thinkStates: [] }];
  });

  public autoSluggedId = computed<string>(() => slugifyRootId(this.newRootName()));

  public resolvedDraftId = computed<string>(() => {
    const explicit = slugifyRootId(this.newRootId());
    return explicit || this.autoSluggedId();
  });

  public canSubmitNewRoot = computed<boolean>(() => {
    const id = this.resolvedDraftId();
    if (!id || id === 'chats') {
      return false;
    }
    return !this.effectiveRoots().some((r) => r.id === id);
  });

  public toggleAddForm(): void {
    const next = !this.showAddForm();
    this.showAddForm.set(next);
    if (next) {
      this.newRootName.set('');
      this.newRootId.set('');
      this.newRootRepoUrl.set('');
      this.newRootBranch.set('main');
      this.newRootRuntime.set('local');
      this.selectedNewThinkStates.set(new Set());
    }
  }

  public onNewNameInput(event: Event): void {
    this.newRootName.set((event.target as HTMLInputElement).value);
  }

  public onNewIdInput(event: Event): void {
    this.newRootId.set((event.target as HTMLInputElement).value);
  }

  public onNewRepoUrlInput(event: Event): void {
    this.newRootRepoUrl.set((event.target as HTMLInputElement).value);
  }

  public onNewBranchInput(event: Event): void {
    this.newRootBranch.set((event.target as HTMLInputElement).value);
  }

  public onNewRuntimeChange(event: Event): void {
    this.newRootRuntime.set(
      (event.target as HTMLSelectElement).value === 'container' ? 'container' : 'local'
    );
  }

  public toggleDraftThinkState(thinkState: string): void {
    this.selectedNewThinkStates.update((cur) => {
      const next = new Set(cur);
      if (next.has(thinkState)) {
        next.delete(thinkState);
      } else {
        next.add(thinkState);
      }
      return next;
    });
  }

  public submitCreateRoot(): void {
    if (!this.canSubmitNewRoot()) {
      return;
    }
    const id = this.resolvedDraftId();
    const name = this.newRootName().trim() || id;
    const repoUrl = this.newRootRepoUrl().trim();
    const defaultBranch = this.newRootBranch().trim() || 'main';
    const thinkStates = Array.from(this.selectedNewThinkStates());

    this.createRootRequested.emit({
      id,
      name,
      runtime: this.newRootRuntime(),
      ...(repoUrl ? { repoUrl } : {}),
      defaultBranch,
      ...(thinkStates.length > 0 ? { thinkStates } : {}),
    });
    this.showAddForm.set(false);
  }

  public unassignedThinkStates(root: SourceRoot): string[] {
    const bound = new Set(root.thinkStates);
    return this.availableThinkStates().filter((ts) => ts !== 'intake' && !bound.has(ts));
  }

  public onRootRuntimeChanged(root: SourceRoot, event: Event): void {
    const runtime: WorkbenchRuntimeKind =
      (event.target as HTMLSelectElement).value === 'container' ? 'container' : 'local';
    this.updateRootRequested.emit({
      rootId: root.id,
      patch: { runtime },
    });
  }

  public onAddThinkStateSelect(root: SourceRoot, event: Event): void {
    const selectEl = event.target as HTMLSelectElement;
    const chosen = selectEl.value.trim();
    selectEl.value = '';
    if (!chosen) {
      return;
    }
    this.updateRootRequested.emit({
      rootId: root.id,
      patch: {
        thinkStates: [...root.thinkStates, chosen],
        replaceThinkStates: true,
      },
    });
  }

  public removeThinkStateFromRoot(root: SourceRoot, thinkState: string): void {
    this.updateRootRequested.emit({
      rootId: root.id,
      patch: {
        thinkStates: root.thinkStates.filter((ts) => ts !== thinkState),
        replaceThinkStates: true,
      },
    });
  }

  public requestInspectThinkState(sourceRoot: string, thinkState: string): void {
    this.inspectThinkStateRequested.emit({ sourceRoot, thinkState });
  }

  public emitStartChatOnRoot(root: SourceRoot): void {
    this.startChatOnRootRequested.emit({
      sourceRoot: root.id,
      ...(root.thinkStates.length > 0 ? { thinkState: root.thinkStates[0] } : {}),
    });
  }

  public onDraftYamlInput(event: Event): void {
    this.draftYaml.set((event.target as HTMLTextAreaElement).value);
  }

  public onDraftSafeLocalChange(event: Event): void {
    this.draftSafeLocal.set((event.target as HTMLInputElement).checked);
  }

  public resetYamlToDefault(): void {
    const prev = this.scaffoldPreview();
    if (prev?.defaultConfigYaml) {
      this.draftYaml.set(prev.defaultConfigYaml);
    }
  }

  public saveThinkStateConfig(): void {
    const prev = this.scaffoldPreview();
    if (!prev) {
      return;
    }
    this.saveThinkStateRequested.emit({
      thinkState: prev.thinkState,
      request: {
        ...(prev.sourceRoot ? { sourceRoot: prev.sourceRoot } : {}),
        configYaml: this.draftYaml(),
        localSafeMode: this.draftSafeLocal(),
      },
    });
  }
}