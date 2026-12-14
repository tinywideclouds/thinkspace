import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import {
  FILE_VIEWER_FONT_SCALE_KEY,
  FILE_VIEWER_PANEL_ZOOM_KEY,
  FileViewerComponent,
  extractMarkdownFrontmatter,
  formatLeftEllipsisPath,
} from './file-viewer.component';
import {
  UI_PREFERENCES_STORAGE_KEY,
  loadUiPreferences,
} from '../preferences/ui-preferences';

describe('FileViewerComponent', () => {
  let component: FileViewerComponent;
  let fixture: ComponentFixture<FileViewerComponent>;
  let componentRef: ComponentRef<FileViewerComponent>;

  beforeEach(async () => {
    globalThis.localStorage?.removeItem(UI_PREFERENCES_STORAGE_KEY);
    globalThis.localStorage?.removeItem(FILE_VIEWER_FONT_SCALE_KEY);
    globalThis.localStorage?.removeItem(FILE_VIEWER_PANEL_ZOOM_KEY);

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

    componentRef.setInput(
      'path',
      'src/internal/session/turn/deeply/nested/turn_executor.go'
    );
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

  it('keeps path on the left, places Full/Exit on the right, and suppresses Close (×) when closable is false', async () => {
    expect(
      formatLeftEllipsisPath(
        'src/internal/session/turn/deeply/nested/turn_executor.go',
        28
      )
    ).toBe('…/nested/turn_executor.go');

    const host = fixture.nativeElement as HTMLElement;
    const header = host.querySelector('header') as HTMLElement;
    const headerButtons = Array.from(header.querySelectorAll('button'));

    expect(headerButtons[0].getAttribute('aria-label')).toContain('Copy path ');
    expect(
      headerButtons[headerButtons.length - 2].getAttribute('aria-label')
    ).toBe('Full screen');
    expect(
      headerButtons[headerButtons.length - 1].getAttribute('aria-label')
    ).toBe('Close file viewer');

    componentRef.setInput('closable', false);
    fixture.detectChanges();
    expect(host.querySelector('button[aria-label="Close file viewer"]')).toBeNull();
    expect(host.querySelector('button[aria-label="Full screen"]')).toBeTruthy();

    const writeSpy = vi.spyOn(navigator.clipboard, 'writeText');
    const copyPathBtn = host.querySelector(
      'button[aria-label^="Copy path "]'
    ) as HTMLButtonElement;
    copyPathBtn.click();
    await fixture.whenStable();

    expect(writeSpy).toHaveBeenCalledWith(
      'src/internal/session/turn/deeply/nested/turn_executor.go'
    );

    component.setMode('split');
    fixture.detectChanges();
    expect(component.oldLines()[3].text).toBe('\treturn ":3000"');
    expect(component.newLines()[3].text).toBe('\treturn ":8080"');
  });

  it('renders Markdown Preview in both docked and Full Screen modes, hides Close (×) in Full Screen, persists Markdown defaultMode & zoom preferences, and steps down on Escape even when hydrated fullScreen=true', () => {
    const mdDoc = [
      '---',
      'title: "Hurrian Hymn No. 6"',
      'overview: "Oldest substantially complete notated song from Ugarit."',
      'tags: ["hurrian", "music", "ugarit"]',
      '---',
      '## Musical Notation',
      'Played on a **9-stringed** *sammûm* lyre.',
    ].join('\n');

    const parsed = extractMarkdownFrontmatter(mdDoc);
    expect(parsed.title).toBe('Hurrian Hymn No. 6');
    expect(parsed.tags).toEqual(['hurrian', 'music', 'ugarit']);

    componentRef.setInput('path', 'docs/hurrians/hurrian-hymn-6.md');
    componentRef.setInput('status', 'added');
    componentRef.setInput('content', mdDoc);
    componentRef.setInput('blocks', []);
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(component.isFullScreen()).toBe(false);
    expect(component.viewMode()).toBe('preview');
    expect(host.querySelector('ui-markdown')).toBeTruthy();
    expect(host.textContent).toContain('Hurrian Hymn No. 6');

    component.setMode('new');
    fixture.detectChanges();
    expect(loadUiPreferences().fileViewer.defaultModes.markdown).toBe('new');

    component.setMode('split');
    expect(loadUiPreferences().fileViewer.defaultModes.markdown).toBe('new');

    component.setMode('preview');
    componentRef.setInput('fullScreen', true);
    fixture.detectChanges();

    expect(component.isFullScreen()).toBe(true);
    expect(host.querySelector('button[aria-label="Close file viewer"]')).toBeNull();
    expect(host.querySelector('button[aria-label="Exit full screen"]')).toBeTruthy();

    const initialWidthRem = component.previewPanelMaxWidthRem();
    const incFontBtn = host.querySelector(
      'button[aria-label="Increase font size"]'
    ) as HTMLButtonElement;
    incFontBtn.click();
    fixture.detectChanges();

    expect(component.fontScale()).toBe(110);
    expect(loadUiPreferences().fileViewer.fontScale).toBe(110);
    expect(component.previewPanelMaxWidthRem()).toBe(initialWidthRem);

    const zoomInBtn = host.querySelector(
      'button[aria-label="Zoom in panel"]'
    ) as HTMLButtonElement;
    zoomInBtn.click();
    fixture.detectChanges();

    expect(component.panelZoom()).toBe(115);
    expect(loadUiPreferences().fileViewer.panelZoom).toBe(115);
    expect(component.previewPanelMaxWidthRem()).toBeGreaterThan(initialWidthRem);

    const fullScreenSpy = vi.spyOn(component.fullScreenChange, 'emit');
    const closeSpy = vi.spyOn(component.closed, 'emit');

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    fixture.detectChanges();

    expect(component.isFullScreen()).toBe(false);
    expect(fullScreenSpy).toHaveBeenCalledWith(false);
    expect(closeSpy).not.toHaveBeenCalled();
    expect(host.querySelector('button[aria-label="Close file viewer"]')).toBeTruthy();

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    expect(closeSpy).toHaveBeenCalledTimes(1);
  });
});