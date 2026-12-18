import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

export type ThinkspaceSurfaceMode = 'chat' | 'workbench';

@Component({
  selector: 'llm-thinkspace-header',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './thinkspace-header.component.html',
  host: { class: 'block shrink-0 z-30' },
})
export class ThinkspaceHeaderComponent {
  public activeSpaceLabel = input<string>('Select ThinkSpace');
  public isSpacePickerOpen = input<boolean>(false);
  public activeSurface = input<ThinkspaceSurfaceMode>('chat');
  public activeChatLabel = input<string>('Conversations');
  public workbenchSourceRoot = input<string>('main');
  public workbenchRef = input<string>('main');
  public tagFilterMode = input<'visual' | 'context'>('visual');
  public viewMode = input<'linear' | 'cognitive'>('linear');
  public isEditMode = input<boolean>(false);
  public isBadgerExplorerOpen = input<boolean>(false);
  public connected = input<boolean>(false);

  public spacePickerToggled = output<void>();
  public conversationsDrawerRequested = output<void>();
  public surfaceChanged = output<ThinkspaceSurfaceMode>();
  public tagFilterModeChanged = output<'visual' | 'context'>();
  public viewModeChanged = output<'linear' | 'cognitive'>();
  public focusModeToggled = output<void>();
  public editModeToggled = output<void>();
  public badgerExplorerRequested = output<void>();
  public settingsRequested = output<void>();
}