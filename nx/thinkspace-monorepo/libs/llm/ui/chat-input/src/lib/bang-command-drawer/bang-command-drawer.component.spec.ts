import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { BangCommandDrawerComponent } from './bang-command-drawer.component';
import { DEFAULT_BANG_PROVIDERS } from './bang-command-drawer.models';

describe('BangCommandDrawerComponent', () => {
  let component: BangCommandDrawerComponent;
  let fixture: ComponentFixture<BangCommandDrawerComponent>;
  let componentRef: ComponentRef<BangCommandDrawerComponent>;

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

  it('renders available bang providers at root and emits providerSelected on click', () => {
    const providerSpy = vi.spyOn(component.providerSelected, 'emit');
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('!w');
    expect(host.textContent).toContain('Wikipedia');

    const pill = host.querySelector('button[role="option"]') as HTMLButtonElement;
    expect(pill).toBeTruthy();
    pill.click();

    expect(providerSpy).toHaveBeenCalledWith(DEFAULT_BANG_PROVIDERS[0]);
  });

  it('renders loading, suggestion rows, back button, and dismiss button for an active provider', () => {
    const suggestionSpy = vi.spyOn(component.suggestionSelected, 'emit');
    const backSpy = vi.spyOn(component.backToProvidersRequested, 'emit');
    const dismissSpy = vi.spyOn(component.dismissed, 'emit');

    componentRef.setInput('activeProvider', DEFAULT_BANG_PROVIDERS[0]);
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