import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { BangCommandDrawerComponent } from './bang-command-drawer.component';
import {
  DEFAULT_BANG_PROVIDERS,
  resolveBangContext,
  suggestWorkbenchSnapshotPath,
} from './bang-command-drawer.models';

describe('BangCommandDrawerComponent', () => {
  let component: BangCommandDrawerComponent;
  let fixture: ComponentFixture<BangCommandDrawerComponent>;
  let componentRef: ComponentRef<BangCommandDrawerComponent>;

  const fileProvider = DEFAULT_BANG_PROVIDERS.find((p) => p.id === 'file')!;
  const wikiProvider = DEFAULT_BANG_PROVIDERS.find((p) => p.id === 'wikipedia')!;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [BangCommandDrawerComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(BangCommandDrawerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('providers', DEFAULT_BANG_PROVIDERS);
    fixture.detectChanges();
  });

  it('renders available bang providers (!f, !w, and !g) at root and emits providerSelected on click', () => {
    const providerSpy = vi.spyOn(component.providerSelected, 'emit');
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('!f');
    expect(host.textContent).toContain('Workbench Files');
    expect(host.textContent).toContain('!w');
    expect(host.textContent).toContain('Wikipedia');
    expect(host.textContent).toContain('!g');
    expect(host.textContent).toContain('Project Gutenberg');

    const pills = Array.from(
      host.querySelectorAll('button[role="option"]')
    ) as HTMLButtonElement[];
    expect(pills).toHaveLength(3);
    pills[0].click();

    expect(providerSpy).toHaveBeenCalledWith(fileProvider);
  });

  it('parses | wb suffixes and computes deterministic destination paths matching Go suggestWorkbenchPath', () => {
    const wikiPipe = resolveBangContext(
      DEFAULT_BANG_PROVIDERS,
      '!w epic of gilgamesh | wb references/gilgamesh.md'
    );
    expect(wikiPipe?.provider?.id).toBe('wikipedia');
    expect(wikiPipe?.query).toBe('epic of gilgamesh');
    expect(wikiPipe?.pipeToWorkbench).toBe(true);
    expect(wikiPipe?.pipePath).toBe('references/gilgamesh.md');

    expect(
      suggestWorkbenchSnapshotPath({
        kind: 'wikipedia',
        title: 'Epic of Gilgamesh',
        url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
      })
    ).toBe('references/wiki/en/Epic_of_Gilgamesh.md');

    expect(
      suggestWorkbenchSnapshotPath({
        kind: 'gutenberg',
        title: 'Frankenstein · Letter 1',
        url: 'gutenberg://84.md#letter-1',
      })
    ).toBe('references/gutenberg/84-frankenstein/letter-1.md');
  });

  it('displays the workbench-only scope notice when !f Workbench Files provider is active', () => {
    componentRef.setInput('activeProvider', fileProvider);
    componentRef.setInput('query', 'unama');
    componentRef.setInput('suggestions', []);
    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Searches files inside this ThinkSpace workbench only');
    expect(text).toContain('No workbench files matching unama.');
  });

  it('renders Pipe Mode callout, destination path preview, Review & Pipe CTA, back button, and dismiss button', () => {
    const suggestionSpy = vi.spyOn(component.suggestionSelected, 'emit');
    const backSpy = vi.spyOn(component.backToProvidersRequested, 'emit');
    const dismissSpy = vi.spyOn(component.dismissed, 'emit');

    componentRef.setInput('activeProvider', wikiProvider);
    componentRef.setInput('query', 'gilgamesh');
    componentRef.setInput('pipeToWorkbench', true);
    componentRef.setInput('isLoading', true);
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Pipe Mode active:');
    expect(host.textContent).toContain('Searching Wikipedia for "gilgamesh"...');

    const sampleItem = {
      id: 'wiki-101',
      kind: 'wikipedia',
      title: 'Epic of Gilgamesh',
      url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
      description: 'Epic poem from ancient Mesopotamia',
    };
    componentRef.setInput('isLoading', false);
    componentRef.setInput('suggestions', [sampleItem]);
    fixture.detectChanges();

    const optionBtn = host.querySelector('button[role="option"]') as HTMLButtonElement;
    expect(optionBtn.textContent).toContain('Epic of Gilgamesh');
    expect(optionBtn.textContent).toContain('→ references/wiki/en/Epic_of_Gilgamesh.md');
    expect(optionBtn.textContent).toContain('Review & Pipe ⇥');
    optionBtn.click();
    expect(suggestionSpy).toHaveBeenCalledWith(sampleItem);

    const backBtn = host.querySelector(
      'button[aria-label="Back to context sources"]'
    ) as HTMLButtonElement;
    backBtn.click();
    expect(backSpy).toHaveBeenCalledTimes(1);

    const dismissBtn = host.querySelector(
      'button[aria-label="Dismiss context search"]'
    ) as HTMLButtonElement;
    dismissBtn.click();
    expect(dismissSpy).toHaveBeenCalledTimes(1);
  });
});