import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ChatListPanelComponent } from './chat-list-panel.component';

describe('ChatListPanelComponent', () => {
  let component: ChatListPanelComponent;
  let fixture: ComponentFixture<ChatListPanelComponent>;
  let componentRef: ComponentRef<ChatListPanelComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatListPanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatListPanelComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('chats', [
      { id: 'chat-1', name: 'Hurrian Music', createdAt: '2026-12-06T10:00:00Z' },
      {
        id: 'chat-2',
        name: 'Song of Release',
        createdAt: '2026-12-05T10:00:00Z',
        sourceRoot: 'ugarit-texts',
        activeThinkState: 'concept',
      },
    ]);
    componentRef.setInput('activeChatId', 'chat-1');
    fixture.detectChanges();
  });

  it('selects existing conversations, formats dates, and creates a new conversation inline', () => {
    const selectSpy = vi.spyOn(component.chatSelected, 'emit');
    const createSpy = vi.spyOn(component.newChatCreated, 'emit');
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('2026-12-06');
    expect(host.textContent).toContain('ugarit-texts');

    const songBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Song of Release')
    ) as HTMLButtonElement;
    songBtn.click();
    expect(selectSpy).toHaveBeenCalledWith('chat-2');

    const newBtn = host.querySelector(
      'button[aria-label="New conversation"]'
    ) as HTMLButtonElement;
    newBtn.click();
    fixture.detectChanges();

    const inputEl = host.querySelector(
      'input[aria-label="New chat title"]'
    ) as HTMLInputElement;
    inputEl.value = 'Illuyanka Myth';
    inputEl.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const createBtn = Array.from(host.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === 'Create'
    ) as HTMLButtonElement;
    createBtn.click();
    expect(createSpy).toHaveBeenCalledWith('Illuyanka Myth');
  });

  it('opens the options expander and emits newConfiguredChatCreated with sourceRoot, activeThinkState, and focusPrompt', () => {
    const configuredSpy = vi.spyOn(component.newConfiguredChatCreated, 'emit');
    componentRef.setInput('roots', [
      { id: 'main', name: 'Main', thinkStates: ['golang'] },
      { id: 'ng-ui', name: 'Angular UI', thinkStates: ['typescript'] },
    ]);
    componentRef.setInput('availableThinkStates', ['concept', 'golang', 'typescript']);
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    const optsBtn = host.querySelector(
      'button[aria-label="New conversation with options"]'
    ) as HTMLButtonElement;
    optsBtn.click();
    fixture.detectChanges();

    const titleInput = host.querySelector(
      'input[aria-label="New chat title"]'
    ) as HTMLInputElement;
    titleInput.value = 'Signals Refactor';
    titleInput.dispatchEvent(new Event('input'));

    const rootSelect = host.querySelector(
      'select[aria-label="New chat source root"]'
    ) as HTMLSelectElement;
    rootSelect.value = 'ng-ui';
    rootSelect.dispatchEvent(new Event('change'));

    const tsSelect = host.querySelector(
      'select[aria-label="New chat ThinkState"]'
    ) as HTMLSelectElement;
    tsSelect.value = 'typescript';
    tsSelect.dispatchEvent(new Event('change'));

    const focusArea = host.querySelector(
      'textarea[aria-label="New chat focus prompt"]'
    ) as HTMLTextAreaElement;
    focusArea.value = 'Focus on libs/llm/ui components.';
    focusArea.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const createBtn = Array.from(host.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === 'Create'
    ) as HTMLButtonElement;
    createBtn.click();

    expect(configuredSpy).toHaveBeenCalledWith({
      name: 'Signals Refactor',
      sourceRoot: 'ng-ui',
      activeThinkState: 'typescript',
      focusPrompt: 'Focus on libs/llm/ui components.',
    });
  });
});