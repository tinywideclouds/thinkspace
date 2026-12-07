import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ChatFallbackPromptComponent } from './chat-fallback-prompt.component';

describe('ChatFallbackPromptComponent', () => {
  let component: ChatFallbackPromptComponent;
  let fixture: ComponentFixture<ChatFallbackPromptComponent>;
  let componentRef: ComponentRef<ChatFallbackPromptComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatFallbackPromptComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatFallbackPromptComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('request', {
      spaceId: 'epic-nodes',
      chatId: 'chat-1',
      role: 'manager',
      primaryModel: 'gemini-4-carbon',
      fallbackModel: 'gemini-4-hydrogen',
      reason: 'http2: timeout awaiting response headers',
    });
    fixture.detectChanges();
  });

  it('renders primary and fallback models and emits retry_primary or use_fallback with selected lease scope', () => {
    const emitSpy = vi.spyOn(component.fallbackDecided, 'emit');
    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('gemini-4-carbon');
    expect(text).toContain('gemini-4-hydrogen');
    expect(text).toContain('timeout awaiting response headers');

    component.selectedScope.set('next_hour');
    fixture.detectChanges();

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('Try fallback'))?.click();
    expect(emitSpy).toHaveBeenCalledWith({
      action: 'use_fallback',
      scope: 'next_hour',
    });

    buttons.find((b) => b.textContent?.includes('Retry gemini-4-carbon'))?.click();
    expect(emitSpy).toHaveBeenCalledWith({
      action: 'retry_primary',
      scope: 'ask',
    });
  });
});