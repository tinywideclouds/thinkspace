import { Component, input, output } from '@angular/core';
import { CommonModule } from '@angular/common';

export type TimelineBulkAction =
  | 'tag'
  | 'tombstone'
  | 'detach'
  | 'fork'
  | 'pin_ui'
  | 'pin_context';

@Component({
  selector: 'llm-action-bar',
  standalone: true,
  imports: [CommonModule],
  template: `
    <div 
      class="absolute left-1/2 -translate-x-1/2 z-50 flex items-center gap-3 bg-gray-900 text-white px-5 py-2.5 rounded-full shadow-2xl transition-all duration-300 border border-gray-700"
      [ngClass]="position() === 'top' ? 'top-6' : 'bottom-6'">
      
      <div class="flex items-center gap-2 pr-3 border-r border-gray-600 shrink-0">
        <span class="flex items-center justify-center bg-blue-600 w-6 h-6 rounded-full text-xs font-bold">
          {{ selectedCount() }}
        </span>
        <span class="text-xs font-bold tracking-wider uppercase text-gray-300">Turns Selected</span>
      </div>

      <div class="flex gap-1.5 items-center">
        <button 
          type="button"
          (click)="actionRequested.emit('tag')"
          class="px-3 py-1.5 bg-gray-800 hover:bg-gray-700 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
          🏷️ Tag Context
        </button>
        <button 
          type="button"
          (click)="actionRequested.emit('tombstone')"
          title="Soft-hide turns (reversible via Restore; keeps graph index)"
          class="px-3 py-1.5 bg-gray-800 hover:bg-amber-900/50 hover:text-amber-200 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
          🪦 Tombstone
        </button>
        <button 
          type="button"
          (click)="actionRequested.emit('detach')"
          title="Permanently excise turns from graph & lens indexes while preserving disk audit trail"
          class="px-3 py-1.5 bg-gray-800 hover:bg-red-900/60 hover:text-red-300 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
          ✂️ Detach
        </button>
        <button 
          type="button"
          (click)="actionRequested.emit('fork')"
          class="px-3 py-1.5 bg-gray-800 hover:bg-blue-900/50 hover:text-blue-300 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
          🌿 Fork Branch
        </button>
        <button 
          type="button"
          (click)="actionRequested.emit('pin_ui')"
          title="Keep selected turns mounted in the UI (never unload into a gap)"
          class="px-3 py-1.5 bg-gray-800 hover:bg-indigo-900/60 hover:text-indigo-200 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
          📌 Pin UI
        </button>
        <button 
          type="button"
          (click)="actionRequested.emit('pin_context')"
          title="Keep selected turns in both the UI and the LLM prompt context"
          class="px-3 py-1.5 bg-gray-800 hover:bg-amber-900/60 hover:text-amber-200 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
          🧠 Pin LLM
        </button>
      </div>

      <button 
        type="button"
        (click)="cancelRequested.emit()"
        class="ml-1 pl-3 border-l border-gray-600 text-gray-400 hover:text-white text-xs font-bold tracking-widest uppercase transition-colors cursor-pointer">
        Cancel
      </button>
    </div>
  `,
})
export class ActionBarComponent {
  public selectedCount = input.required<number>();
  public position = input<'top' | 'bottom'>('top');

  public actionRequested = output<TimelineBulkAction>();
  public cancelRequested = output<void>();
}