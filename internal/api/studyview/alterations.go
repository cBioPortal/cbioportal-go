package studyview

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
	"github.com/cbioportal/cbioportal-go/internal/api/molecular"
	"github.com/cbioportal/cbioportal-go/internal/api/studies"
	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

// The study-view gene tables (mutated, CNA and structural-variant genes) count
// genomic_event_derived over the filtered samples, honouring the alteration
// filter, and add each gene's profiled-sample count: samples on a panel that
// covers the gene (first profile of the type per study) plus all whole-exome
// profiled samples. Ported from the column-store ClickhouseAlterationMapper.

// GeneAlterationCount is AlterationCountByGene (CopyNumberCountByGene for the
// CNA table) as Jackson serializes it with null fields omitted: the base
// counts, the gene, and the derived uniqueEventKey / entrezGeneIds /
// hugoGeneSymbols getters.
type GeneAlterationCount struct {
	NumberOfAlteredCases        uint64   `json:"numberOfAlteredCases"`
	NumberOfAlteredCasesOnPanel uint64   `json:"numberOfAlteredCasesOnPanel"`
	TotalCount                  uint64   `json:"totalCount"`
	NumberOfProfiledCases       uint64   `json:"numberOfProfiledCases"`
	MatchingGenePanelIDs        []string `json:"matchingGenePanelIds"`
	EntrezGeneID                *int64   `json:"entrezGeneId,omitempty"`
	HugoGeneSymbol              string   `json:"hugoGeneSymbol"`
	QValue                      *float64 `json:"qValue,omitempty"`
	Alteration                  *int64   `json:"alteration,omitempty"`
	Cytoband                    *string  `json:"cytoband,omitempty"`
	EntrezGeneIDs               []*int64 `json:"entrezGeneIds"`
	HugoGeneSymbols             []string `json:"hugoGeneSymbols"`
	UniqueEventKey              string   `json:"uniqueEventKey"`
	// profiledWES and profiledAll are the filtered samples profiled whole
	// exome, and profiled at all, for the legacy profiled-case count.
	profiledWES, profiledAll uint64
}

// legacyGeneAlterationCount is GeneAlterationCount as Java's legacy
// /api/legacy/{mutated,cna,structuralvariant}-genes/fetch answer it: the
// legacy ProfiledCasesCounter never sets numberOfAlteredCasesOnPanel, and
// lists only real gene panels, so whole-exome samples add no "WES". A gene
// on none of those panels counts the whole-exome samples as profiled, or,
// when there are none, every profiled sample.
type legacyGeneAlterationCount struct {
	NumberOfAlteredCases  uint64   `json:"numberOfAlteredCases"`
	TotalCount            uint64   `json:"totalCount"`
	NumberOfProfiledCases uint64   `json:"numberOfProfiledCases"`
	MatchingGenePanelIDs  []string `json:"matchingGenePanelIds"`
	EntrezGeneID          *int64   `json:"entrezGeneId,omitempty"`
	HugoGeneSymbol        string   `json:"hugoGeneSymbol"`
	QValue                *float64 `json:"qValue,omitempty"`
	Alteration            *int64   `json:"alteration,omitempty"`
	Cytoband              *string  `json:"cytoband,omitempty"`
	EntrezGeneIDs         []*int64 `json:"entrezGeneIds"`
	HugoGeneSymbols       []string `json:"hugoGeneSymbols"`
	UniqueEventKey        string   `json:"uniqueEventKey"`
}

func legacyGeneCounts(counts []GeneAlterationCount) []legacyGeneAlterationCount {
	out := make([]legacyGeneAlterationCount, len(counts))
	for i, c := range counts {
		panels := []string{}
		for _, p := range c.MatchingGenePanelIDs {
			if p != "WES" {
				panels = append(panels, p)
			}
		}
		profiled := c.NumberOfProfiledCases
		if len(panels) == 0 && c.profiledWES == 0 {
			profiled = c.profiledAll
		}
		out[i] = legacyGeneAlterationCount{
			NumberOfAlteredCases: c.NumberOfAlteredCases, TotalCount: c.TotalCount,
			NumberOfProfiledCases: profiled, MatchingGenePanelIDs: panels,
			EntrezGeneID: c.EntrezGeneID, HugoGeneSymbol: c.HugoGeneSymbol, QValue: c.QValue,
			Alteration: c.Alteration, Cytoband: c.Cytoband, EntrezGeneIDs: c.EntrezGeneIDs,
			HugoGeneSymbols: c.HugoGeneSymbols, UniqueEventKey: c.UniqueEventKey,
		}
	}
	return out
}

// writeGeneCounts answers a gene table, in the legacy shape on its
// /api/legacy/ alias.
func writeGeneCounts(w http.ResponseWriter, r *http.Request, counts []GeneAlterationCount) {
	if core.IsLegacyAlias(r) {
		core.WriteJSON(w, legacyGeneCounts(counts))
		return
	}
	core.WriteJSON(w, counts)
}

// withEventKeys fills the derived getters: the event key is the symbol for a
// gene count and entrezGeneId followed by the alteration (e.g. "8086-2") for
// a copy-number count.
func (c GeneAlterationCount) withEventKeys() GeneAlterationCount {
	c.EntrezGeneIDs = []*int64{c.EntrezGeneID}
	c.HugoGeneSymbols = []string{c.HugoGeneSymbol}
	c.UniqueEventKey = c.HugoGeneSymbol
	if c.Alteration != nil {
		entrez := "null"
		if c.EntrezGeneID != nil {
			entrez = strconv.FormatInt(*c.EntrezGeneID, 10)
		}
		c.UniqueEventKey = entrez + strconv.FormatInt(*c.Alteration, 10)
	}
	return c
}

// AlterationSQL renders the alteration filter (AlterationFilterHelper semantics)
// as predicates over genomic_event_derived for the given event kind, binding
// request values in args.
type AlterationSQL struct {
	Filter core.AlterationFilter
	Args   *core.SQLArgs
}

func (a AlterationSQL) driverClause() string {
	af := a.Filter
	d, v, u := core.IncludeFlag(af.IncludeDriver), core.IncludeFlag(af.IncludeVUS), core.IncludeFlag(af.IncludeUnknownOncogenicity)
	var out []string
	switch {
	case d && v && u:
	case !d && !v && !u:
		out = append(out, "driver_filter = 'NA'")
	default:
		var ors []string
		if d {
			ors = append(ors, "lower(driver_filter) = 'putative_driver'")
		}
		if v {
			ors = append(ors, "lower(driver_filter) = 'putative_passenger'")
		}
		if u {
			ors = append(ors, "driver_filter IS NULL OR lower(driver_filter) IN ('unknown', 'na', '')")
		}
		out = append(out, "("+strings.Join(ors, " OR ")+")")
	}
	var tiers []string
	allTiers := true
	for _, k := range core.SortedKeys(af.TiersBooleanMap) {
		if af.TiersBooleanMap[k] {
			tiers = append(tiers, k)
		} else {
			allTiers = false
		}
	}
	// An absent, empty or all-true tier map selects all tiers; without
	// unknown tiers, an empty map keeps the rows that have a tier.
	unknownTier := core.IncludeFlag(af.IncludeUnknownTier)
	switch {
	case allTiers && unknownTier:
	case allTiers && len(tiers) == 0:
		out = append(out, "(driver_tiers_filter IS NOT NULL AND lower(driver_tiers_filter) NOT IN ('', 'na', 'unknown'))")
	case len(tiers) == 0 && !unknownTier:
		out = append(out, "NULL")
	default:
		var ors []string
		if len(tiers) > 0 {
			ors = append(ors, "driver_tiers_filter IN "+a.Args.Strs(tiers))
		}
		if unknownTier {
			ors = append(ors, "driver_tiers_filter IS NULL OR lower(driver_tiers_filter) IN ('', 'na', 'unknown')")
		}
		out = append(out, "("+strings.Join(ors, " OR ")+")")
	}
	return strings.Join(out, " AND ")
}

func (a AlterationSQL) statusClause() string {
	af := a.Filter
	g, s, u := core.IncludeFlag(af.IncludeGermline), core.IncludeFlag(af.IncludeSomatic), core.IncludeFlag(af.IncludeUnknownStatus)
	switch {
	case g && s && u:
		return ""
	case !g && !s && !u:
		return "mutation_status = 'NA'"
	}
	var ors []string
	if g {
		ors = append(ors, "lower(mutation_status) LIKE '%germline%'")
	}
	if s {
		ors = append(ors, "lower(mutation_status) = 'somatic'")
	}
	if u {
		ors = append(ors, "(lower(mutation_status) != 'somatic' AND lower(mutation_status) NOT LIKE '%germline%')")
	}
	return "(" + strings.Join(ors, " OR ") + ")"
}

// mutationTypeClause applies mutationEventTypes: "any" or all-true selects all;
// with "other" selected the unselected types are excluded, otherwise only the
// selected ones are kept.
func (a AlterationSQL) mutationTypeClause() string {
	m := a.Filter.MutationEventTypes
	if len(m) == 0 || m["any"] {
		return ""
	}
	all := true
	var on, off []string
	for _, k := range core.SortedKeys(m) {
		if k == "any" {
			continue
		}
		if m[k] {
			on = append(on, strings.ToLower(k))
		} else {
			all = false
			off = append(off, strings.ToLower(k))
		}
	}
	if all {
		return ""
	}
	if m["other"] {
		return "lower(mutation_type) NOT IN " + a.Args.Strs(off)
	}
	if len(on) == 0 {
		return "mutation_type = 'NA'"
	}
	return "lower(mutation_type) IN " + a.Args.Strs(append(on, "na"))
}

func (a AlterationSQL) cnaTypeClause() string {
	m := a.Filter.CopyNumberAlterationEventTypes
	var codes []string
	all := true
	for _, k := range core.SortedKeys(m) {
		if m[k] {
			if c, ok := cnaCodes[k]; ok {
				codes = append(codes, c)
			}
		} else {
			all = false
		}
	}
	switch {
	case all:
		return ""
	case len(codes) == 0:
		return "cna_alteration IS NULL"
	}
	return fmt.Sprintf("(cna_alteration IN (%s) OR cna_alteration IS NULL)", strings.Join(codes, ", "))
}

func (s Server) alterationFilterOf(args *core.SQLArgs, f studyViewFilter) AlterationSQL {
	if f.AlterationFilter == nil {
		return AlterationSQL{Args: args}
	}
	return AlterationSQL{*f.AlterationFilter, args}
}

// geneCounts runs the per-gene event count for one variant type and attaches
// profiled counts and matching panels.
// extra may hold placeholders bound in args.
func (s Server) geneCounts(args *core.SQLArgs, f studyViewFilter, variantType, alterationType, extra string, cna bool) ([]GeneAlterationCount, error) {
	filtered := s.filterSQL(args, f)
	groupCols := "hugo_gene_symbol, entrez_gene_id"
	selectCNA := ""
	if cna {
		groupCols += ", cna_alteration, cna_cytoband"
		selectCNA = "toInt64(cna_alteration) AS alteration, cna_cytoband AS cytoband, "
	}
	type row struct {
		Hugo       string  `json:"hugo"`
		Entrez     *int64  `json:"entrez"`
		Alteration *int64  `json:"alteration"`
		Cytoband   *string `json:"cytoband"`
		Altered    uint64  `json:"altered"`
		OnPanel    uint64  `json:"onPanel"`
		Total      uint64  `json:"total"`
	}
	rows, err := core.QueryA[row](s.CH, fmt.Sprintf(
		"SELECT hugo_gene_symbol AS hugo, toInt64OrNull(toString(entrez_gene_id)) AS entrez, %s"+
			"uniqExact(sample_unique_id) AS altered, uniqExactIf(sample_unique_id, off_panel = 0) AS onPanel, count() AS total "+
			"FROM %s AND variant_type = '%s' AND sample_unique_id IN (%s) AND %s "+
			"GROUP BY %s ORDER BY total DESC, hugo ASC",
		selectCNA, f.scope().From(args, core.TGenomicEventDerived), variantType, filtered, extra, groupCols), args)
	if err != nil {
		return nil, err
	}
	// Merge rows that share a symbol (and, for CNA, the alteration).
	var out []GeneAlterationCount
	index := map[string]int{}
	for _, r := range rows {
		key := r.Hugo
		if cna && r.Alteration != nil {
			key += fmt.Sprintf("\x00%d", *r.Alteration)
		}
		if i, ok := index[key]; ok {
			out[i].NumberOfAlteredCases += r.Altered
			out[i].NumberOfAlteredCasesOnPanel += r.OnPanel
			out[i].TotalCount += r.Total
			continue
		}
		index[key] = len(out)
		out = append(out, GeneAlterationCount{
			EntrezGeneID: r.Entrez, HugoGeneSymbol: r.Hugo, Alteration: r.Alteration, Cytoband: r.Cytoband,
			NumberOfAlteredCases: r.Altered, NumberOfAlteredCasesOnPanel: r.OnPanel, TotalCount: r.Total,
		})
	}
	if len(out) == 0 {
		return []GeneAlterationCount{}, nil
	}
	if err := s.populateProfiled(args, f, filtered, alterationType, out); err != nil {
		return nil, err
	}
	if err := s.populateQValues(args, f, alterationType, out); err != nil {
		return nil, err
	}
	for i := range out {
		out[i] = out[i].withEventKeys()
	}
	return out, nil
}

// populateQValues sets each gene's significance q-value when the filtered
// samples come from a single study, as GetAlterationCountByGeneUseCase (MutSig
// by symbol, for mutated and structural-variant genes) and
// GetCnaAlterationCountByGeneUseCase (GISTIC by symbol and amplification or
// deep deletion, the region with the lowest q-value) do.
func (s Server) populateQValues(args *core.SQLArgs, f studyViewFilter, alterationType string, counts []GeneAlterationCount) error {
	type study struct {
		ID string `json:"id"`
	}
	filtered, err := core.QueryA[study](s.CH,
		"SELECT DISTINCT cancer_study_identifier AS id FROM "+s.filterFrom(args, f)+" LIMIT 2", args)
	if err != nil || len(filtered) != 1 {
		return err
	}
	p := ch.Params{"study": filtered[0].ID}
	type significance struct {
		Hugo  string  `json:"hugo"`
		Amp   uint8   `json:"amp"`
		Q     float64 `json:"q"`
		QText string  `json:"qText"`
	}
	key := func(hugo string, alteration int64) string { return hugo + "\x00" + strconv.FormatInt(alteration, 10) }
	best := map[string]float64{}
	if alterationType == "COPY_NUMBER_ALTERATION" {
		rows, err := studies.QueryView[significance](s.CH,
			"SELECT gg.hugo_gene_symbol AS hugo, r.amp AS amp, r.q_value AS q, r.q_value_text AS qText "+
				"FROM gistic r INNER JOIN gistic_to_gene gg ON gg.study_id = r.study_id AND gg.gistic_roi_id = r.gistic_roi_id "+
				"WHERE r.study_id = {study:String}", p)
		if err != nil {
			return err
		}
		for _, r := range rows {
			alteration := int64(-2)
			if r.Amp != 0 {
				alteration = 2
			}
			k := key(r.Hugo, alteration)
			q := molecular.ImporterFloat(r.QText, r.Q)
			if cur, ok := best[k]; !ok || q < cur {
				best[k] = q
			}
		}
	} else {
		rows, err := studies.QueryView[significance](s.CH,
			"SELECT hugo_gene_symbol AS hugo, q_value AS q, q_value_text AS qText FROM mutsig WHERE study_id = {study:String}", p)
		if err != nil {
			return err
		}
		for _, r := range rows {
			best[key(r.Hugo, 0)] = molecular.ImporterFloat(r.QText, r.Q)
		}
	}
	for i := range counts {
		var alteration int64
		if alterationType == "COPY_NUMBER_ALTERATION" {
			if counts[i].Alteration == nil {
				continue
			}
			alteration = *counts[i].Alteration
		}
		if q, ok := best[key(counts[i].HugoGeneSymbol, alteration)]; ok {
			counts[i].QValue = &q
		}
	}
	return nil
}

func (s Server) populateProfiled(args *core.SQLArgs, f studyViewFilter, filtered, alterationType string, counts []GeneAlterationCount) error {
	// First non-continuous profile of the type per study.
	type prof struct {
		ID    string `json:"id"`
		Study string `json:"study"`
	}
	profs, err := core.QueryA[prof](s.CH, fmt.Sprintf(
		"SELECT molecular_profile_id AS id, study_id AS study FROM molecular_profile "+
			"WHERE molecular_alteration_type = '%s' AND datatype NOT IN ('CONTINUOUS', 'LOG2-VALUE') AND study_id IN %s "+
			"ORDER BY study_id, molecular_profile_id",
		alterationType, args.Strs(f.studyIDs())), args)
	if err != nil {
		return err
	}
	first := map[string]string{}
	for _, p := range profs {
		if _, ok := first[p.Study]; !ok {
			first[p.Study] = p.ID
		}
	}
	var profileIDs []string
	for _, st := range core.SortedKeys(first) {
		profileIDs = append(profileIDs, first[st])
	}
	type geneCount struct {
		Gene string `json:"gene"`
		N    uint64 `json:"n"`
	}
	panelCounts, err := core.QueryA[geneCount](s.CH, fmt.Sprintf(
		"SELECT gptg.gene AS gene, sum(p.n) AS n FROM ("+
			"SELECT gene_panel_id, count() AS n FROM sample_to_gene_panel_derived "+
			"WHERE alteration_type = '%s' AND gene_panel_id != 'WES' AND genetic_profile_id IN %s "+
			"AND sample_unique_id IN (%s) GROUP BY gene_panel_id) p "+
			"INNER JOIN gene_panel_to_gene_derived gptg ON p.gene_panel_id = gptg.gene_panel_id GROUP BY gptg.gene",
		alterationType, args.Strs(profileIDs), filtered), args)
	if err != nil {
		return err
	}
	profiled := map[string]uint64{}
	for _, c := range panelCounts {
		profiled[c.Gene] = c.N
	}
	type n struct {
		N   uint64 `json:"n"`
		All uint64 `json:"all"`
	}
	wes, err := core.QueryA[n](s.CH, fmt.Sprintf(
		"SELECT uniqExactIf(sample_unique_id, gene_panel_id = 'WES') AS n, "+
			"uniqExactIf(sample_unique_id, genetic_profile_id IN %s) AS all FROM sample_to_gene_panel_derived "+
			"WHERE alteration_type = '%s' AND sample_unique_id IN (%s)",
		args.Strs(profileIDs), alterationType, filtered), args)
	if err != nil {
		return err
	}
	var wesCount, allCount uint64
	if len(wes) > 0 {
		wesCount, allCount = wes[0].N, wes[0].All
	}
	type panel struct {
		Gene  string `json:"gene"`
		Panel string `json:"panel"`
	}
	genes := make([]string, len(counts))
	for i, c := range counts {
		genes[i] = c.HugoGeneSymbol
	}
	panels, err := core.QueryA[panel](s.CH, fmt.Sprintf(
		"SELECT gene, gene_panel_id AS panel FROM gene_panel_to_gene_derived WHERE gene_panel_id IN "+
			"(SELECT DISTINCT gene_panel_id FROM sample_to_gene_panel_derived WHERE alteration_type = '%s' AND sample_unique_id IN (%s)) "+
			"AND gene IN %s GROUP BY gene, gene_panel_id",
		alterationType, filtered, args.Strs(genes)), args)
	if err != nil {
		return err
	}
	matching := map[string][]string{}
	for _, p := range panels {
		matching[p.Gene] = append(matching[p.Gene], p.Panel)
	}
	for i := range counts {
		g := counts[i].HugoGeneSymbol
		counts[i].NumberOfProfiledCases = profiled[g] + wesCount
		counts[i].profiledWES, counts[i].profiledAll = wesCount, allCount
		m := matching[g]
		sort.Strings(m)
		if m == nil {
			m = []string{}
		}
		counts[i].MatchingGenePanelIDs = m
	}
	return nil
}

func (s Server) mutatedGenesFetch(w http.ResponseWriter, r *http.Request) {
	var f studyViewFilter
	core.ReadBody(r, &f)
	args := core.NewArgs()
	a := s.alterationFilterOf(args, f)
	out, err := s.geneCounts(args, f, "mutation", "MUTATION_EXTENDED",
		molecular.JoinPreds("mutation_status != 'UNCALLED'", a.mutationTypeClause(), a.driverClause(), a.statusClause()), false)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	writeGeneCounts(w, r, out)
}

func (s Server) cnaGenesFetch(w http.ResponseWriter, r *http.Request) {
	var f studyViewFilter
	core.ReadBody(r, &f)
	args := core.NewArgs()
	a := s.alterationFilterOf(args, f)
	out, err := s.geneCounts(args, f, "cna", "COPY_NUMBER_ALTERATION", molecular.JoinPreds(a.cnaTypeClause(), a.driverClause()), true)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	writeGeneCounts(w, r, out)
}

func (s Server) svGenesFetch(w http.ResponseWriter, r *http.Request) {
	var f studyViewFilter
	core.ReadBody(r, &f)
	args := core.NewArgs()
	a := s.alterationFilterOf(args, f)
	out, err := s.geneCounts(args, f, "structural_variant", "STRUCTURAL_VARIANT", molecular.JoinPreds(a.driverClause(), a.statusClause()), false)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	writeGeneCounts(w, r, out)
}

// molecularProfileSampleCountsFetch counts the filtered samples in each
// molecular profile, keyed by the profile's stable-id suffix and labelled with
// its name.
func (s Server) molecularProfileSampleCountsFetch(w http.ResponseWriter, r *http.Request) {
	var f studyViewFilter
	core.ReadBody(r, &f)
	type row struct {
		Value string `json:"value"`
		Label string `json:"label"`
		Count uint64 `json:"count"`
	}
	args := core.NewArgs()
	rows, err := core.QueryA[row](s.CH, fmt.Sprintf(
		"SELECT replaceOne(sp.molecular_profile_id, concat(sp.study_id, '_'), '') AS value, any(mp.name) AS label, count() AS count "+
			"FROM sample_profile sp LEFT JOIN molecular_profile mp ON mp.molecular_profile_id = sp.molecular_profile_id "+
			"WHERE %sconcat(sp.study_id, '_', sp.sample_id) IN (%s) GROUP BY sp.molecular_profile_id, sp.study_id "+
			"ORDER BY sp.study_id, sp.molecular_profile_id",
		f.scope().Key(args, core.TSampleProfile, "sp"), s.filterSQL(args, f)), args)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	// Merge the same profile suffix across studies under the first label, in
	// the HashMap order of StudyViewColumnarServiceUtil.mergeGenomicDataCounts.
	byValue := map[string]*GenomicDataCount{}
	var values []string
	for _, r := range rows {
		if c, ok := byValue[r.Value]; ok {
			c.Count += r.Count
			continue
		}
		byValue[r.Value] = &GenomicDataCount{Value: r.Value, Label: r.Label, Count: r.Count}
		values = append(values, r.Value)
	}
	out := []GenomicDataCount{}
	for _, k := range core.JavaHashMapOrder(values) {
		out = append(out, *byValue[k])
	}
	core.WriteJSON(w, out)
}

// EnrichmentClause is the alteration filter over mutation, CNA and SV events
// together (getAlterationCountByGeneGiven): mutation-type, CNA-type and
// driver/tier/status predicates leave rows of the other kinds untouched.
func (a AlterationSQL) EnrichmentClause() string {
	var preds []string
	if mt := a.mutationTypeClause(); mt != "" {
		preds = append(preds, "(variant_type != 'mutation' OR "+mt+")")
	}
	if ct := a.cnaTypeClause(); ct != "" {
		preds = append(preds, ct)
	}
	if st := a.statusClause(); st != "" {
		preds = append(preds, "(variant_type = 'cna' OR "+st+")")
	}
	if d := a.driverClause(); d != "" {
		preds = append(preds, d)
	}
	if a.Filter.StructuralVariants != nil && !*a.Filter.StructuralVariants {
		preds = append(preds, "variant_type != 'structural_variant'")
	}
	return molecular.JoinPreds(preds...)
}

// StructuralVariantCount is one gene1::gene2 pair of the study-view
// structural-variant table (AlterationCountByStructuralVariant), with the
// derived entrezGeneIds / hugoGeneSymbols / uniqueEventKey properties Jackson
// writes from its getters. A site without a gene has entrez id 0 and an empty
// symbol, as the ClickHouse join yields.
type StructuralVariantCount struct {
	NumberOfAlteredCases  uint64    `json:"numberOfAlteredCases"`
	TotalCount            uint64    `json:"totalCount"`
	NumberOfProfiledCases uint64    `json:"numberOfProfiledCases"`
	MatchingGenePanelIDs  []string  `json:"matchingGenePanelIds"`
	Gene1EntrezGeneID     int64     `json:"gene1EntrezGeneId"`
	Gene1HugoGeneSymbol   string    `json:"gene1HugoGeneSymbol"`
	Gene2EntrezGeneID     int64     `json:"gene2EntrezGeneId"`
	Gene2HugoGeneSymbol   string    `json:"gene2HugoGeneSymbol"`
	HugoGeneSymbols       [2]string `json:"hugoGeneSymbols"`
	EntrezGeneIDs         [2]int64  `json:"entrezGeneIds"`
	UniqueEventKey        string    `json:"uniqueEventKey"`
}

// svCountsFetch serves POST /api/structuralvariant-counts/fetch: structural
// variants of the filtered samples counted per (gene1, gene2) pair under the
// alteration filter's driver and status settings. A pair's profiled count is
// the samples on panels covering either gene plus the whole-exome samples.
func (s Server) svCountsFetch(w http.ResponseWriter, r *http.Request) {
	var f studyViewFilter
	core.ReadBody(r, &f)
	args := core.NewArgs()
	a := s.alterationFilterOf(args, f)
	filtered := s.filterSQL(args, f)
	type row struct {
		Entrez1 *int64 `json:"entrez1"`
		Hugo1   string `json:"hugo1"`
		Entrez2 *int64 `json:"entrez2"`
		Hugo2   string `json:"hugo2"`
		Altered uint64 `json:"altered"`
		Total   uint64 `json:"total"`
	}
	rows, err := core.QueryA[row](s.CH, fmt.Sprintf(
		"SELECT site1_entrez_gene_id AS entrez1, any(site1_hugo_symbol) AS hugo1, site2_entrez_gene_id AS entrez2, "+
			"any(site2_hugo_symbol) AS hugo2, uniqExact(study_id, sample_id) AS altered, count() AS total FROM ("+
			"SELECT *, cbp_driver AS driver_filter, cbp_driver_tiers AS driver_tiers_filter, sv_status AS mutation_status "+
			"FROM ("+molecular.SVResolvedSQL+")) WHERE %sconcat(study_id, '_', sample_id) IN (%s) AND %s "+
			"GROUP BY site1_entrez_gene_id, site2_entrez_gene_id ORDER BY total DESC, hugo1, hugo2",
		f.scope().Key(args, core.TStructuralVariant, ""), filtered, molecular.JoinPreds(a.driverClause(), a.statusClause())), args)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	out := make([]StructuralVariantCount, 0, len(rows))
	if len(rows) == 0 {
		core.WriteJSON(w, out)
		return
	}
	type prof struct {
		ID string `json:"id"`
	}
	profs, err := core.QueryA[prof](s.CH,
		"SELECT min(molecular_profile_id) AS id FROM molecular_profile WHERE molecular_alteration_type = 'STRUCTURAL_VARIANT' "+
			"AND study_id IN "+args.Strs(f.studyIDs())+" GROUP BY study_id", args)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	profileIDs := make([]string, len(profs))
	for i, p := range profs {
		profileIDs[i] = p.ID
	}
	type panelCount struct {
		Panel string `json:"panel"`
		N     uint64 `json:"n"`
	}
	panelCounts, err := core.QueryA[panelCount](s.CH, fmt.Sprintf(
		"SELECT gene_panel_id AS panel, count() AS n FROM sample_to_gene_panel_derived "+
			"WHERE alteration_type = 'STRUCTURAL_VARIANT' AND gene_panel_id != 'WES' AND genetic_profile_id IN %s "+
			"AND sample_unique_id IN (%s) GROUP BY gene_panel_id", args.Strs(profileIDs), filtered), args)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	perPanel := map[string]uint64{}
	var panelIDs []string
	for _, p := range panelCounts {
		perPanel[p.Panel] = p.N
		panelIDs = append(panelIDs, p.Panel)
	}
	type n struct {
		N uint64 `json:"n"`
	}
	wes, err := core.QueryA[n](s.CH, fmt.Sprintf(
		"SELECT uniqExact(sample_unique_id) AS n FROM sample_to_gene_panel_derived "+
			"WHERE alteration_type = 'STRUCTURAL_VARIANT' AND gene_panel_id = 'WES' AND sample_unique_id IN (%s)",
		filtered), args)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	var wesCount uint64
	if len(wes) > 0 {
		wesCount = wes[0].N
	}
	genes := map[string]bool{}
	for _, r := range rows {
		genes[r.Hugo1], genes[r.Hugo2] = true, true
	}
	type panelGene struct {
		Gene  string `json:"gene"`
		Panel string `json:"panel"`
	}
	panelGenes, err := core.QueryA[panelGene](s.CH, fmt.Sprintf(
		"SELECT DISTINCT gene, gene_panel_id AS panel FROM gene_panel_to_gene_derived WHERE gene_panel_id IN %s AND gene IN %s",
		args.Strs(panelIDs), args.Strs(core.SortedKeys(genes))), args)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	panelsOf := map[string][]string{}
	for _, pg := range panelGenes {
		panelsOf[pg.Gene] = append(panelsOf[pg.Gene], pg.Panel)
	}
	for _, r := range rows {
		panels := map[string]bool{}
		for _, p := range append(panelsOf[r.Hugo1], panelsOf[r.Hugo2]...) {
			panels[p] = true
		}
		matching := core.SortedKeys(panels)
		profiled := wesCount
		for _, p := range matching {
			profiled += perPanel[p]
		}
		// ProfiledCasesCounter: a pair no panel covers counts the samples
		// without panel data, or else every profiled sample.
		if len(matching) == 0 && wesCount == 0 {
			for _, n := range perPanel {
				profiled += n
			}
		}
		e1, e2 := molecular.DerefInt(r.Entrez1), molecular.DerefInt(r.Entrez2)
		out = append(out, StructuralVariantCount{
			Gene1EntrezGeneID: e1, Gene1HugoGeneSymbol: r.Hugo1, Gene2EntrezGeneID: e2, Gene2HugoGeneSymbol: r.Hugo2,
			NumberOfAlteredCases: r.Altered, NumberOfProfiledCases: profiled, TotalCount: r.Total,
			MatchingGenePanelIDs: matching,
			EntrezGeneIDs:        [2]int64{e1, e2}, HugoGeneSymbols: [2]string{r.Hugo1, r.Hugo2},
			UniqueEventKey: r.Hugo1 + "::" + r.Hugo2,
		})
	}
	core.WriteJSON(w, out)
}
