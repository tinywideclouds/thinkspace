import { Component, inject } from '@angular/core';
import { CommonModule } from '@angular/common';
import { 
  ChatConnectionService, 
  FlowStore, 
  CognitiveStore,
  ThinkspaceStateService 
} from '@org/llm-state-chat';
import { 
  ChatInputComponent, 
  FlowTrackerComponent,
  FlowInspectorComponent,
  ContextInspectorComponent,
  ChatHeaderComponent
} from '@org/llm-ui-core';
import { TimelineFacade, LinearFeedComponent } from '@org/llm-ui-timeline';
import { CognitiveGraphComponent } from '@org/llm-ui-cognitive-graph';
import { FocusHudComponent } from '@org/llm-ui-hud';
import { DeskComponent } from '@org/llm-ui-workbench';
import { FlowGraphManagerComponent } from '@org/llm-ui-flow-graph';

@Component({
  selector: 'llm-chat-container',
  standalone: true,
  imports: [
    CommonModule,
    ChatInputComponent,
    FlowTrackerComponent,
    FlowInspectorComponent,
    ContextInspectorComponent,
    ChatHeaderComponent,
    LinearFeedComponent,
    CognitiveGraphComponent,
    FocusHudComponent,
    DeskComponent,
    FlowGraphManagerComponent,
  ],
  templateUrl: './chat-container.component.html',
  styleUrl: './chat-container.component.scss',
  host: {
    class: 'block h-full w-full relative'
  }
})
export class ChatContainerComponent {
  public connection = inject(ChatConnectionService);
  public flow = inject(FlowStore);
  public cognitive = inject(CognitiveStore);
  public workspaceState = inject(ThinkspaceStateService);
  public timelineFacade = inject(TimelineFacade);

  onSpaceSelected(spaceId: string) {
    this.workspaceState.loadChats(spaceId);
    this.connection.clearSession();
  }

  onChatSelected(chatId: string) {
    this.workspaceState.activeChatId.set(chatId);
    this.connection.clearSession();
  }

  onNewChatRequested() {
    const name = prompt('Enter a name for the new chat (or leave blank for auto):');
    if (name !== null) { 
      this.workspaceState.createChat(name);
      this.connection.clearSession();
    }
  }
}