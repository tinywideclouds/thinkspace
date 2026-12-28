import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import {
  BangAutocompleteItem,
  BangProviderSpec,
  buildBangOptionDomId,
  suggestWorkbenchSnapshotPath,
} from './bang-command-drawer.models';

@Component({
  selector: 'llm-bang-command-drawer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './bang-command-drawer.component.html',
})
export class BangCommandDrawerComponent {
  public activeProvider = input<BangProviderSpec | null>(null);
  public providers = input<ReadonlyArray<BangProviderSpec>>([]);
  public suggestions = input<ReadonlyArray<BangAutocompleteItem>>([]);
  public query = input<string>('');
  public pipeToWorkbench = input<boolean>(false);
  public pipePath = input<string>('');
  public isLoading = input<boolean>(false);
  public highlightedIndex = input<number>(0);
  public listboxId = input<string>('llm-bang-context-listbox');

  public providerSelected = output<BangProviderSpec>();
  public suggestionSelected = output<BangAutocompleteItem>();
  public highlightedIndexChange = output<number>();
  public backToProvidersRequested = output<void>();
  public dismissed = output<void>();

  public trimmedQuery = computed<string>(() => this.query().trim());

  public clampedIndex = computed<number>(() => {
    const len = this.activeProvider()
      ? this.suggestions().length
      : this.providers().length;
    if (len === 0) {
      return 0;
    }
    return Math.max(0, Math.min(this.highlightedIndex(), len - 1));
  });

  public optionDomId(item: BangAutocompleteItem): string {
    return buildBangOptionDomId(this.listboxId(), item);
  }

  public previewPipeDestination(item: BangAutocompleteItem): string {
    return suggestWorkbenchSnapshotPath(
      {
        kind: item.kind,
        title: item.title,
        url: item.url,
      },
      this.pipePath()
    );
  }
}