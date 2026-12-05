package javaschema

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
)

// recordTables are the staged record tables whose rows can carry namespace
// columns (meta file `namespaces`), with the staging table of their rows.
var recordTables = map[string]string{
	"mutation_extended":  "mutation_extended_rows",
	"mutation_uncalled":  "mutation_uncalled_rows",
	"structural_variant": "structural_variant_rows",
	"cna_discrete_long":  "cna_discrete_long",
}

// namespaceLayouts writes _go_ns: for each staged file with namespace
// columns, the namespaces and their keys in the order cbioportal-core's
// NamespaceColumnParser writes them. It keeps them in a HashMap of
// namespaces (as the meta file spells them), each a HashMap of keys (the
// part of the header between its first and second dot), so Jackson writes
// both in HashMap order. The ASCN namespace is stored apart and left out.
func (w *writer) namespaceLayouts() error {
	var files []string
	for stage, rows := range recordTables {
		exists, err := w.exists(w.cfg.RawDB, rows)
		if err != nil {
			return err
		}
		if exists {
			files = append(files, fmt.Sprintf("SELECT DISTINCT study_id, source_file, profile_stable_id, '%s' AS stage FROM {r}.`%s`", stage, rows))
		}
	}
	if _, err := w.j.Execute("CREATE TABLE _go_ns (study_id String, source_file String, " +
		"layout Array(Tuple(String, Array(String)))) ENGINE = MergeTree ORDER BY (study_id, source_file)"); err != nil {
		return err
	}
	if len(files) == 0 {
		return nil
	}
	text, err := w.exec(("SELECT f.study_id, f.source_file, p.namespaces, arrayStringConcat(arrayMap(x -> x.2, " +
		"arraySort(groupArray((h.position, h.header)))), '\\t') FROM (" + strings.Join(files, " UNION ALL ") + ") f " +
		"INNER JOIN {r}.genetic_profile p ON p.study_id = f.study_id AND p.profile_stable_id = f.profile_stable_id " +
		"INNER JOIN {r}.source_header h ON h.study_id = f.study_id AND h.source_file = f.source_file AND h.table_name = f.stage " +
		"WHERE p.namespaces != '' GROUP BY f.study_id, f.source_file, p.namespaces FORMAT TabSeparatedRaw"))
	if err != nil {
		return err
	}
	var body bytes.Buffer
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		f := strings.SplitN(line, "\t", 4)
		if len(f) != 4 {
			continue
		}
		layout := namespaceLayout(strings.Split(f[2], ","), strings.Split(f[3], "\t"))
		if len(layout) == 0 {
			continue
		}
		var parts []string
		for _, ns := range layout {
			keys := make([]string, len(ns.keys))
			for i, k := range ns.keys {
				keys[i] = "'" + sqlString(k) + "'"
			}
			parts = append(parts, fmt.Sprintf("('%s', [%s])", sqlString(ns.name), strings.Join(keys, ", ")))
		}
		fmt.Fprintf(&body, "('%s', '%s', [%s]), ", sqlString(f[0]), sqlString(f[1]), strings.Join(parts, ", "))
	}
	if body.Len() == 0 {
		return nil
	}
	_, err = w.j.Execute("INSERT INTO _go_ns VALUES " + strings.TrimSuffix(body.String(), ", "))
	return err
}

type namespaceKeys struct {
	name string
	keys []string
}

// namespaceLayout orders a file's namespace columns as NamespaceColumnParser
// stores them, given the meta file's namespaces and the file's headers.
func namespaceLayout(namespaces, headers []string) []namespaceKeys {
	var out []namespaceKeys
	for _, ns := range namespaces {
		ns = strings.TrimSpace(ns)
		if ns == "" || ns == "ASCN" {
			continue
		}
		var keys []string
		for _, h := range headers {
			if len(h) <= len(ns) || !strings.EqualFold(h[:len(ns)+1], ns+".") {
				continue
			}
			parts := strings.Split(h, ".")
			if len(parts) > 1 {
				keys = append(keys, parts[1])
			}
		}
		if len(keys) > 0 {
			out = append(out, namespaceKeys{ns, javaHashMapOrder(keys)})
		}
	}
	names := make([]string, len(out))
	for i, n := range out {
		names[i] = n.name
	}
	order := javaHashMapOrder(names)
	sort.SliceStable(out, func(i, j int) bool {
		return indexOf(order, out[i].name) < indexOf(order, out[j].name)
	})
	return out
}

// javaHashMapOrder is the key order of a HashMap filled with keys one by
// one: a table of 16 buckets, doubled past 3/4 full.
func javaHashMapOrder(keys []string) []string {
	capacity := 16
	var unique []string
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		unique = append(unique, k)
		if float64(len(unique)) > 0.75*float64(capacity) {
			capacity *= 2
		}
	}
	sort.SliceStable(unique, func(i, j int) bool {
		return javaHashBucket(unique[i], capacity) < javaHashBucket(unique[j], capacity)
	})
	return unique
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

func sqlString(s string) string {
	return strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s)
}

// namespaceJSON is the annotation_json Java stores for a record: its
// namespaces and keys in the file's layout, each value as go's namespace
// JSON (nc) has it (its keys matched without regard to case) or null; NULL
// when the file has no namespace columns.
func namespaceJSON(nc, layout string) string {
	value := "ifNull(arrayFirst(kv -> lower(kv.1) = lower(k), JSONExtractKeysAndValuesRaw(" + nc + ", x.1)).2, '')"
	return "if(empty(" + layout + "), NULL, concat('{', arrayStringConcat(arrayMap(x -> concat(toJSONString(x.1), ':{', " +
		"arrayStringConcat(arrayMap(k -> concat(toJSONString(k), ':', if(" + value + " = '', 'null', " + value + ")), x.2), ','), '}'), " +
		layout + "), ','), '}'))"
}

func (w *writer) exists(db, table string) (bool, error) {
	text, err := w.j.Execute(fmt.Sprintf("SELECT count() FROM system.tables WHERE database = '%s' AND name = '%s' FORMAT TabSeparatedRaw",
		sqlString(db), sqlString(table)))
	return strings.TrimSpace(text) == "1", err
}
