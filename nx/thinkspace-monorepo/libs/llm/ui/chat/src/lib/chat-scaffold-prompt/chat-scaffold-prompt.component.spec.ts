import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ChatScaffoldPromptComponent } from './chat-scaffold-prompt.component';

describe('ChatScaffoldPromptComponent', () => {
  let component: ChatScaffoldPromptComponent;
  let fixture: ComponentFixture<ChatScaffoldPromptComponent>;
  let componentRef: ComponentRef<ChatScaffoldPromptComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatScaffoldPromptComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatScaffoldPromptComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('request', {
      targetThinkState: 'golang',
      reasoning: 'Initialize Go module and test runner',
      runtime: 'container',
      image: 'thinkspace/golang-plugin:latest',
      scaffoldDirectories: ['src', 'docs'],
    });
    fixture.detectChanges();
  });

  it('renders container runtime, Docker image, and scaffold directories', () => {
    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('golang');
    expect(text).toContain('Container Runtime');
    expect(text).toContain('thinkspace/golang-plugin:latest');
    expect(text).toContain('src/');
    expect(text).toContain('docs/');
  });

  it('emits true when approved and false when denied', () => {
    const emitSpy = vi.spyOn(component.scaffoldDecided, 'emit');

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('Approve'))?.click();
    expect(emitSpy).toHaveBeenCalledWith(true);

    buttons.find((b) => b.textContent?.includes('Deny'))?.click();
    expect(emitSpy).toHaveBeenCalledWith(false);
  });
});