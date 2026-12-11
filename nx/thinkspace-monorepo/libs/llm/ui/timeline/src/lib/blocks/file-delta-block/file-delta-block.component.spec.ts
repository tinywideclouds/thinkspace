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
    const header = fixture.nativeElement.querySelector('button[aria-expanded]') as HTMLButtonElement;
    header.click();

    await fixture.whenStable();
    fixture.detectChanges();

    expect(component.isExpanded()).toBe(true);
    expect(component.isLoading()).toBe(false);
    expect(component.fullContent()).toBe('console.log("Full file fetched!");');
    expect(fileLoaderSpy).toHaveBeenCalledWith('src/main.ts', 'hash123');
  });

  it('triggers expand when Enter key is pressed on preview snippet', async () => {
    const snippetBox = fixture.nativeElement.querySelector('div[role="button"]') as HTMLElement;
    snippetBox.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

    await fixture.whenStable();
    fixture.detectChanges();

    expect(component.isExpanded()).toBe(true);
    expect(component.isLoading()).toBe(false);
    expect(component.fullContent()).toBe('console.log("Full file fetched!");');
  });
});