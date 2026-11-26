import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { FileViewerComponent } from './file-viewer.component';

describe('FileViewerComponent', () => {
  let component: FileViewerComponent;
  let fixture: ComponentFixture<FileViewerComponent>;
  let componentRef: ComponentRef<FileViewerComponent>;

  beforeEach(async () => {
    Object.assign(navigator, {
      clipboard: {
        writeText: vi.fn().mockResolvedValue(undefined),
      },
    });

    await TestBed.configureTestingModule({
      imports: [FileViewerComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(FileViewerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('path', 'src/internal/server/server.go');
    componentRef.setInput('status', 'modified');
    componentRef.setInput(
      'content',
      'package server\n\nfunc Start() string {\n\treturn ":8080"\n}\n'
    );
    componentRef.setInput('additions', 1);
    componentRef.setInput('deletions', 1);
    componentRef.setInput('blocks', [
      {
        kind: 'replaced',
        oldStart: 4,
        oldCount: 1,
        newStart: 4,
        newCount: 1,
        oldLines: ['\treturn ":3000"'],
        newLines: ['\treturn ":8080"'],
      },
    ]);

    fixture.detectChanges();
  });

  it('renders full updated file lines with change highlights and preserves viewMode across file changes', () => {
    expect(component.newLines()).toHaveLength(5);
    expect(component.newLines()[3].highlightKind).toBe('replaced');
    expect(component.newLines()[0].highlightKind).toBeNull();

    // Switch to stateful Old <-> New mode
    component.viewMode.set('split');
    fixture.detectChanges();

    expect(component.oldLines()[3].text).toBe('\treturn ":3000"');
    expect(component.newLines()[3].text).toBe('\treturn ":8080"');

    // Selecting another file on the sidebar updates inputs without resetting viewMode
    componentRef.setInput('path', 'src/go.mod');
    componentRef.setInput('status', 'added');
    componentRef.setInput('content', 'module example.com/app\n\ngo 1.24\n');
    componentRef.setInput('blocks', []);
    fixture.detectChanges();

    expect(component.viewMode()).toBe('split');
    expect(component.oldLines()).toEqual([]);
    expect(component.newLines()).toHaveLength(3);
  });

  it('copies full file content to clipboard and emits closed on [x] click or Escape', async () => {
    const writeSpy = vi.spyOn(navigator.clipboard, 'writeText');
    const closeSpy = vi.spyOn(component.closed, 'emit');

    await component.copyToClipboard();
    expect(writeSpy).toHaveBeenCalledWith(
      'package server\n\nfunc Start() string {\n\treturn ":8080"\n}\n'
    );
    expect(component.copied()).toBe(true);

    const closeBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Close file viewer"]'
    ) as HTMLButtonElement;
    closeBtn.click();
    expect(closeSpy).toHaveBeenCalledTimes(1);

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    expect(closeSpy).toHaveBeenCalledTimes(2);
  });
});