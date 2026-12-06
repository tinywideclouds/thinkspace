export interface WikiSuggestion {
  pageId: number;
  title: string;
  description?: string;
  url: string;
  retrievalUrl: string;
  thumbnailUrl?: string;
}

export interface WikiSearchOptions {
  language?: string;
  limit?: number;
}

export interface MediaWikiQueryPageDTO {
  pageid: number;
  ns?: number;
  title: string;
  index?: number;
  fullurl?: string;
  canonicalurl?: string;
  description?: string;
  thumbnail?: {
    source: string;
    width: number;
    height: number;
  };
}

export interface MediaWikiPrefixSearchResponseDTO {
  query?: {
    pages?: MediaWikiQueryPageDTO[];
  };
}