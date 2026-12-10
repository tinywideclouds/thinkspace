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
      { id: 'chat-2', name: 'Song of Release', createdAt: '2026-12-05T10:00:00Z' },
    ]);
    componentRef.setInput('activeChatId', 'chat-1');
    fixture.detectChanges();
  });

  it('selects existing conversations, formats dates, and creates a new conversation inline', () => {
    const selectSpy = vi.spyOn(component.chatSelected, 'emit');
    const createSpy = vi.spyOn(component.newChatCreated, 'emit');
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('2026-12-06');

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
});