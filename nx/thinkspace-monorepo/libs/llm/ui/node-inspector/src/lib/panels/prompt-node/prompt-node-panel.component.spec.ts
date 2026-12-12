import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';
import { MessageChatItem } from '@org/llm-domain-chat';
import { PromptNodePanelComponent } from './prompt-node-panel.component';

describe('PromptNodePanelComponent', () => {
  let fixture: ComponentFixture<PromptNodePanelComponent>;
  let componentRef: ComponentRef<PromptNodePanelComponent>;

  const ts = () => Temporal.Now.instant();

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [PromptNodePanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(PromptNodePanelComponent);
    componentRef = fixture.componentRef;
  });

  it('renders Full Prompt heading and content for prompt items', () => {
    const promptItem: MessageChatItem = {
      id: 'p-1',
      type: 'prompt',
      timestamp: ts(),
      tombstoned: false,
      content: 'Implement /math/add and /math/multiply',
    };
    componentRef.setInput('item', promptItem);
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Full Prompt');
    expect(text).toContain('Implement /math/add and /math/multiply');
  });

  it('renders System Event heading for system items', () => {
    const sysItem: MessageChatItem = {
      id: 's-1',
      type: 'system',
      timestamp: ts(),
      tombstoned: false,
      content: 'Generated 2 candidate branches.',
    };
    componentRef.setInput('item', sysItem);
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('System Event');
    expect(text).toContain('Generated 2 candidate branches.');
  });
});