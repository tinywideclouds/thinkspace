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

export type ScaffoldRequestView = Omit<PendingScaffoldRequest, 'runtime'> & {
  runtime?: RuntimeKind | string;
};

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

  public isContainerRecommended = computed<boolean>(
    () => (this.request().runtime || '').toLowerCase() === 'container'
  );

  public directories = computed<string[]>(
    () => this.request().scaffoldDirectories ?? []
  );

  public skippedCommands = computed<string[]>(
    () => this.request().skippedInLocalSafeCommands ?? []
  );

  public hasUnsafeLocalCommands = computed<boolean>(
    () =>
      Boolean(this.request().supportsLocalSafeMode) ||
      this.skippedCommands().length > 0
  );

  public showSafeLocalSwitch = computed<boolean>(
    () => !this.containerReady() && this.hasUnsafeLocalCommands()
  );

  public safeLocalEnabled = linkedSignal<ScaffoldRequestView, boolean>({
    source: this.request,
    computation: (req) => {
      if (req.defaultLocalSafeMode !== undefined) {
        return Boolean(req.defaultLocalSafeMode);
      }
      return (
        Boolean(req.supportsLocalSafeMode) ||
        (req.skippedInLocalSafeCommands?.length ?? 0) > 0
      );
    },
  });

  public showUnsafeWarningDialog = signal<boolean>(false);

  public hasInfrastructureDetails = computed<boolean>(
    () =>
      Boolean(this.request().image) ||
      this.directories().length > 0 ||
      Boolean(this.request().configTargetPath)
  );

  public onSafeLocalCheckboxChange(event: Event): void {
    const inputEl = event.target as HTMLInputElement;
    if (inputEl.checked) {
      this.safeLocalEnabled.set(true);
      this.showUnsafeWarningDialog.set(false);
      return;
    }

    // Keep Safe Local checked until the user explicitly confirms the unsafe-host warning dialog.
    inputEl.checked = true;
    this.showUnsafeWarningDialog.set(true);
  }

  public confirmUnsafeLocalMode(): void {
    this.safeLocalEnabled.set(false);
    this.showUnsafeWarningDialog.set(false);
  }

  public cancelUnsafeLocalMode(): void {
    this.safeLocalEnabled.set(true);
    this.showUnsafeWarningDialog.set(false);
  }

  public openFullConfiguration(): void {
    this.showUnsafeWarningDialog.set(false);
    this.configureRequested.emit(this.request());
  }

  public approvePrimary(): void {
    if (this.containerReady() && this.isContainerRecommended()) {
      this.scaffoldDecided.emit({
        approved: true,
        selectedRuntime: 'container',
        localSafeMode: false,
      });
      return;
    }

    if (!this.showSafeLocalSwitch() && this.isContainerRecommended()) {
      this.scaffoldDecided.emit({
        approved: true,
        selectedRuntime: 'container',
        localSafeMode: false,
      });
      return;
    }

    this.scaffoldDecided.emit({
      approved: true,
      selectedRuntime: 'local',
      localSafeMode: this.showSafeLocalSwitch() ? this.safeLocalEnabled() : false,
    });
  }

  public approveSafeWhilePreparingContainer(): void {
    this.scaffoldDecided.emit({
      approved: true,
      selectedRuntime: 'local',
      localSafeMode: true,
      prepareContainerInBackground: true,
    });
  }

  public deny(): void {
    this.scaffoldDecided.emit({ approved: false });
  }
}