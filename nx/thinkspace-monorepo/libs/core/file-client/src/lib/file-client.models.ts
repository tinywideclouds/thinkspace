export interface FileSuggestion {
  id: string;
  scope: string;
  path: string;
  uri: string;
  title: string;
  description?: string;
  tags?: string[];
  headings?: string[];
  score: number;
}

export interface FileSearchOptions {
  scope?: string;
  limit?: number;
  allowEmptyQuery?: boolean;
}

export interface FileIndexSuggestionDTO {
  id?: string;
  scope?: string;
  path?: string;
  uri?: string;
  title?: string;
  description?: string;
  tags?: string[];
  headings?: string[];
  score?: number;
}

export interface FileIndexSearchResponseDTO {
  scope?: string;
  query?: string;
  suggestions?: FileIndexSuggestionDTO[];
}

export interface FileIndexSyncStatsDTO {
  scope: string;
  added: number;
  updated: number;
  removed: number;
  unchanged: number;
}