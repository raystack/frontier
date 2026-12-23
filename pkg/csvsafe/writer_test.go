package csvsafe

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEscape(t *testing.T) {
	tests := []struct {
		name  string
		field string
		want  string
	}{
		{name: "empty", field: "", want: ""},
		{name: "plain text", field: "Acme Corp", want: "Acme Corp"},
		{name: "a trigger inside the text", field: "a=b+c-d@e", want: "a=b+c-d@e"},
		{name: "formula", field: `=HYPERLINK("https://example.com","x")`, want: `'=HYPERLINK("https://example.com","x")`},
		{name: "plus", field: "+1+1", want: "'+1+1"},
		{name: "minus", field: "-2+3", want: "'-2+3"},
		{name: "at", field: "@SUM(A1:A2)", want: "'@SUM(A1:A2)"},
		{name: "tab", field: "\t=1+1", want: "'\t=1+1"},
		{name: "carriage return", field: "\r=1+1", want: "'\r=1+1"},
		{name: "slug starting with a dash", field: "-acme", want: "'-acme"},
		{name: "negative number", field: "-12.50", want: "-12.50"},
		{name: "signed number", field: "+42", want: "+42"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Escape(tt.field))
		})
	}
}

func TestWriter(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)

	require.NoError(t, w.Write([]string{"Name", "Title", "Amount"}))
	require.NoError(t, w.Write([]string{"acme", `=HYPERLINK("https://example.com","x")`, "-5.00"}))
	w.Flush()
	require.NoError(t, w.Error())

	assert.Equal(t, "Name,Title,Amount\n"+`acme,"'=HYPERLINK(""https://example.com"",""x"")",-5.00`+"\n", buf.String())
}
