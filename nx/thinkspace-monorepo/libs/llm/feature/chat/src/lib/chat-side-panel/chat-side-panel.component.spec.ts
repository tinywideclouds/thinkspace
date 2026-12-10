import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { CognitiveStore, FlowState, FlowStore, LogItem } from '@org/llm-state-chat';
import { DeskComponent } from '@org/llm-ui-workbench';
import { FlowTrackerComponent } from '@org/llm-ui-flow';
import { ChatSidePanelComponent } from './chat-side-panel.component';

describe('ChatSidePanelComponent', () => {
  let component: ChatSidePanelComponent;
  let fixture: ComponentFixture<ChatSidePanelComponent>;

  const manualClearLogsSpy = vi.fn();
  const retainLogsSig = signal(false);
  const toggleRetainLogsSpy = vi.fn(() => retainLogsSig.update((v) => !v));

  beforeEach(async () => {
    vi.clearAllMocks();
    retainLogsSig.set(false);

    await TestBed.configureTestingModule({
      imports: [ChatSidePanelComponent],
      providers: [
        {
          provide: CognitiveStore,
          useValue: {
            activeWorkbench: signal([
              { path: 'docs/hurrian-hymn-6.md', level: 'injected', tokenCount: 180 },
            ]),
          },
        },
        {
          provide: FlowStore,
          useValue: {
            systemLogs: signal<LogItem[]>([]),
            flowStates: signal(new Map<string, FlowState>()),
            retainLogs: retainLogsSig,
            toggleRetainLogs: toggleRetainLogsSpy,
            manualClearLogs: manualClearLogsSpy,
          },
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatSidePanelComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('emits workbenchFileRequested on Desk file selection and wires FlowTracker log controls', () => {
    const fileSpy = vi.spyOn(component.workbenchFileRequested, 'emit');

    const deskDebug = fixture.debugElement.query(By.directive(DeskComponent));
    (deskDebug.componentInstance as DeskComponent).fileSelected.emit('docs/hurrian-hymn-6.md');
    expect(fileSpy).toHaveBeenCalledWith('docs/hurrian-hymn-6.md');

    const trackerDebug = fixture.debugElement.query(By.directive(FlowTrackerComponent));
    (trackerDebug.componentInstance as FlowTrackerComponent).toggleRetainLogs.emit();
    expect(toggleRetainLogsSpy).toHaveBeenCalledTimes(1);
    expect(retainLogsSig()).toBe(true);

    (trackerDebug.componentInstance as FlowTrackerComponent).manualClearLogs.emit();
    expect(manualClearLogsSpy).toHaveBeenCalledTimes(1);
  });
});