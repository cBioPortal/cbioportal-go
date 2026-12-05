package javaschema

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"strings"
)

// eachTSV streams the rows of a query, each split into its n unescaped
// fields, to fn.
func (w *writer) eachTSV(sql string, n int, fn func([]string) error) error {
	body, err := w.j.QueryStreamP(context.Background(), sql, "TabSeparated", nil)
	if err != nil {
		return err
	}
	defer body.Close()
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 1<<20), 1<<30)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) != n {
			return fmt.Errorf("unexpected row %.200q (want %d fields)", sc.Text(), n)
		}
		for i := range f {
			f[i] = unescapeTSV(f[i])
		}
		if err := fn(f); err != nil {
			return err
		}
	}
	return sc.Err()
}

// inserter collects TSV rows and inserts them in batches of about 8 MB.
type inserter struct {
	w    *writer
	sql  string
	body bytes.Buffer
}

func (w *writer) inserter(sql string) *inserter { return &inserter{w: w, sql: sql} }

func (i *inserter) add(row string) error {
	i.body.WriteString(row)
	if i.body.Len() > 8<<20 {
		return i.flush()
	}
	return nil
}

func (i *inserter) flush() error {
	if i.body.Len() == 0 {
		return nil
	}
	err := i.w.j.InsertStream(i.sql, &i.body)
	i.body.Reset()
	return err
}

func (i *inserter) close() error { return i.flush() }
