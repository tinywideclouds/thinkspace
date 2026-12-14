import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { WorkbenchTreeComponent } from './workbench-tree.component';

describe('WorkbenchTreeComponent', () => {
  let component: WorkbenchTreeComponent;
  let fixture: ComponentFixture<WorkbenchTreeComponent>;
  let componentRef: ComponentRef<WorkbenchTreeComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [WorkbenchTreeComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(WorkbenchTreeComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('entries', [
      { path: 'docs', name: 'docs', isDir: true },
      { path: 'docs/hurrians/hurrian-hymn-6.md', name: 'hurrian-hymn-6.md', isDir: false },
      { path: 'src/main.go', name: 'main.go', isDir: false },
      { path: '.gitignore', name: '.gitignore', isDir: false },
      { path: '.git/HEAD', name: 'HEAD', isDir: false },
      { path: 'chats/chat-1/meta.json', name: 'meta.json', isDir: false },
    ]);
    fixture.detectChanges();
  });

  it('builds hierarchical folders excluding .git/chats, emits filePinToggled on doc icon click, collapses folders, filters, and emits fileSelected', () => {
    const fileSpy = vi.spyOn(component.fileSelected, 'emit');
    const pinSpy = vi.spyOn(component.filePinToggled, 'emit');
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('hurrian-hymn-6.md');
    expect(host.textContent).toContain('main.go');
    expect(host.textContent).toContain('.gitignore');
    expect(host.textContent).not.toContain('meta.json');
    expect(host.textContent).not.toContain('HEAD');

    // Clicking doc icon emits pin=true
    const pinBtn = host.querySelector(
      'button[aria-label="Pin docs/hurrians/hurrian-hymn-6.md"]'
    ) as HTMLButtonElement;
    expect(pinBtn).toBeTruthy();
    pinBtn.click();
    expect(pinSpy).toHaveBeenCalledWith({
      path: 'docs/hurrians/hurrian-hymn-6.md',
      pinned: true,
    });

    // When marked pinned, clicking doc icon emits pin=false
    componentRef.setInput('pinnedPaths', new Set(['docs/hurrians/hurrian-hymn-6.md']));
    fixture.detectChanges();
    const unpinBtn = host.querySelector(
      'button[aria-label="Unpin docs/hurrians/hurrian-hymn-6.md"]'
    ) as HTMLButtonElement;
    expect(unpinBtn).toBeTruthy();
    unpinBtn.click();
    expect(pinSpy).toHaveBeenCalledWith({
      path: 'docs/hurrians/hurrian-hymn-6.md',
      pinned: false,
    });

    const hymnBtn = Array.from(host.querySelectorAll('button[role="treeitem"]')).find((b) =>
      b.textContent?.includes('hurrian-hymn-6.md')
    ) as HTMLButtonElement;
    hymnBtn.click();
    expect(fileSpy).toHaveBeenCalledWith('docs/hurrians/hurrian-hymn-6.md');

    const docsDirBtn = Array.from(host.querySelectorAll('button[role="treeitem"]')).find((b) =>
      b.textContent?.includes('docs')
    ) as HTMLButtonElement;
    docsDirBtn.click();
    fixture.detectChanges();
    expect(host.textContent).not.toContain('hurrian-hymn-6.md');

    const filterInput = host.querySelector(
      'input[aria-label="Filter workbench files"]'
    ) as HTMLInputElement;
    filterInput.value = 'hymn';
    filterInput.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    expect(host.textContent).toContain('hurrian-hymn-6.md');
    expect(host.textContent).not.toContain('main.go');
  });
});