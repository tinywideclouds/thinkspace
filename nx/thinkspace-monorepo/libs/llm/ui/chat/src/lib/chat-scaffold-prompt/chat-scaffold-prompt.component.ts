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
  ThinkStateScaffoldSpec,
} from '@org/llm-domain-thinkspace';

export type ScaffoldRequestView = PendingScaffoldRequest;

@Component({
  selector: 'llm-chat-scaffold-prompt',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-scaffold-prompt.component.html',
})
export class ChatScaffoldPromptComponent {
  public request = input.required<ScaffoldRequestView>();
  public containerReady = input<boolean>(false);

  public scaffoldDecided = output<ScaffoldDecisionPayload>();
  public configureRequested = output<ScaffoldRequestView>();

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

  public openFullConfiguration(): void {
    this.showUnsafeWarningDialog.set(false);
    this.configureRequested.emit(this.request());
  }

  public approvePrimary(): void {
    if (this.selectedRuntime() === 'container') {
      this.scaffoldDecided.emit({
        approved: true,
        selectedRuntime: 'container',
      });
      return;
    }

    this.scaffoldDecided.emit({
      approved: true,
      selectedRuntime: 'local',
      ...(this.spec().hasToolchain ? { localVerify: this.selectedLocalVerify() } : {}),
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