import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { BangCommandDrawerComponent } from './bang-command-drawer.component';
import { DEFAULT_BANG_PROVIDERS } from './bang-command-drawer.models';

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

  it('renders available bang providers (!f and !w) at root and emits providerSelected on click', () => {
    const providerSpy = vi.spyOn(component.providerSelected, 'emit');
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('!f');
    expect(host.textContent).toContain('Workbench Files');
    expect(host.textContent).toContain('!w');
    expect(host.textContent).toContain('Wikipedia');

    const pills = Array.from(
      host.querySelectorAll('button[role="option"]')
    ) as HTMLButtonElement[];
    expect(pills).toHaveLength(2);
    pills[0].click();

    expect(providerSpy).toHaveBeenCalledWith(fileProvider);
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

  it('renders loading, suggestion rows, back button, and dismiss button for an active provider', () => {
    const suggestionSpy = vi.spyOn(component.suggestionSelected, 'emit');
    const backSpy = vi.spyOn(component.backToProvidersRequested, 'emit');
    const dismissSpy = vi.spyOn(component.dismissed, 'emit');

    componentRef.setInput('activeProvider', wikiProvider);
    componentRef.setInput('query', 'gilgamesh');
    componentRef.setInput('isLoading', true);
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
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