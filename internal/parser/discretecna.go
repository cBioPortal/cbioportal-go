package parser

import "bytes"

var (
	cnaPartialDeletion = []byte("-1.5")
	cnaDeepDeletion    = []byte("-2")
	tab                = []byte{'\t'}
)

// IsDiscreteCNAMatrix reports whether f is a discrete copy-number matrix.
func (f *DataFile) IsDiscreteCNAMatrix() bool {
	return f.StageSlug == "cna_matrix" && f.Datatype == "DISCRETE"
}

// StoredDiscreteCNA is a discrete copy-number value as the importer stores
// it: a partial deletion (-1.5) is stored as a deep deletion (-2), as
// ImportTabDelimData and CnaUtil do. Other values are returned as they are.
func StoredDiscreteCNA(v []byte) []byte {
	if bytes.Equal(bytes.TrimSpace(v), cnaPartialDeletion) {
		return cnaDeepDeletion
	}
	return v
}

// StoreDiscreteCNAValues replaces each of values by its StoredDiscreteCNA
// and reports whether any changed.
func StoreDiscreteCNAValues(values [][]byte) bool {
	changed := false
	for i, v := range values {
		if len(v) >= len(cnaPartialDeletion) && bytes.Equal(bytes.TrimSpace(v), cnaPartialDeletion) {
			values[i] = cnaDeepDeletion
			changed = true
		}
	}
	return changed
}

// DiscreteCNAColumn returns a BodyReader.Edit that stores the value in the
// tab-separated column at index col as StoredDiscreteCNA gives it.
func DiscreteCNAColumn(col int) func(line []byte) []byte {
	return func(line []byte) []byte {
		if !bytes.Contains(line, cnaPartialDeletion) {
			return line
		}
		body := bytes.TrimRight(line, "\r\n")
		end := line[len(body):]
		fields := bytes.Split(body, tab)
		if col >= len(fields) || !StoreDiscreteCNAValues(fields[col:col+1]) {
			return line
		}
		return append(bytes.Join(fields, tab), end...)
	}
}
