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

describe('FileViewerComponent', () => {
  let component: FileViewerComponent;
  let fixture: ComponentFixture<FileViewerComponent>;
  let componentRef: ComponentRef<FileViewerComponent>;

  beforeEach(async () => {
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

  it('truncates long paths from the left keeping filename visible, copies full path on click, and hides full-screen controls when docked', async () => {
    expect(
      formatLeftEllipsisPath(
        'src/internal/session/turn/deeply/nested/turn_executor.go',
        28
      )
    ).toBe('…/nested/turn_executor.go');

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('…/nested/turn_executor.go');
    expect(host.querySelector('button[aria-label="Increase font size"]')).toBeNull();
    expect(host.querySelector('button[aria-label="Zoom in panel"]')).toBeNull();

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

  it('keeps Markdown in raw code view when docked, unlocks rendered Preview + A± + Panel Width Zoom in Full Screen, and steps down on Escape', () => {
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
    // Docked mode stays compact in raw source view without Preview/Font/Zoom buttons
    expect(component.isFullScreen()).toBe(false);
    expect(component.viewMode()).toBe('new');
    expect(host.querySelector('llm-markdown')).toBeNull();

    // Enter Full Screen -> unlocks Preview, A-/A+ (preserves width), and Zoom -/+ (widens panel)
    const fullBtn = host.querySelector(
      'button[aria-label="Full screen"]'
    ) as HTMLButtonElement;
    fullBtn.click();
    fixture.detectChanges();

    expect(component.isFullScreen()).toBe(true);
    expect(component.viewMode()).toBe('preview');
    expect(host.querySelector('llm-markdown')).toBeTruthy();
    expect(host.textContent).toContain('Hurrian Hymn No. 6');

    const initialWidthRem = component.previewPanelMaxWidthRem();
    const incFontBtn = host.querySelector(
      'button[aria-label="Increase font size"]'
    ) as HTMLButtonElement;
    incFontBtn.click();
    fixture.detectChanges();

    // A+ increases font scale WITHOUT changing previewPanelMaxWidthRem
    expect(component.fontScale()).toBe(110);
    expect(component.previewPanelMaxWidthRem()).toBe(initialWidthRem);

    // Zoom + increases BOTH panel width and effective visual scale
    const zoomInBtn = host.querySelector(
      'button[aria-label="Zoom in panel"]'
    ) as HTMLButtonElement;
    zoomInBtn.click();
    fixture.detectChanges();

    expect(component.panelZoom()).toBe(115);
    expect(component.previewPanelMaxWidthRem()).toBeGreaterThan(initialWidthRem);

    // Escape exits Full Screen back to compact docked view without closing
    const closeSpy = vi.spyOn(component.closed, 'emit');
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    fixture.detectChanges();

    expect(component.isFullScreen()).toBe(false);
    expect(component.viewMode()).toBe('new');
    expect(closeSpy).not.toHaveBeenCalled();

    // Second Escape closes the viewer
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    expect(closeSpy).toHaveBeenCalledTimes(1);
  });
});