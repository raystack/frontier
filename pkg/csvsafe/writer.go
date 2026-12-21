package csvsafe

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

type Writer struct {
	csv *csv.Writer
}

func NewWriter(w io.Writer) *Writer {
	return &Writer{csv: csv.NewWriter(w)}
}

func (w *Writer) Write(record []string) error {
	escaped := make([]string, len(record))
	for i, field := range record {
		escaped[i] = Escape(field)
	}
	return w.csv.Write(escaped)
}

func (w *Writer) Flush() {
	w.csv.Flush()
}

func (w *Writer) Error() error {
	return w.csv.Error()
}

const formulaStart = "=+-@\t\r"

func Escape(field string) string {
	if field == "" || !strings.ContainsRune(formulaStart, rune(field[0])) {
		return field
	}
	if _, err := strconv.ParseFloat(field, 64); err == nil {
		return field
	}
	return "'" + field
}
