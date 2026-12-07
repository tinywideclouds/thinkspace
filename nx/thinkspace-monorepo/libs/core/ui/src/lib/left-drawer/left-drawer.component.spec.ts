import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { LeftDrawerComponent } from './left-drawer.component';

describe('LeftDrawerComponent', () => {
  let component: LeftDrawerComponent;
  let fixture: ComponentFixture<LeftDrawerComponent>;
  let componentRef: ComponentRef<LeftDrawerComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [LeftDrawerComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(LeftDrawerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('edgeTabs', [
      { id: 'chats', icon: '💬', label: 'Chats', badgeCount: 2, accent: 'blue' },
      { id: 'toc', icon: '📑', label: 'TOC', badgeCount: 4, accent: 'indigo' },
    ]);
    fixture.detectChanges();
  });

  it('renders collapsed edge baby tabs when closed and emits tabSelected / closed events', () => {
    const tabSpy = vi.spyOn(component.tabSelected, 'emit');
    const closeSpy = vi.spyOn(component.closed, 'emit');

    const host = fixture.nativeElement as HTMLElement;
    const edgeButtons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];
    expect(edgeButtons).toHaveLength(2);

    edgeButtons[0].click();
    expect(tabSpy).toHaveBeenCalledWith('chats');

    componentRef.setInput('activeTabId', 'chats');
    fixture.detectChanges();

    const closeBtn = host.querySelector(
      'button[aria-label="Close side drawer"]'
    ) as HTMLButtonElement;
    closeBtn.click();
    expect(closeSpy).toHaveBeenCalledTimes(1);
  });
});