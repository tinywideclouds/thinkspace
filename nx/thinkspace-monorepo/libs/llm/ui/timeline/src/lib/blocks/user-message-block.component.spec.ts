import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef, signal, WritableSignal } from '@angular/core';
import { UserMessageBlockComponent } from './user-message-block.component';
import { TimelineFacade } from '../timeline.facade';
import { ChatConnectionService } from '@org/llm-state-chat';
import { describe, beforeEach, it, expect, vi } from 'vitest';

describe('UserMessageBlockComponent', () => {
  let component: UserMessageBlockComponent;
  let fixture: ComponentFixture<UserMessageBlockComponent>;
  let componentRef: ComponentRef<UserMessageBlockComponent>;
  let mockFacade: {
    isEditMode: WritableSignal<boolean>;
    unansweredTailPromptId: WritableSignal<string | null>;
    toggleEditMode: ReturnType<typeof vi.fn>;
  };
  let mockConnection: {
    inlineEdit: ReturnType<typeof vi.fn>;
    forkChat: ReturnType<typeof vi.fn>;
    retryTurn: ReturnType<typeof vi.fn>;
  };

  beforeEach(async () => {
    mockFacade = {
      isEditMode: signal(false),
      unansweredTailPromptId: signal<string | null>(null),
      toggleEditMode: vi.fn(),
    };

    mockConnection = {
      inlineEdit: vi.fn(),
      forkChat: vi.fn(),
      retryTurn: vi.fn(),
    };

    await TestBed.configureTestingModule({
      imports: [UserMessageBlockComponent],
      providers: [
        { provide: TimelineFacade, useValue: mockFacade },
        { provide: ChatConnectionService, useValue: mockConnection },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(UserMessageBlockComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('id', 'msg-123');
    componentRef.setInput('content', 'Hello World');

    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('should render the provided content', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Hello World');
    expect(compiled.textContent).not.toContain('Transitioned to:');
  });

  it('should render the transitioned_to metadata badge if present', () => {
    componentRef.setInput('metadata', { transitioned_to: 'golang' });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('⚡ Transitioned to: golang');
  });

  it('renders attached Wikipedia context chips in the region directly under the user bubble', () => {
    componentRef.setInput('metadata', {
      context_sources: JSON.stringify([
        {
          kind: 'wikipedia',
          title: 'Epic of Gilgamesh',
          url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
          description: 'Epic poem from ancient Mesopotamia',
        },
      ]),
    });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    const region = compiled.querySelector('[aria-label="Attached context sources"]') as HTMLElement;
    expect(region).toBeTruthy();

    const link = region.querySelector('a') as HTMLAnchorElement;
    expect(link).toBeTruthy();
    expect(link.getAttribute('href')).toBe('https://en.wikipedia.org/wiki/Epic_of_Gilgamesh');
    expect(link.textContent).toContain('W');
    expect(link.textContent).toContain('Epic of Gilgamesh');
  });

  it('should render (!) Retry action on failed metadata or reloaded unanswered tail prompt and call retryTurn', () => {
    componentRef.setInput('metadata', {
      delivery_status: 'failed',
      delivery_error: 'Error 503: high demand',
    });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Not delivered');
    expect(compiled.textContent).toContain('Error 503: high demand');

    const retryBtn = compiled.querySelector(
      'button[aria-label="Retry unanswered prompt"]'
    ) as HTMLButtonElement;
    expect(retryBtn).toBeTruthy();
    retryBtn.click();
    expect(mockConnection.retryTurn).toHaveBeenCalledWith('msg-123');

    componentRef.setInput('metadata', {});
    mockFacade.unansweredTailPromptId.set('msg-123');
    fixture.detectChanges();
    expect(compiled.textContent).toContain('No response');
  });

  it('should not display edit actions when edit mode is false and prompt is answered', () => {
    const buttons = fixture.nativeElement.querySelectorAll('button');
    expect(buttons.length).toBe(0);
  });

  it('should display edit and fork actions when edit mode is active', () => {
    mockFacade.isEditMode.set(true);
    fixture.detectChanges();

    const buttons = fixture.nativeElement.querySelectorAll('button');
    expect(buttons.length).toBe(2);
    expect(buttons[0].textContent).toContain('Edit');
    expect(buttons[1].textContent).toContain('Fork');
  });

  it('should swap to inline composer on Edit and exit cleanly when Cancel is clicked', () => {
    mockFacade.isEditMode.set(true);
    fixture.detectChanges();

    const editBtn = fixture.nativeElement.querySelectorAll('button')[0];
    editBtn.click();
    fixture.detectChanges();

    expect(component.isEditing()).toBe(true);
    const composer = fixture.nativeElement.querySelector('llm-inline-edit-composer') as HTMLElement;
    expect(composer).toBeTruthy();

    const cancelBtn = composer.querySelectorAll('button')[0] as HTMLButtonElement;
    cancelBtn.click();
    fixture.detectChanges();

    expect(component.isEditing()).toBe(false);
    expect(fixture.nativeElement.querySelector('llm-inline-edit-composer')).toBeNull();
  });

  it('should execute inline edit and exit mode on save', () => {
    component.isEditing.set(true);
    fixture.detectChanges();

    component.onSave('Updated prompt');

    expect(mockConnection.inlineEdit).toHaveBeenCalledWith('msg-123', 'Updated prompt');
    expect(component.isEditing()).toBe(false);
    expect(mockFacade.toggleEditMode).toHaveBeenCalled();
  });
});