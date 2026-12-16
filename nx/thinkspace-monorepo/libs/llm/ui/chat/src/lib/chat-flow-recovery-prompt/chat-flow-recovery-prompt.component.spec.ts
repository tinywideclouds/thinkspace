import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ChatFlowRecoveryPromptComponent } from './chat-flow-recovery-prompt.component';

describe('ChatFlowRecoveryPromptComponent', () => {
  let component: ChatFlowRecoveryPromptComponent;
  let fixture: ComponentFixture<ChatFlowRecoveryPromptComponent>;
  let componentRef: ComponentRef<ChatFlowRecoveryPromptComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatFlowRecoveryPromptComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatFlowRecoveryPromptComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('request', {
      prompt: 'Automatic flow retry failed: 429 RESOURCE_EXHAUSTED.',
      failedPackages: [
        {
          id: 'agent-1',
          title: 'agent-1',
          instruction: 'Create sumerian/ur-3/code-of-ur-nammu.md',
          dependsOn: [],
          targetFiles: ['sumerian/ur-3/code-of-ur-nammu.md'],
          agentCount: 1,
          requireGate: false,
          status: 'failed',
          failureTrace: 'Error 429: RESOURCE_EXHAUSTED',
          attempt: 2,
        },
      ],
    });
    fixture.detectChanges();
  });

  it('renders failed task summary and emits retry with optional guidance or skip on cancel', () => {
    const emitSpy = vi.spyOn(component.recoveryDecided, 'emit');
    const host = fixture.nativeElement as HTMLElement;
    const text = host.textContent || '';

    expect(text).toContain('Automatic Flow Retry Failed');
    expect(text).toContain('1 task affected');
    expect(text).toContain('sumerian/ur-3/code-of-ur-nammu.md');
    expect(text).toContain('Error 429: RESOURCE_EXHAUSTED');

    const inputEl = host.querySelector(
      'input[aria-label="Optional recovery guidance"]'
    ) as HTMLInputElement;
    inputEl.value = 'Quota topped up';
    inputEl.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const buttons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.includes('Retry Flow Tasks'))?.click();

    expect(emitSpy).toHaveBeenCalledWith({
      action: 'retry',
      targetPackageIds: ['agent-1'],
      guidance: 'Quota topped up',
    });

    buttons.find((b) => b.textContent?.includes('Cancel Flow'))?.click();
    expect(emitSpy).toHaveBeenCalledWith({
      action: 'skip',
      targetPackageIds: ['agent-1'],
      guidance: 'Quota topped up',
    });
  });
});