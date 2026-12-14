import { ComponentFixture, TestBed } from '@angular/core/testing';
import { vi, describe, beforeEach, it, expect } from 'vitest';
import { DelegationStrategy } from '@org/llm-domain-chat';
import { ChatStrategyPromptComponent } from './chat-strategy-prompt.component';

describe('ChatStrategyPromptComponent', () => {
  let component: ChatStrategyPromptComponent;
  let fixture: ComponentFixture<ChatStrategyPromptComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatStrategyPromptComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatStrategyPromptComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('emits the selected strategy with autoAccept false by default and hides Adversarial Audit and Merge Disjoint when disabled', () => {
    const emitSpy = vi.spyOn(component.strategySelected, 'emit');

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).not.toContain('Adversarial Audit');
    expect(text).not.toContain('Merge Disjoint');

    component.select(DelegationStrategy.REFINE);

    expect(emitSpy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.REFINE,
      autoAccept: false,
    });
  });

  it('renders Merge Disjoint when canMerge is true and forwards autoAccept when toggled', () => {
    const emitSpy = vi.spyOn(component.strategySelected, 'emit');
    fixture.componentRef.setInput('canMerge', true);
    fixture.detectChanges();

    const checkbox = fixture.nativeElement.querySelector(
      'input[type="checkbox"]'
    ) as HTMLInputElement;
    checkbox.checked = true;
    checkbox.dispatchEvent(new Event('change'));
    fixture.detectChanges();

    const mergeBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b) =>
      (b as HTMLButtonElement).textContent?.includes('Merge Disjoint')
    ) as HTMLButtonElement;
    expect(mergeBtn).toBeTruthy();
    mergeBtn.click();

    expect(emitSpy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.MERGE,
      autoAccept: true,
    });
  });

  it('renders Adversarial Audit only when canChallenge is true and emits selected retention override', () => {
    const emitSpy = vi.spyOn(component.strategySelected, 'emit');

    fixture.componentRef.setInput('canChallenge', true);
    fixture.detectChanges();

    const retentionSelect = fixture.nativeElement.querySelector(
      'select[aria-label="Adversarial test retention"]'
    ) as HTMLSelectElement;
    expect(retentionSelect).toBeTruthy();

    retentionSelect.value = 'ephemeral';
    retentionSelect.dispatchEvent(new Event('change'));
    fixture.detectChanges();

    const auditBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b) =>
      (b as HTMLButtonElement).textContent?.includes('Adversarial Audit')
    ) as HTMLButtonElement;
    auditBtn.click();

    expect(emitSpy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.CHALLENGE,
      autoAccept: false,
      challengeRetention: 'ephemeral',
    });
  });

  it('displays a verification warning when hasVerificationFailure is true', () => {
    expect((fixture.nativeElement as HTMLElement).textContent).not.toContain(
      'Sub-agent verification failed'
    );

    fixture.componentRef.setInput('hasVerificationFailure', true);
    fixture.detectChanges();

    expect((fixture.nativeElement as HTMLElement).textContent).toContain(
      'Sub-agent verification failed. Review required.'
    );
  });
});