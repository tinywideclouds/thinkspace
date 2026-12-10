package fileutils

import "strings"

type ChangeKind string

const (
	ChangeAdded    ChangeKind = "added"
	ChangeRemoved  ChangeKind = "removed"
	ChangeReplaced ChangeKind = "replaced"
)

// maxLCSMatrixCells caps the 2D LCS table at 1,000,000 int32 cells (~4 MiB) so diffing
// multi-thousand-line generated files never causes O(M*N) memory spikes.
const maxLCSMatrixCells = 1_000_000

type ChangeBlock struct {
	Kind     ChangeKind `json:"kind"`
	OldStart int        `json:"oldStart"` // 1-based line in old content
	OldCount int        `json:"oldCount"`
	NewStart int        `json:"newStart"` // 1-based line in new content
	NewCount int        `json:"newCount"`
	OldLines []string   `json:"oldLines,omitempty"`
	NewLines []string   `json:"newLines,omitempty"`
}

func splitLines(content string) []string {
	if content == "" {
		return nil
	}
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// ComputeLineChanges produces structured line/block changes between oldContent and newContent.
func ComputeLineChanges(oldContent, newContent string) []ChangeBlock {
	oldLines := splitLines(oldContent)
	newLines := splitLines(newContent)

	if len(oldLines) == 0 && len(newLines) == 0 {
		return nil
	}

	prefixLen := 0
	for prefixLen < len(oldLines) && prefixLen < len(newLines) &&
		oldLines[prefixLen] == newLines[prefixLen] {
		prefixLen++
	}

	oldSuffixEnd := len(oldLines)
	newSuffixEnd := len(newLines)
	for oldSuffixEnd > prefixLen && newSuffixEnd > prefixLen &&
		oldLines[oldSuffixEnd-1] == newLines[newSuffixEnd-1] {
		oldSuffixEnd--
		newSuffixEnd--
	}

	midOld := oldLines[prefixLen:oldSuffixEnd]
	midNew := newLines[prefixLen:newSuffixEnd]

	if len(midOld) == 0 && len(midNew) == 0 {
		return nil
	}

	matchedOld, matchedNew := lcsMatchedIndices(midOld, midNew)

	var blocks []ChangeBlock
	i, j := 0, 0

	flushGap := func(endOld, endNew int) {
		if endOld <= i && endNew <= j {
			return
		}
		oSlice := append([]string(nil), midOld[i:endOld]...)
		nSlice := append([]string(nil), midNew[j:endNew]...)

		var kind ChangeKind
		switch {
		case len(oSlice) == 0:
			kind = ChangeAdded
		case len(nSlice) == 0:
			kind = ChangeRemoved
		default:
			kind = ChangeReplaced
		}

		blocks = append(blocks, ChangeBlock{
			Kind:     kind,
			OldStart: prefixLen + i + 1,
			OldCount: len(oSlice),
			NewStart: prefixLen + j + 1,
			NewCount: len(nSlice),
			OldLines: oSlice,
			NewLines: nSlice,
		})
	}

	for idx := 0; idx < len(midOld); idx++ {
		if matchedOld[idx] {
			matchJ := j
			for matchJ < len(midNew) && (!matchedNew[matchJ] || midNew[matchJ] != midOld[idx]) {
				matchJ++
			}
			if matchJ < len(midNew) {
				flushGap(idx, matchJ)
				i = idx + 1
				j = matchJ + 1
			}
		}
	}

	flushGap(len(midOld), len(midNew))
	return coalesceAdjacentBlocks(blocks)
}

func lcsMatchedIndices(a, b []string) ([]bool, []bool) {
	m, n := len(a), len(b)
	matchedA := make([]bool, m)
	matchedB := make([]bool, n)
	if m == 0 || n == 0 {
		return matchedA, matchedB
	}
	// Protect against quadratic memory allocation on huge files; flushGap emits one valid block covering midOld -> midNew.
	if int64(m)*int64(n) > maxLCSMatrixCells {
		return matchedA, matchedB
	}

	stride := n + 1
	flat := make([]int32, (m+1)*stride)

	for i := m - 1; i >= 0; i-- {
		row := i * stride
		nextRow := (i + 1) * stride
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				flat[row+j] = 1 + flat[nextRow+j+1]
			} else if flat[nextRow+j] >= flat[row+j+1] {
				flat[row+j] = flat[nextRow+j]
			} else {
				flat[row+j] = flat[row+j+1]
			}
		}
	}

	i, j := 0, 0
	for i < m && j < n {
		if a[i] == b[j] {
			matchedA[i] = true
			matchedB[j] = true
			i++
			j++
		} else if flat[(i+1)*stride+j] >= flat[i*stride+j+1] {
			i++
		} else {
			j++
		}
	}

	return matchedA, matchedB
}

func coalesceAdjacentBlocks(blocks []ChangeBlock) []ChangeBlock {
	if len(blocks) <= 1 {
		return blocks
	}
	out := make([]ChangeBlock, 0, len(blocks))
	prev := blocks[0]

	for idx := 1; idx < len(blocks); idx++ {
		curr := blocks[idx]
		adjacentNew := curr.NewStart == prev.NewStart+prev.NewCount
		adjacentOld := curr.OldStart == prev.OldStart+prev.OldCount

		if adjacentNew && adjacentOld {
			prev.OldCount += curr.OldCount
			prev.NewCount += curr.NewCount
			prev.OldLines = append(prev.OldLines, curr.OldLines...)
			prev.NewLines = append(prev.NewLines, curr.NewLines...)
			if prev.Kind != curr.Kind {
				prev.Kind = ChangeReplaced
			}
		} else {
			out = append(out, prev)
			prev = curr
		}
	}

	return append(out, prev)
}
