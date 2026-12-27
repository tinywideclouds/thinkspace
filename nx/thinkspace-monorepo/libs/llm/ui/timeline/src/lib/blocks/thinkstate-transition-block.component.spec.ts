import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ThinkStateTransitionBlockComponent } from './thinkstate-transition-block.component';

describe('ThinkStateTransitionBlockComponent', () => {
  let component: ThinkStateTransitionBlockComponent;
  let fixture: ComponentFixture<ThinkStateTransitionBlockComponent>;
  let componentRef: ComponentRef<ThinkStateTransitionBlockComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ThinkStateTransitionBlockComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ThinkStateTransitionBlockComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('renders scaffolded ThinkState, posture badge, and non-main sourceRoot, and emits inspectRequested when clicked', async () => {
    const inspectSpy = vi.spyOn(component.inspectRequested, 'emit');

    componentRef.setInput(
      'content',
      'Scaffolded typescript ThinkState (local · verify: none)'
    );
    componentRef.setInput('metadata', {
      event_kind: 'thinkstate_transition',
      from_think_state: 'intake',
      to_think_state: 'typescript',
      source_root: 'ng-ui',
      runtime: 'local',
      local_verify: 'none',
      config_path: '/space/chats/configs/typescript.yaml',
    });

    await fixture.whenStable();
    fixture.detectChanges();

    const btn = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
    expect(btn.textContent).toContain('Scaffolded');
    expect(btn.textContent).toContain('typescript');
    expect(btn.textContent).toContain('ng-ui');
    expect(btn.textContent).toContain('Draft');
    expect(btn.textContent).toContain('Configure');

    btn.click();
    expect(inspectSpy).toHaveBeenCalledWith({
      thinkState: 'typescript',
      sourceRoot: 'ng-ui',
    });
  });
});