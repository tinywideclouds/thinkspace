import {
  ChangeDetectionStrategy,
  Component,
  afterNextRender,
  inject,
} from '@angular/core';
import { ChatConnectionService } from '@org/llm-state-chat';
import { ThinkspaceShellComponent } from '@org/llm-feature-thinkspace';
import { LoggerService } from '@org/core-logger';

@Component({
  selector: 'app-root',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [ThinkspaceShellComponent],
  templateUrl: './app.html',
})
export class AppComponent {
  protected readonly connection = inject(ChatConnectionService);
  private readonly logger = inject(LoggerService);

  constructor() {
    afterNextRender(() => {
      this.logger.info('AppComponent', '🛡️ Initializing Chat Application...');
      const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const wsUrl = `${protocol}//${window.location.host}/ws`;
      this.connection.connect(wsUrl);
    });
  }
}