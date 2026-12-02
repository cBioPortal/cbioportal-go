package validate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Portal is what validation needs to know about the portal a study is for:
// its cancer types, genes, gene sets and gene panels. A nil map or list
// means the information is missing and the checks that need it are
// skipped.
type Portal struct {
	CancerTypes    map[string]bool
	cancerTypeInfo map[string]map[string]any // the portal's record of each cancer type
	HugoEntrez     map[string][]int64        // upper-case symbol → Entrez ids
	AliasEntrez    map[string][]int64
	aliasText      map[string][]string // the alias ids written as text, "" for numbers
	noAliases      bool                // genesaliases.json was missing, so AliasEntrez is empty
	GeneSets       []string
	GenesetVersion *string
	genePanels     map[string]bool
	panelGenes     map[string]map[int64]bool // panel id → Entrez ids
	entrez         map[int64]bool

	// version is the portal's version as the HTML report shows it.
	version string

	// Reference genome settings, from the study's meta file.
	species   string
	ncbiBuild string
}

// LoadPortalInfo reads a directory of portal information files, the ones
// validateData.py reads with -p: info.json, cancer-types.json, genes.json,
// genesets.json, genesets_version.json, gene-panels.json and
// genesaliases.json. Missing files leave their part unknown.
func LoadPortalInfo(dir string) (*Portal, error) {
	p := &Portal{}
	found := false
	read := func(name string, v any) (bool, error) {
		b, err := os.ReadFile(filepath.Join(dir, name+".json"))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		found = true
		if err := json.Unmarshal(b, v); err != nil {
			return false, fmt.Errorf("%s.json: %w", name, err)
		}
		return true, nil
	}
	var types []map[string]any
	if ok, err := read("cancer-types", &types); err != nil {
		return nil, err
	} else if ok && types != nil {
		p.CancerTypes = map[string]bool{}
		p.cancerTypeInfo = map[string]map[string]any{}
		for _, t := range types {
			id, _ := t["cancerTypeId"].(string)
			p.CancerTypes[id] = true
			p.cancerTypeInfo[id] = t
		}
	}
	// symbolMap maps each symbol to its Entrez ids, and to the ids the
	// file gives as text ("" for a number).
	symbolMap := func(name, key string) (map[string][]int64, map[string][]string, error) {
		var list []map[string]any
		ok, err := read(name, &list)
		if err != nil || !ok || list == nil {
			return nil, nil, err
		}
		m, text := map[string][]int64{}, map[string][]string{}
		for _, g := range list {
			sym, _ := g[key].(string)
			sym = strings.ToUpper(sym)
			var id int64
			t := ""
			switch x := g["entrezGeneId"].(type) {
			case float64:
				id = int64(x)
			case string:
				t = x
				if neg, digits, ok := pyInt(x); ok {
					id, _ = intValue(neg, digits)
				}
			}
			m[sym] = append(m[sym], id)
			text[sym] = append(text[sym], t)
		}
		return m, text, nil
	}
	var err error
	if p.HugoEntrez, _, err = symbolMap("genes", "hugoGeneSymbol"); err != nil {
		return nil, err
	}
	if p.AliasEntrez, p.aliasText, err = symbolMap("genesaliases", "alias"); err != nil {
		return nil, err
	}
	// Without an aliases file, genes are checked against the genes alone,
	// as when validateData.py reads a portal's API, which has no endpoint
	// for aliases.
	if p.HugoEntrez != nil && p.AliasEntrez == nil {
		p.AliasEntrez, p.aliasText = map[string][]int64{}, map[string][]string{}
		p.noAliases = true
	}
	var sets []struct {
		ID string `json:"genesetId"`
	}
	if ok, err := read("genesets", &sets); err != nil {
		return nil, err
	} else if ok && sets != nil {
		p.GeneSets = []string{}
		for _, s := range sets {
			p.GeneSets = append(p.GeneSets, s.ID)
		}
	}
	var version any
	if ok, err := read("genesets_version", &version); err != nil {
		return nil, err
	} else if ok && version != nil {
		s := strings.Trim(pythonStr(version), " '[]")
		p.GenesetVersion = &s
	}
	var panels []struct {
		ID    string `json:"genePanelId"`
		Genes []struct {
			Entrez int64 `json:"entrezGeneId"`
		} `json:"genes"`
	}
	if ok, err := read("gene-panels", &panels); err != nil {
		return nil, err
	} else if ok && panels != nil {
		p.genePanels = map[string]bool{}
		p.panelGenes = map[string]map[int64]bool{}
		for _, g := range panels {
			p.genePanels[g.ID] = true
			genes := map[int64]bool{}
			for _, e := range g.Genes {
				genes[e.Entrez] = true
			}
			p.panelGenes[g.ID] = genes
		}
	}
	var info any
	ok, err := read("info", &info)
	if err != nil {
		return nil, err
	}
	p.version = "unknown -- offline instance"
	if m, isMap := info.(map[string]any); ok && info != nil {
		p.version = "unknown -- invalid JSON"
		if v, has := m["portalVersion"]; isMap && has {
			p.version = pythonStr(v)
		}
	}
	if !found {
		return nil, fmt.Errorf("no portal information found at %s", dir)
	}
	p.index()
	return p, nil
}

// pythonStr is Python's str() of a JSON value, for genesets_version.
func pythonStr(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			if s, ok := e.(string); ok {
				parts[i] = "'" + s + "'"
			} else {
				parts[i] = fmt.Sprint(e)
			}
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return fmt.Sprint(v)
}

func (p *Portal) index() {
	p.entrez = map[int64]bool{}
	for _, m := range []map[string][]int64{p.HugoEntrez, p.AliasEntrez} {
		for _, ids := range m {
			for _, id := range ids {
				p.entrez[id] = true
			}
		}
	}
	p.species = "human"
	p.ncbiBuild = "GRCh37"
}

// genesKnown reports whether gene identifiers can be checked.
func (p *Portal) genesKnown() bool { return p.HugoEntrez != nil && p.AliasEntrez != nil }
