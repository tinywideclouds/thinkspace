import { Component } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { NodeInspectorShellComponent } from './node-inspector-shell.component';

@Component({
  standalone: true,
  imports: [NodeInspectorShellComponent],
  template: `
    <ui-node-inspector-shell
      title="Catalyst Prompt"
      typeLabel="node:event"
      nodeId="0195f1a2-9999"
      (closed)="onClose()"
    >
      <button inspectorHeaderActions type="button">Custom Action</button>
      <p>Body payload</p>
    </ui-node-inspector-shell>
  `,
})
class HostComponent {
  onClose = vi.fn();
}

describe('NodeInspectorShellComponent', () => {
  let fixture: ComponentFixture<HostComponent>;
  let host: HostComponent;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [HostComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(HostComponent);
    host = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('renders type badge, truncated nodeId, projected header actions, body content, and emits closed', () => {
    const el = fixture.nativeElement as HTMLElement;
    expect(el.textContent).toContain('node:event');
    expect(el.textContent).toContain('0195f1a2');
    expect(el.textContent).toContain('Catalyst Prompt');
    expect(el.textContent).toContain('Custom Action');
    expect(el.textContent).toContain('Body payload');

    const closeBtn = el.querySelector(
      'button[aria-label="Close inspector"]',
    ) as HTMLButtonElement;
    closeBtn.click();
    expect(host.onClose).toHaveBeenCalledTimes(1);
  });
});