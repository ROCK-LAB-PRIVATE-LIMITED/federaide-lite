package tui

import (
	"encoding/binary"
	"fmt"
	"hash/maphash"
	"runtime"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type ideCSVAxis struct{ old, current int }

type ideCSVChanges struct {
	before, after                *ideTable
	columns, rows                []ideCSVAxis
	addedColumns, removedColumns int
	addedRows, removedRows       int
	firstColumn                  int
}

// Align matching entries first, then pair unmatched neighbors as edits.
func alignIDECSV[T comparable](before, after []T) []ideCSVAxis {
	var axes []ideCSVAxis
	i, j := 0, 0
	gap := func(oldEnd, newEnd int) {
		for i < oldEnd && j < newEnd {
			axes = append(axes, ideCSVAxis{i, j})
			i++
			j++
		}
		for i < oldEnd {
			axes = append(axes, ideCSVAxis{i, -1})
			i++
		}
		for j < newEnd {
			axes = append(axes, ideCSVAxis{-1, j})
			j++
		}
	}
	prefix, suffix := 0, 0
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	for suffix < len(before)-prefix && suffix < len(after)-prefix && before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}
	gap(prefix, prefix)
	for _, match := range ideMatchingLines(before[prefix:len(before)-suffix], after[prefix:len(after)-suffix]) {
		old, current := prefix+match.row, prefix+match.col
		gap(old, current)
		gap(old+1, current+1)
	}
	gap(len(before)-suffix, len(after)-suffix)
	gap(len(before), len(after))
	return axes
}

type ideCSVColumnKey struct {
	header string
	digest uint64
}

func ideCSVHeaderCounts(table *ideTable) map[string]int {
	counts := make(map[string]int)
	if len(table.rows) > 0 {
		for _, field := range table.rows[0] {
			counts[field]++
		}
	}
	return counts
}

func ideCSVColumnKeys(table *ideTable, oldCounts, newCounts map[string]int, seed maphash.Seed) []ideCSVColumnKey {
	if len(table.rows) == 0 {
		return nil
	}
	keys := make([]ideCSVColumnKey, table.columns)
	needsDigest := false
	for i := range keys {
		name := table.cell(0, i)
		if name != "" && oldCounts[name] <= 1 && newCounts[name] <= 1 {
			keys[i].header = name
		} else {
			needsDigest = true
		}
	}
	if needsDigest {
		// Empty and repeated headers are distinguished by the values beneath them.
		for row, fields := range table.rows {
			if row%128 == 0 {
				runtime.Gosched()
			}
			for col, field := range fields {
				if keys[col].header == "" && field != "" {
					keys[col].digest = 1099511628211*keys[col].digest ^ (maphash.String(seed, field) + uint64(row))
				}
			}
		}
	}
	return keys
}

func ideCSVRowKeys(table *ideTable, shared []int, seed maphash.Seed) []uint64 {
	keys := make([]uint64, len(table.rows))
	var hash maphash.Hash
	hash.SetSeed(seed)
	var field [8]byte
	for i, row := range table.rows {
		if i%128 == 0 {
			runtime.Gosched()
		}
		for col, value := range row {
			if shared[col] == 0 || value == "" {
				continue
			}
			binary.LittleEndian.PutUint32(field[:4], uint32(shared[col]))
			binary.LittleEndian.PutUint32(field[4:], uint32(len(value)))
			hash.Write(field[:])
			hash.WriteString(value)
		}
		keys[i] = hash.Sum64()
		hash.Reset()
	}
	return keys
}

func diffIDETables(before, after *ideTable) *ideCSVChanges {
	change := &ideCSVChanges{before: before, after: after, firstColumn: -1}
	seed := maphash.MakeSeed()
	oldCounts, newCounts := ideCSVHeaderCounts(before), ideCSVHeaderCounts(after)
	change.columns = alignIDECSV(ideCSVColumnKeys(before, oldCounts, newCounts, seed), ideCSVColumnKeys(after, oldCounts, newCounts, seed))
	oldShared, newShared := make([]int, before.columns), make([]int, after.columns)
	for i, col := range change.columns {
		switch {
		case col.old < 0:
			change.addedColumns++
		case col.current < 0:
			change.removedColumns++
		default:
			oldShared[col.old], newShared[col.current] = i+1, i+1
		}
		if change.firstColumn == -1 && (col.old < 0 || col.current < 0) {
			change.firstColumn = i
		}
	}
	change.rows = alignIDECSV(ideCSVRowKeys(before, oldShared, seed), ideCSVRowKeys(after, newShared, seed))
	for _, row := range change.rows {
		if row.old < 0 {
			change.addedRows++
		} else if row.current < 0 {
			change.removedRows++
		}
	}
	return change
}

func (change *ideCSVChanges) summary() string {
	return fmt.Sprintf("Columns +%d / −%d · Rows +%d / −%d", change.addedColumns, change.removedColumns, change.addedRows, change.removedRows)
}

func ideCSVSide(table *ideTable, row, col int) string {
	if row < 0 || col < 0 || row >= len(table.rows) {
		return ""
	}
	return table.cell(row, col)
}

func (s *ideScreen) renderCSVChanges(sty Styles, width, rows int, borders bool) []string {
	change := s.change.csv
	if len(change.columns) == 0 || rows == 0 {
		return []string{sty.DialogHint.Render("Empty CSV")}
	}
	gutter := len(strconv.Itoa(len(change.rows))) + 2
	cellWidth := max(1, min(20, width-gutter-1))
	columns := max(1, (width-gutter)/(cellWidth+1))
	headerRows := 1
	separator := " "
	if borders {
		separator = sty.Divider.Render("│")
		if rows >= 3 {
			headerRows++
		}
	}
	bodyRows := max(1, rows-headerRows)
	s.diffOffset = min(s.diffOffset, max(0, len(change.rows)-bodyRows))
	s.diffColumn = min(s.diffColumn, max(0, len(change.columns)-columns))
	current := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase))
	added := filledStyle(sty.Palette.DiffInsertCodeBg).Foreground(lipgloss.Color(sty.Palette.DiffInsertFg))
	removed := filledStyle(sty.Palette.DiffDeleteCodeBg).Foreground(lipgloss.Color(sty.Palette.DiffDeleteFg))
	edited := current.Foreground(lipgloss.Color(sty.Palette.Warning))
	visibleCols := change.columns[s.diffColumn:min(s.diffColumn+columns, len(change.columns))]
	var line strings.Builder
	line.WriteString(strings.Repeat(" ", gutter))
	for _, col := range visibleCols {
		label, style := strconv.Itoa(col.current+1), sty.DialogHint
		switch {
		case col.old < 0:
			label, style = "+ "+label, added
		case col.current < 0:
			label, style = "− "+strconv.Itoa(col.old+1), removed
		}
		line.WriteString(separator)
		line.WriteString(style.Render(ideTableCellText(label, cellWidth)))
	}
	out := []string{line.String()}
	if headerRows == 2 {
		out = append(out, sty.Divider.Render(strings.Repeat("─", min(width, gutter+len(visibleCols)*(cellWidth+1)))))
	}
	for _, row := range change.rows[s.diffOffset:min(s.diffOffset+bodyRows, len(change.rows))] {
		line.Reset()
		number, mark := row.current+1, " "
		if row.old < 0 {
			mark = "+"
		} else if row.current < 0 {
			number, mark = row.old+1, "−"
		}
		line.WriteString(sty.DialogHint.Render(fmt.Sprintf("%s%*d ", mark, gutter-2, number)))
		for _, col := range visibleCols {
			a := ideCSVSide(change.before, row.old, col.old)
			b := ideCSVSide(change.after, row.current, col.current)
			text, style := b, current
			switch {
			case row.current < 0 || col.current < 0:
				text, style = a, removed
			case row.old < 0 || col.old < 0:
				style = added
			case a != b:
				// Keep both sides visible even for long fields.
				half := max(1, (cellWidth-3)/2)
				left := strings.TrimRight(ideTableCellText(a, half), " ")
				right := strings.TrimRight(ideTableCellText(b, half), " ")
				text, style = left+" → "+right, edited
			}
			line.WriteString(separator)
			line.WriteString(style.Render(ideTableCellText(text, cellWidth)))
		}
		out = append(out, line.String())
	}
	return out
}
