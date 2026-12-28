import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import {
  FileDeltaBlockComponent,
  TimelineFileContentLoader,
} from './file-delta-block.component';

describe('FileDeltaBlockComponent', () => {
  let component: FileDeltaBlockComponent;
  let fixture: ComponentFixture<FileDeltaBlockComponent>;
  let componentRef: ComponentRef<FileDeltaBlockComponent>;
  let fileLoaderSpy: Mock<TimelineFileContentLoader>;

  beforeEach(async () => {
    fileLoaderSpy = vi
      .fn<TimelineFileContentLoader>()
      .mockResolvedValue('console.log("Full file fetched!");');

    await TestBed.configureTestingModule({
      imports: [FileDeltaBlockComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(FileDeltaBlockComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('path', 'src/main.ts');
    componentRef.setInput('summary', 'Added initialization logic');
    componentRef.setInput('previewSnippet', 'console.log("Preview");');
    componentRef.setInput('fileRef', 'hash123');
    componentRef.setInput('loadFileContent', fileLoaderSpy);

    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('defaults to collapsed state and shows the preview snippet', () => {
    expect(component.isExpanded()).toBe(false);
    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('console.log("Preview");');
  });

  it('fetches full content via loadFileContent input and expands when header button is clicked', async () => {
    const header = fixture.nativeElement.querySelector(
      'button[aria-expanded]'
    ) as HTMLButtonElement;
    header.click();

    await fixture.whenStable();
    fixture.detectChanges();

    expect(component.isExpanded()).toBe(true);
    expect(component.isLoading()).toBe(false);
    expect(component.fullContent()).toBe('console.log("Full file fetched!");');
    expect(fileLoaderSpy).toHaveBeenCalledWith('src/main.ts', 'hash123');
  });

  it('triggers expand when Enter key is pressed on preview snippet', async () => {
    const snippetBox = fixture.nativeElement.querySelector(
      'div[role="button"]'
    ) as HTMLElement;
    snippetBox.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

    await fixture.whenStable();
    fixture.detectChanges();

    expect(component.isExpanded()).toBe(true);
    expect(component.isLoading()).toBe(false);
    expect(component.fullContent()).toBe('console.log("Full file fetched!");');
  });

  it('renders a dedicated Piped card with Open in Workbench CTA (and no Expand button) when metadata.action === workbench_pipe', () => {
    const openSpy = vi.spyOn(component.openInWorkbenchRequested, 'emit');

    componentRef.setInput('path', 'references/wiki/en/Epic_of_Gilgamesh.md');
    componentRef.setInput(
      'summary',
      'Piped Epic of Gilgamesh to workbench (~8420 tokens, rev 1299001).'
    );
    componentRef.setInput('previewSnippet', '');
    componentRef.setInput('fileRef', '');
    componentRef.setInput('metadata', {
      action: 'workbench_pipe',
      target_root: 'main',
      target_path: 'references/wiki/en/Epic_of_Gilgamesh.md',
      source_url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
      tokens: '8420',
      revision_id: '1299001',
      commit_sha: 'commit-abc',
      command: '!w epic of gilgamesh | wb',
    });
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('📌 Piped');
    expect(host.textContent).toContain('~8.4k tok');
    expect(host.textContent).toContain('rev 1299001');
    expect(host.textContent).not.toContain('Expand');

    const openBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Open in Workbench')
    ) as HTMLButtonElement;
    expect(openBtn).toBeTruthy();
    openBtn.click();

    expect(openSpy).toHaveBeenCalledWith({
      path: 'references/wiki/en/Epic_of_Gilgamesh.md',
      ref: 'commit-abc',
      sourceRoot: 'main',
    });
  });
});