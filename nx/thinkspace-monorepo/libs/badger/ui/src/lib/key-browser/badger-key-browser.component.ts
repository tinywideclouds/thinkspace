import {
  ChangeDetectionStrategy,
  Component,
  input,
  output,
} from '@angular/core';
import {
  BadgerUiBreadcrumb,
  BadgerUiBucket,
  BadgerUiEntrySummary,
  BadgerUiStoreOption,
  formatBytesCompact,
} from '../badger-ui.models';

@Component({
  selector: 'badger-key-browser',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'block w-full h-full' },
  templateUrl: './badger-key-browser.component.html',
})
export class BadgerKeyBrowserComponent {
  public readonly stores = input<ReadonlyArray<BadgerUiStoreOption>>([]);
  public readonly activeStore = input<string>('');
  public readonly activePrefix = input<string>('');
  public readonly scopeFilter = input<string>('');
  public readonly breadcrumbs = input<ReadonlyArray<BadgerUiBreadcrumb>>([]);
  public readonly buckets = input<ReadonlyArray<BadgerUiBucket>>([]);
  public readonly totalKeys = input<number>(0);
  public readonly entries = input<ReadonlyArray<BadgerUiEntrySummary>>([]);
  public readonly selectedKey = input<string | null>(null);
  public readonly hasMoreEntries = input<boolean>(false);
  public readonly isLoading = input<boolean>(false);
  public readonly isLoadingMore = input<boolean>(false);

  public readonly storeSelected = output<string>();
  public readonly prefixSelected = output<string>();
  public readonly scopeFilterChanged = output<string>();
  public readonly keySelected = output<string>();
  public readonly keySeedRequested = output<string>();
  public readonly loadMoreRequested = output<void>();

  public onStoreChange(event: Event): void {
    const val = (event.target as HTMLSelectElement).value;
    if (val) {
      this.storeSelected.emit(val);
    }
  }

  public onFilterInput(event: Event): void {
    this.scopeFilterChanged.emit((event.target as HTMLInputElement).value);
  }

  public clearFilter(): void {
    this.scopeFilterChanged.emit('');
  }

  public onBucketClick(bucket: BadgerUiBucket): void {
    if (bucket.hasChildren) {
      this.prefixSelected.emit(bucket.prefix);
    } else {
      this.keySelected.emit(bucket.prefix);
    }
  }

  public formatRelativeKey(fullKey: string): string {
    const pref = this.activePrefix();
    if (pref && fullKey.startsWith(pref) && fullKey.length > pref.length) {
      return fullKey.slice(pref.length);
    }
    return fullKey;
  }

  public formatSize(bytes: number): string {
    return formatBytesCompact(bytes);
  }
}