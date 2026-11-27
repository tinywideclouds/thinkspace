import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';
import { MessageChatItem } from '@org/llm-state-chat';
import { ModelNodePanelComponent } from './model-node-panel.component';

describe('ModelNodePanelComponent', () => {
  let fixture: ComponentFixture<ModelNodePanelComponent>;
  let componentRef: ComponentRef<ModelNodePanelComponent>;

  const ts = () => Temporal.Now.instant();

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ModelNodePanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ModelNodePanelComponent);
    componentRef = fixture.componentRef;
  });

  it('renders structured Agent Reasoning, Proposed Patches, and optional failure diagnostics', () => {
    const workerModel: MessageChatItem = {
      id: 'm-1',
      type: 'model',
      timestamp: ts(),
      tombstoned: false,
      content: JSON.stringify({
        thought: 'Separating handler logic from HTTP mux wiring',
        patches: [
          { file: 'src/internal/handler/math.go', action: 'full_replace' },
          { file: 'src/cmd/server/routes.go', action: 'replace_function' },
        ],
      }),
    };

    componentRef.setInput('item', workerModel);
    componentRef.setInput('failureTrace', 'Patch Error: missing function registerRoutes');
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Patch / Verification Diagnostics');
    expect(text).toContain('Patch Error: missing function registerRoutes');
    expect(text).toContain('Agent Reasoning');
    expect(text).toContain('Separating handler logic from HTTP mux wiring');
    expect(text).toContain('Proposed Patches (2)');
    expect(text).toContain('src/internal/handler/math.go');
    expect(text).toContain('replace_function');
  });

  it('renders Markdown response when content is prose rather than worker patch JSON', () => {
    const managerModel: MessageChatItem = {
      id: 'm-2',
      type: 'model',
      timestamp: ts(),
      tombstoned: false,
      content: '### Summary\nAll unit tests **passed**.',
    };

    componentRef.setInput('item', managerModel);
    fixture.detectChanges();

    const el = fixture.nativeElement as HTMLElement;
    expect(el.textContent).toContain('Full Response');
    expect(el.querySelector('llm-markdown')).toBeTruthy();
    expect(el.innerHTML).toContain('<strong>passed</strong>');
  });
});