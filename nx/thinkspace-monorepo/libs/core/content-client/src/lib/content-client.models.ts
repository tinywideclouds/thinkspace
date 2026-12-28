export type ExternalContentSource = 'gutenberg' | 'wiki' | string;

export interface ContentSuggestion {
  source: ExternalContentSource;
  id: string;
  uri: string;
  sourceUrl: string;
  title: string;
  subtitle?: string;
  languages?: string[];
  score: number;
}

export interface ContentSearchOptions {
  source?: ExternalContentSource;
  language?: string;
  limit?: number;
  allowEmptyQuery?: boolean;
}

export interface ContentSectionOption {
  id: string;
  heading: string;
  level: number;
  bytes: number;
  estimatedTokens: number;
  uri: string;
}

export interface ContentInspection {
  source: ExternalContentSource;
  uri: string;
  tocUri: string;
  fullUri: string;
  sourceUrl: string;
  title: string;
  authors?: string[];
  languages?: string[];
  license?: string;
  totalBytes: number;
  estimatedTokens: number;
  softMaxTokens: number;
  oversized: boolean;
  warning?: string;
  sections: ContentSectionOption[];
}

export interface ContentSearchResponseDTO {
  source?: string;
  query?: string;
  suggestions?: Array<{
    source?: string;
    id?: string;
    uri?: string;
    sourceUrl?: string;
    title?: string;
    subtitle?: string;
    languages?: string[];
    score?: number;
  }>;
}

export interface ContentDiscoverResponseDTO {
  researchMode?: boolean;
  topics?: string[];
  suggestions?: ContentSearchResponseDTO['suggestions'];
}