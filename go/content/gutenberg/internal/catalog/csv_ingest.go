package catalog

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const defaultImportBatchSize = 2000

// IngestCSV streams a Project Gutenberg pg_catalog.csv feed into store in bounded batches
// and returns the number of valid records imported.
func IngestCSV(ctx context.Context, r io.Reader, store Store) (int, error) {
	if r == nil {
		return 0, errors.New("catalog: csv reader is nil")
	}
	if store == nil {
		return 0, errors.New("catalog: store is nil")
	}

	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true

	header, err := cr.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return 0, nil
		}
		return 0, fmt.Errorf("catalog: reading csv header: %w", err)
	}

	cols := mapHeaderColumns(header)
	if _, ok := cols["text#"]; !ok {
		return 0, fmt.Errorf("catalog: missing required 'Text#' column in pg_catalog.csv header")
	}

	batch := make([]BookRecord, 0, defaultImportBatchSize)
	total := 0

	for {
		if ctx != nil && ctx.Err() != nil {
			return total, ctx.Err()
		}
		row, readErr := cr.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return total, fmt.Errorf("catalog: reading csv row: %w", readErr)
		}

		rec, ok := parseCSVRow(row, cols)
		if !ok {
			continue
		}
		batch = append(batch, rec)
		total++

		if len(batch) >= defaultImportBatchSize {
			if err := store.PutBatch(ctx, batch); err != nil {
				return total, err
			}
			batch = batch[:0]
		}
	}

	if len(batch) > 0 {
		if err := store.PutBatch(ctx, batch); err != nil {
			return total, err
		}
	}
	return total, nil
}

func mapHeaderColumns(header []string) map[string]int {
	cols := make(map[string]int, len(header))
	for i, raw := range header {
		clean := strings.TrimPrefix(strings.TrimSpace(raw), "\ufeff")
		cols[strings.ToLower(clean)] = i
	}
	return cols
}

func fieldAt(row []string, cols map[string]int, key string) string {
	idx, ok := cols[key]
	if !ok || idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

func parseCSVRow(row []string, cols map[string]int) (BookRecord, bool) {
	idStr := fieldAt(row, cols, "text#")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		return BookRecord{}, false
	}

	title := collapseWhitespace(fieldAt(row, cols, "title"))
	if title == "" {
		return BookRecord{}, false
	}

	return BookRecord{
		ID:          id,
		Type:        fieldAt(row, cols, "type"),
		Issued:      fieldAt(row, cols, "issued"),
		Title:       title,
		Languages:   splitSemicolonList(fieldAt(row, cols, "language"), true),
		Authors:     splitSemicolonList(fieldAt(row, cols, "authors"), false),
		Subjects:    splitSemicolonList(fieldAt(row, cols, "subjects"), false),
		LoCC:        splitSemicolonList(fieldAt(row, cols, "locc"), false),
		Bookshelves: splitSemicolonList(fieldAt(row, cols, "bookshelves"), false),
	}, true
}

func splitSemicolonList(raw string, lowercase bool) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		clean := collapseWhitespace(p)
		if clean == "" {
			continue
		}
		if lowercase {
			clean = strings.ToLower(clean)
		}
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
