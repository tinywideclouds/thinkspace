import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ChatStrategyPromptComponent } from './chat-strategy-prompt.component';
import { DelegationStrategy } from '@org/llm-core-facade';
import { vi, describe, beforeEach, it, expect } from 'vitest';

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

  it('should emit the selected strategy with autoAccept false by default and hide Adversarial Audit when canChallenge is false', () => {
    const emitSpy = vi.spyOn(component.strategySelected, 'emit');

    expect((fixture.nativeElement as HTMLElement).textContent).not.toContain('Adversarial Audit');

    component.select(DelegationStrategy.REFINE);

    expect(emitSpy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.REFINE,
      autoAccept: false,
    });
  });

  it('should emit autoAccept true when toggled before selecting REFINE', () => {
    const emitSpy = vi.spyOn(component.strategySelected, 'emit');
    const checkbox = fixture.nativeElement.querySelector(
      'input[type="checkbox"]'
    ) as HTMLInputElement;

    checkbox.checked = true;
    checkbox.dispatchEvent(new Event('change'));
    fixture.detectChanges();

    component.select(DelegationStrategy.REFINE);

    expect(emitSpy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.REFINE,
      autoAccept: true,
    });
  });

  it('should render Adversarial Audit only when canChallenge is true and emit selected retention override', () => {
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
    ).find((b: any) => b.textContent?.includes('Adversarial Audit')) as HTMLButtonElement;
    auditBtn.click();

    expect(emitSpy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.CHALLENGE,
      autoAccept: false,
      challengeRetention: 'ephemeral',
    });
  });

  it('should display a verification warning when hasVerificationFailure is true', () => {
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