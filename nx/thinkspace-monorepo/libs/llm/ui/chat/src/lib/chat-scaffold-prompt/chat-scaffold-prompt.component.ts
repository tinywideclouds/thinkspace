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
  PendingScaffoldRequest,
  RuntimeKind,
  ScaffoldDecisionPayload,
} from '@org/llm-domain-chat';
import {
  ContainerRuntimeProfile,
  LocalVerifyLevel,
  LocalVerifyProfile,
  RequirementCheck,
  SaveThinkStateConfigRequest,
  ThinkStateScaffoldSpec,
} from '@org/llm-domain-thinkspace';

export type ScaffoldRequestView = PendingScaffoldRequest;
export type ScaffoldPromptMode = 'gate' | 'configure';

export interface ScaffoldConfigSaveEvent {
  thinkState: string;
  request: SaveThinkStateConfigRequest;
}

@Component({
  selector: 'llm-chat-scaffold-prompt',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-scaffold-prompt.component.html',
})
export class ChatScaffoldPromptComponent {
  public request = input.required<ScaffoldRequestView>();
  public mode = input<ScaffoldPromptMode>('gate');
  public containerReady = input<boolean>(false);
  public isSaving = input<boolean>(false);
  public saveError = input<string | null>(null);

  public scaffoldDecided = output<ScaffoldDecisionPayload>();
  public configureRequested = output<ScaffoldRequestView>();
  public configSaved = output<ScaffoldConfigSaveEvent>();
  public closed = output<void>();

  public isConfigureMode = computed<boolean>(() => this.mode() === 'configure');

  public spec = computed<ThinkStateScaffoldSpec>(() => this.request().spec);

  public containerProfile = computed<ContainerRuntimeProfile>(() => this.spec().container);

  public localProfiles = computed<LocalVerifyProfile[]>(
    () => this.spec().localProfiles ?? []
  );

  public directories = computed<string[]>(
    () => this.spec().scaffoldDirectories ?? []
  );

  public isContainerReady = computed<boolean>(
    () => this.containerReady() || this.containerProfile().state === 'ready'
  );

  public canSelectContainer = computed<boolean>(
    () =>
      this.containerProfile().supported &&
      this.containerProfile().state !== 'unavailable' &&
      this.containerProfile().state !== 'unsupported'
  );

  public selectedRuntime = linkedSignal<ScaffoldRequestView, RuntimeKind>({
    source: this.request,
    computation: (req) => {
      const s = req.spec;
      if (s.currentRootRuntime) {
        return s.currentRootRuntime;
      }
      if (s.recommendedRuntime) {
        return s.recommendedRuntime;
      }
      return s.container.supported && s.container.ready ? 'container' : 'local';
    },
  });

  public selectedLocalVerify = linkedSignal<ScaffoldRequestView, LocalVerifyLevel>({
    source: this.request,
    computation: (req) => {
      const s = req.spec;
      return s.currentLocalVerify ?? s.recommendedLocalVerify ?? 'safe';
    },
  });

  public draftConfigYaml = linkedSignal<ScaffoldRequestView, string>({
    source: this.request,
    computation: (req) => req.spec.configYaml || req.spec.defaultConfigYaml || '',
  });

  public isYamlExpanded = signal<boolean>(false);

  public hasYamlContent = computed<boolean>(() =>
    Boolean(
      this.draftConfigYaml().trim() ||
        this.spec().configYaml?.trim() ||
        this.spec().defaultConfigYaml?.trim()
    )
  );

  public isYamlModifiedFromDefault = computed<boolean>(() => {
    const def = (this.spec().defaultConfigYaml || '').trim();
    const cur = this.draftConfigYaml().trim();
    return Boolean(def && cur && cur !== def);
  });

  public selectedLocalProfile = computed<LocalVerifyProfile | null>(() => {
    const level = this.selectedLocalVerify();
    return this.localProfiles().find((p) => p.level === level) ?? null;
  });

  public safeProfile = computed<LocalVerifyProfile | null>(
    () => this.localProfiles().find((p) => p.level === 'safe') ?? null
  );

  public fullProfile = computed<LocalVerifyProfile | null>(
    () => this.localProfiles().find((p) => p.level === 'full') ?? null
  );

  public activeRequirements = computed<RequirementCheck[]>(() => {
    if (this.selectedRuntime() === 'container') {
      return this.containerProfile().requirements ?? [];
    }
    return this.selectedLocalProfile()?.requirements ?? [];
  });

  public unlockedUnsafeCommands = computed<string[]>(() => {
    const skippedInSafe = this.safeProfile()?.skippedCommands ?? [];
    if (skippedInSafe.length > 0) {
      return skippedInSafe;
    }
    return this.fullProfile()?.activeCommands ?? [];
  });

  public hasInfrastructureDetails = computed<boolean>(
    () =>
      Boolean(this.containerProfile().image) ||
      this.directories().length > 0 ||
      Boolean(this.spec().configTargetPath)
  );

  public canPrepareContainerInBackground = computed<boolean>(
    () =>
      !this.isConfigureMode() &&
      this.selectedRuntime() === 'local' &&
      this.containerProfile().supported &&
      !this.isContainerReady() &&
      this.containerProfile().state !== 'unavailable' &&
      this.containerProfile().state !== 'unsupported'
  );

  public showUnsafeWarningDialog = signal<boolean>(false);

  public selectRuntime(runtime: RuntimeKind): void {
    if (runtime === 'container' && !this.canSelectContainer()) {
      return;
    }
    this.selectedRuntime.set(runtime);
  }

  public selectLocalVerify(level: LocalVerifyLevel): void {
    if (level === 'full' && this.selectedLocalVerify() !== 'full') {
      const hasUntrusted =
        (this.safeProfile()?.skippedCommands.length ?? 0) > 0 ||
        (this.fullProfile()?.activeCommands.length ?? 0) > 0;
      if (hasUntrusted) {
        this.showUnsafeWarningDialog.set(true);
        return;
      }
    }
    this.selectedLocalVerify.set(level);
    this.showUnsafeWarningDialog.set(false);
  }

  public confirmUnsafeLocalMode(): void {
    this.selectedLocalVerify.set('full');
    this.showUnsafeWarningDialog.set(false);
  }

  public cancelUnsafeLocalMode(): void {
    this.showUnsafeWarningDialog.set(false);
  }

  public toggleYamlEditor(): void {
    this.isYamlExpanded.update((open) => !open);
  }

  public onYamlInput(event: Event): void {
    this.draftConfigYaml.set((event.target as HTMLTextAreaElement).value);
  }

  public resetYamlToDefault(): void {
    const def = this.spec().defaultConfigYaml || '';
    if (def) {
      this.draftConfigYaml.set(def);
    }
  }

  public openFullConfiguration(): void {
    this.showUnsafeWarningDialog.set(false);
    if (this.isConfigureMode()) {
      this.isYamlExpanded.set(true);
      return;
    }
    this.configureRequested.emit(this.request());
  }

  public approvePrimary(): void {
    const initialYaml = (
      this.spec().configYaml ||
      this.spec().defaultConfigYaml ||
      ''
    ).trim();
    const currentYaml = this.draftConfigYaml().trim();
    const customYaml =
      currentYaml && currentYaml !== initialYaml ? this.draftConfigYaml() : undefined;

    if (this.selectedRuntime() === 'container') {
      this.scaffoldDecided.emit({
        approved: true,
        selectedRuntime: 'container',
        ...(customYaml ? { customConfigYaml: customYaml } : {}),
      });
      return;
    }

    this.scaffoldDecided.emit({
      approved: true,
      selectedRuntime: 'local',
      ...(this.spec().hasToolchain ? { localVerify: this.selectedLocalVerify() } : {}),
      ...(customYaml ? { customConfigYaml: customYaml } : {}),
    });
  }

  public approveLocalWhilePreparingContainer(): void {
    this.scaffoldDecided.emit({
      approved: true,
      selectedRuntime: 'local',
      ...(this.spec().hasToolchain ? { localVerify: this.selectedLocalVerify() } : {}),
      prepareContainerInBackground: true,
    });
  }

  public deny(): void {
    this.scaffoldDecided.emit({ approved: false });
  }

  public saveConfiguration(): void {
    const s = this.spec();
    const runtime = this.selectedRuntime();
    const yaml = this.draftConfigYaml().trim();
    const req: SaveThinkStateConfigRequest = {
      ...(s.sourceRoot ? { sourceRoot: s.sourceRoot } : {}),
      selectedRuntime: runtime,
      ...(runtime === 'local' && s.hasToolchain
        ? { localVerify: this.selectedLocalVerify() }
        : {}),
      ...(yaml ? { configYaml: this.draftConfigYaml() } : {}),
    };

    this.configSaved.emit({
      thinkState: s.thinkState,
      request: req,
    });
  }

  public closeDialog(): void {
    this.showUnsafeWarningDialog.set(false);
    this.closed.emit();
  }

  public levelLabel(level: LocalVerifyLevel): string {
    switch (level) {
      case 'none':
        return 'Draft (None)';
      case 'safe':
        return 'Safe Local';
      case 'full':
        return 'Full Local';
    }
  }
}