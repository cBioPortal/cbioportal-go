package javaschema

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
	"github.com/cbioportal/cbioportal-go/internal/javaorder"
)

// naPart is a MAF value as cbioportal-core reads most columns
// (TabDelimitedFileUtil.getPartString): the cell as written, or "NA" when
// it is empty or the file has no such column.
func naPart(v string) string {
	return "if(" + v + " = '', 'NA', " + v + ")"
}

// mutations writes mutation_event, mutation, mutation_count_by_keyword,
// allele_specific_copy_number and the mutations' driver annotations from
// go's mutation table, which keeps the staged MAF row of each record.
func (w *writer) mutations() error {
	var rows []string
	for _, t := range []string{"mutation_extended_rows", "mutation_uncalled_rows"} {
		ok, err := w.exists(w.cfg.RawDB, t)
		if err != nil {
			return err
		}
		if ok {
			rows = append(rows, "SELECT study_id, profile_stable_id, file_num, row_num, source_file, __values FROM {r}.`"+t+"`")
		}
	}
	if len(rows) == 0 {
		return nil
	}
	// Java fixes an insertion's end to its start + 1 before it clamps
	// positions at 0.
	end := "if(m.reference_allele = '-', toInt64(m.start_position) + 1, toInt64(m.end_position))"
	steps := []string{
		"CREATE TABLE _go_mut ENGINE = MergeTree ORDER BY (genetic_profile_id, file_num, row_num) AS " +
			"SELECT p.genetic_profile_id AS genetic_profile_id, toInt64(c.internal_id) AS study, toInt64(s.internal_id) AS sample, " +
			"toInt64(m.entrez_gene_id) AS entrez, m.hugo_symbol AS hugo, m.chromosome AS chr, toInt64(m.start_position) AS start, " +
			"greatest(" + end + ", 0) AS end, m.reference_allele AS ref, m.tumor_seq_allele2 AS tsa, m.protein_change AS protein_change, " +
			"m.variant_classification AS mutation_type, m.center AS center, m.mutation_status AS mutation_status, " +
			"m.validation_status AS validation_status, m.t_alt_count AS t_alt_count, m.t_ref_count AS t_ref_count, " +
			"m.n_alt_count AS n_alt_count, m.n_ref_count AS n_ref_count, m.protein_position AS protein_position, " +
			"m.namespace_columns AS nc, ifNull(n.layout, []) AS layout, m.file_num AS file_num, m.row_num AS row_num, r.__values AS v " +
			"FROM {g}.mutation m INNER JOIN _go_profile p ON p.molecular_profile_id = m.molecular_profile_id " +
			"INNER JOIN {g}.cancer_study c ON c.study_id = m.study_id " +
			"INNER JOIN {g}.sample s ON s.study_id = m.study_id AND s.sample_id = m.sample_id " +
			"INNER JOIN (" + strings.Join(rows, " UNION ALL ") + ") r ON r.study_id = m.study_id " +
			"AND r.profile_stable_id = p.profile_stable_id AND r.file_num = m.file_num AND r.row_num = m.row_num " +
			"LEFT JOIN _go_ns n ON n.study_id = m.study_id AND n.source_file = r.source_file",
		// Events are shared by all studies and told apart by their gene,
		// position, alleles, protein change and type, letter case aside.
		// An event is numbered where it first appears and keeps the other
		// fields of that row.
		// existing is the id of the same event stored for another study.
		"CREATE TABLE _go_event_base ENGINE = MergeTree ORDER BY first AS SELECT b.*, ifNull(x.mutation_event_id, 0) AS existing FROM (SELECT " +
			"entrez, chr, start, end, lower(protein_change) AS k_pc, lower(tsa) AS k_tsa, lower(mutation_type) AS k_type, " +
			"min((study, genetic_profile_id, file_num, row_num)) AS first, argMin((hugo, ref, tsa, protein_change, mutation_type, " +
			"protein_position), (study, genetic_profile_id, file_num, row_num)) AS f " +
			"FROM _go_mut GROUP BY entrez, chr, start, end, k_pc, k_tsa, k_type) b " +
			"LEFT JOIN (SELECT mutation_event_id, entrez_gene_id, ifNull(chr, '') AS chr, ifNull(start_position, 0) AS s, " +
			"ifNull(end_position, 0) AS e, lower(ifNull(protein_change, '')) AS pc, lower(ifNull(tumor_seq_allele, '')) AS tsa, " +
			"lower(ifNull(mutation_type, '')) AS t FROM mutation_event) x ON x.entrez_gene_id = b.entrez AND x.chr = b.chr " +
			"AND x.s = b.start AND x.e = b.end AND x.pc = b.k_pc AND x.tsa = b.k_tsa AND x.t = b.k_type",
	}
	for _, s := range steps {
		if _, err := w.exec((s)); err != nil {
			return err
		}
	}
	if err := w.eventIDs(); err != nil {
		return err
	}
	if _, err := w.j.Execute("CREATE TABLE _go_event ENGINE = MergeTree ORDER BY id AS SELECT if(b.existing != 0, b.existing, i.id) AS id, b.* " +
		"FROM _go_event_base b LEFT JOIN _go_event_id i ON i.first = b.first"); err != nil {
		return err
	}
	if err := w.eventKeywords(); err != nil {
		return err
	}
	steps = []string{
		"INSERT INTO mutation_event (mutation_event_id, entrez_gene_id, chr, start_position, end_position, reference_allele, " +
			"tumor_seq_allele, protein_change, mutation_type, ncbi_build, strand, variant_type, db_snp_rs, db_snp_val_status, " +
			"refseq_mrna_id, codon_change, uniprot_accession, protein_pos_start, protein_pos_end, canonical_transcript, keyword) " +
			"SELECT e.id, e.entrez, e.chr, e.start, e.end, e.f.2, e.f.3, e.f.4, e.f.5, " +
			naPart("m.v['ncbi_build']") + ", " + naPart("m.v['strand']") + ", " + naPart("m.v['variant_type']") + ", " +
			naPart("m.v['dbsnp_rs']") + ", " + naPart("m.v['dbsnp_val_status']") + ", " + naPart("m.v['refseq']") + ", " +
			naPart("m.v['codons']") + ", " + naPart("m.v['swissprot']") + ", e.pos_start, e.pos_end, 1, e.keyword " +
			// The other MAF columns come from the event's first row, read
			// here rather than kept through the grouping, where all rows'
			// columns would not fit in memory.
			"FROM _go_mut m INNER JOIN (SELECT e.id AS id, e.entrez AS entrez, e.chr AS chr, e.start AS start, e.end AS end, " +
			"e.f AS f, e.first AS first, x.pos_start AS pos_start, x.pos_end AS pos_end, x.keyword AS keyword " +
			"FROM _go_event e INNER JOIN _go_event_extra x ON x.id = e.id WHERE e.existing = 0) e " +
			"ON e.first.1 = m.study AND e.first.2 = m.genetic_profile_id AND e.first.3 = m.file_num AND e.first.4 = m.row_num",
		"INSERT INTO mutation (mutation_event_id, genetic_profile_id, sample_id, entrez_gene_id, center, sequencer, mutation_status, " +
			"validation_status, tumor_seq_allele1, tumor_seq_allele2, matched_norm_sample_barcode, match_norm_seq_allele1, " +
			"match_norm_seq_allele2, tumor_validation_allele1, tumor_validation_allele2, match_norm_validation_allele1, " +
			"match_norm_validation_allele2, verification_status, sequencing_phase, sequence_source, validation_method, score, " +
			"bam_file, tumor_alt_count, tumor_ref_count, normal_alt_count, normal_ref_count, amino_acid_change, annotation_json) " +
			"SELECT e.id, m.genetic_profile_id, m.sample, m.entrez, m.center, " + naPart("m.v['sequencer']") + ", " +
			"m.mutation_status, m.validation_status, " + naPart("m.v['tumor_seq_allele1']") + ", " + naPart("m.v['tumor_seq_allele2']") + ", " +
			naPart("m.v['matched_norm_sample_barcode']") + ", " + naPart("m.v['match_norm_seq_allele1']") + ", " +
			naPart("m.v['match_norm_seq_allele2']") + ", " + naPart("m.v['tumor_validation_allele1']") + ", " +
			naPart("m.v['tumor_validation_allele2']") + ", " + naPart("m.v['match_norm_validation_allele1']") + ", " +
			naPart("m.v['match_norm_validation_allele2']") + ", " + naPart("m.v['verification_status']") + ", " +
			naPart("m.v['sequencing_phase']") + ", " + naPart("m.v['sequence_source']") + ", " + naPart("m.v['validation_method']") + ", " +
			naPart("m.v['score']") + ", " + naPart("m.v['bam_file']") + ", " +
			"toInt64OrNull(m.t_alt_count), toInt64OrNull(m.t_ref_count), toInt64OrNull(m.n_alt_count), toInt64OrNull(m.n_ref_count), " +
			"NULL, " + namespaceJSON("m.nc", "m.layout") + " " +
			"FROM _go_mut m INNER JOIN _go_event e ON e.entrez = m.entrez AND e.chr = m.chr AND e.start = m.start AND e.end = m.end " +
			"AND e.k_pc = lower(m.protein_change) AND e.k_tsa = lower(m.tsa) AND e.k_type = lower(m.mutation_type)",
		// Per profile, the samples with each keyword of a gene (a missing
		// keyword is stored as the text "null", counted 0) and with any
		// mutation of the gene.
		"INSERT INTO mutation_count_by_keyword (genetic_profile_id, keyword, entrez_gene_id, keyword_count, gene_count) " +
			"SELECT k.genetic_profile_id, ifNull(k.keyword, 'null'), k.entrez_gene_id, k.n, g.n FROM (" +
			"SELECT m.genetic_profile_id AS genetic_profile_id, e.keyword AS keyword, m.entrez_gene_id AS entrez_gene_id, " +
			"if(e.keyword IS NULL, 0, uniqExact(m.sample_id)) AS n FROM mutation m INNER JOIN mutation_event e USING mutation_event_id " +
			"GROUP BY m.genetic_profile_id, e.keyword, m.entrez_gene_id) k INNER JOIN (" +
			"SELECT genetic_profile_id, entrez_gene_id, uniqExact(sample_id) AS n FROM mutation GROUP BY genetic_profile_id, entrez_gene_id) g " +
			"ON g.genetic_profile_id = k.genetic_profile_id AND g.entrez_gene_id = k.entrez_gene_id " +
			"WHERE k.genetic_profile_id IN (SELECT genetic_profile_id FROM _go_profile)",
		// A driver annotation for each mutation with a driver or tier.
		"INSERT INTO alteration_driver_annotation (alteration_event_id, genetic_profile_id, sample_id, driver_filter, " +
			"driver_filter_annotation, driver_tiers_filter, driver_tiers_filter_annotation) " +
			"SELECT mutation_event_id, genetic_profile_id, sample_id, d.1, d.2, d.3, d.4 FROM (" +
			"SELECT e.id AS mutation_event_id, m.genetic_profile_id AS genetic_profile_id, m.sample AS sample_id, " +
			"(if(upper(trimBoth(m.v['cbp_driver'])) = 'NA', '', trimBoth(m.v['cbp_driver'])), trimBoth(m.v['cbp_driver_annotation']), " +
			"if(upper(trimBoth(m.v['cbp_driver_tiers'])) = 'NA', '', trimBoth(m.v['cbp_driver_tiers'])), " +
			"trimBoth(m.v['cbp_driver_tiers_annotation'])) AS d " +
			"FROM _go_mut m INNER JOIN _go_event e ON e.entrez = m.entrez AND e.chr = m.chr AND e.start = m.start AND e.end = m.end " +
			"AND e.k_pc = lower(m.protein_change) AND e.k_tsa = lower(m.tsa) AND e.k_type = lower(m.mutation_type)) " +
			"WHERE d.1 != '' OR d.3 != ''",
		// Allele-specific copy number of the ASCN namespace, one row per
		// MAF record, linked to the record's event as www.cbioportal.org's
		// data are. cbioportal-core 7.2.8 writes event id 0 instead, which
		// no event has, so Java shows no copy number with a mutation.
		"INSERT INTO allele_specific_copy_number (mutation_event_id, genetic_profile_id, sample_id, ascn_integer_copy_number, " +
			"ascn_method, ccf_expected_copies_upper, ccf_expected_copies, clonal, minor_copy_number, expected_alt_copies, total_copy_number) " +
			"SELECT e.id, m.genetic_profile_id, m.sample, toInt64OrNull(m.v['ascn_ascn_integer_copy_number']), m.v['ascn_ascn_method'], " +
			"toFloat64OrNull(m.v['ascn_ccf_expected_copies_upper']), toFloat64OrNull(m.v['ascn_ccf_expected_copies']), " +
			"multiIf(m.v['ascn_clonal'] = '', NULL, upper(m.v['ascn_clonal']) IN ('CLONAL', 'SUBCLONAL', 'INDETERMINATE', 'NA'), upper(m.v['ascn_clonal']), 'NA'), " +
			"toInt64OrNull(m.v['ascn_minor_copy_number']), toInt64OrNull(m.v['ascn_expected_alt_copies']), toInt64OrNull(m.v['ascn_total_copy_number']) " +
			"FROM _go_mut m INNER JOIN _go_profile p USING genetic_profile_id " +
			"INNER JOIN _go_event e ON e.entrez = m.entrez AND e.chr = m.chr AND e.start = m.start AND e.end = m.end " +
			"AND e.k_pc = lower(m.protein_change) AND e.k_tsa = lower(m.tsa) AND e.k_type = lower(m.mutation_type) " +
			"WHERE has(arrayMap(x -> trimBoth(x), splitByChar(',', p.namespaces)), 'ASCN')",
	}
	for _, s := range steps {
		if _, err := w.exec((s)); err != nil {
			return err
		}
	}
	return nil
}

// eventIDs writes _go_event_id: the id cbioportal-core gives each event.
// Each MAF file's import collects the events it is first to see in a
// HashSet and numbers them in its iteration order: by bucket of
// MutationEvent.hashCode, and in order of first row within a bucket.
func (w *writer) eventIDs() error {
	if _, err := w.j.Execute("CREATE TABLE _go_event_id (first Tuple(Int64, Int64, UInt32, UInt64), id Int64) " +
		"ENGINE = MergeTree ORDER BY first"); err != nil {
		return err
	}
	type event struct {
		first string
		hash  int32
	}
	ins := w.inserter("INSERT INTO _go_event_id FORMAT TabSeparated")
	var batch []event
	var batchKey string
	var next int64
	flush := func() error {
		for _, e := range javaorder.HashSetIteration(batch, func(e event) int32 { return e.hash }) {
			if err := ins.add(fmt.Sprintf("%s\t%d\n", e.first, next)); err != nil {
				return err
			}
			next++
		}
		batch = batch[:0]
		return nil
	}
	last, err := w.base("seq_mutation_event", "mutation_event", "mutation_event_id")
	if err != nil {
		return err
	}
	next = last + 1
	err = w.eachTSV("SELECT first.1, first.2, first.3, first.4, entrez, chr, start, end, f.4, f.3, f.5 "+
		"FROM _go_event_base WHERE existing = 0 ORDER BY first", 11, func(f []string) error {
		if key := strings.Join(f[:3], "\t"); key != batchKey {
			if err := flush(); err != nil {
				return err
			}
			batchKey = key
		}
		entrez, _ := strconv.ParseInt(f[4], 10, 64)
		start, _ := strconv.ParseInt(f[6], 10, 64)
		end, _ := strconv.ParseInt(f[7], 10, 64)
		h := mutationEventHash(entrez, f[5], start, end, f[8], f[9], f[10])
		batch = append(batch, event{fmt.Sprintf("(%s,%s,%s,%s)", f[0], f[1], f[2], f[3]), h})
		return nil
	})
	if err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	return ins.close()
}

// mutationEventHash is ExtendedMutation.MutationEvent.hashCode.
func mutationEventHash(entrez int64, chr string, start, end int64, proteinChange, tumorSeqAllele, mutationType string) int32 {
	long := func(v int64) int32 { return int32(v ^ int64(uint64(v)>>32)) }
	h := int32(3)
	h = 37*h + int32(entrez)
	h = 37*h + javaorder.StringHash(strings.ToUpper(chr))
	h = 37*h + long(start)
	h = 37*h + long(end)
	h = 37*h + javaorder.StringHash(strings.ToUpper(proteinChange))
	h = 37*h + javaorder.StringHash(strings.ToUpper(tumorSeqAllele))
	h = 37*h + javaorder.StringHash(strings.ToUpper(mutationType))
	return h
}

// eventKeywords writes _go_event_extra: each event's protein positions and
// keyword, which cbioportal-core derives with Java string rules that go's
// API has ported.
func (w *writer) eventKeywords() error {
	if _, err := w.j.Execute("CREATE TABLE _go_event_extra (id Int64, pos_start Int64, pos_end Int64, keyword Nullable(String)) " +
		"ENGINE = MergeTree ORDER BY id"); err != nil {
		return err
	}
	ins := w.inserter("INSERT INTO _go_event_extra FORMAT TabSeparated")
	err := w.eachTSV("SELECT id, f.1, f.4, f.5, f.6 FROM _go_event", 5, func(f []string) error {
		hugo, pc, typ, pos := f[1], f[2], f[3], f[4]
		start, end := core.JavaProteinPositions(pos, pc)
		kw := `\N`
		if k := core.MutationKeyword(hugo, pc, typ); k != "" {
			kw = tsv(k)
		}
		return ins.add(fmt.Sprintf("%s\t%d\t%d\t%s\n", f[0], start, end, kw))
	})
	if err != nil {
		return err
	}
	return ins.close()
}

func unescapeTSV(s string) string {
	return strings.NewReplacer(`\\`, `\`, `\t`, "\t", `\n`, "\n").Replace(s)
}

// cnaEvents writes cna_event, sample_cna_event and the copy-number driver
// annotations: an event for each amplification (2) or deep deletion (-2)
// of a discrete profile, from the wide matrices as stored in
// genetic_alteration (a partial deletion -1.5 counts as -2; microRNA lines
// make none) and from the long files. Events are shared by all studies.
func (w *writer) cnaEvents() error {
	const noDriver = "toUInt8(0) AS has_driver, '' AS d1, '' AS d2, '' AS d3, '' AS d4"
	hasLong, err := w.exists(w.j.Database(), "_go_cna_long")
	if err != nil {
		return err
	}
	long := "SELECT toInt64(0) AS genetic_profile_id, toInt64(0) AS sample, toInt64(0) AS entrez, toInt32(0) AS alteration, " +
		"(toUInt64(0), toUInt64(0)) AS pos, CAST(NULL AS Nullable(String)) AS annotation_json, " + noDriver + " WHERE 0"
	if hasLong {
		cols, err := w.j.TableColumns("_go_cna_long")
		if err != nil {
			return err
		}
		part := func(c string) string {
			if cols[c] {
				return naPart("l." + c)
			}
			return "'NA'"
		}
		// Long files: genes in order of first row, each gene's samples in
		// row order.
		long = "SELECT l.genetic_profile_id AS genetic_profile_id, l.sample AS sample, l.entrez AS entrez, toInt32(l.value) AS alteration, " +
			"(f.first, l.row_num) AS pos, " + namespaceJSON("ifNull(g.namespace_columns, '{}')", "ifNull(n.layout, [])") + " AS annotation_json, " +
			"NOT (lower(" + part("cbp_driver") + ") = 'na' AND lower(" + part("cbp_driver_tiers") + ") = 'na') AS has_driver, " +
			part("cbp_driver") + " AS d1, " + part("cbp_driver_annotation") + " AS d2, " + part("cbp_driver_tiers") + " AS d3, " +
			part("cbp_driver_tiers_annotation") + " AS d4 " +
			"FROM _go_cna_long l INNER JOIN _go_profile p USING genetic_profile_id " +
			"INNER JOIN (SELECT genetic_profile_id, entrez, min(row_num) AS first FROM _go_cna_long GROUP BY genetic_profile_id, entrez) f " +
			"ON f.genetic_profile_id = l.genetic_profile_id AND f.entrez = l.entrez " +
			"LEFT JOIN _go_ns n ON n.study_id = l.study_id AND n.source_file = l.source_file " +
			"LEFT JOIN (SELECT study_id, sample_id, entrez_gene_id, profile_stable_id, any(namespace_columns) AS namespace_columns " +
			"FROM {g}.cna GROUP BY ALL) g ON g.study_id = l.study_id AND g.sample_id = l.sample_id " +
			"AND g.entrez_gene_id = toString(l.entrez) AND g.profile_stable_id = l.profile_stable_id " +
			"WHERE l.value IN ('2', '-2')"
	}
	// The wide matrices' cells, exploded with their samples.
	wide := "SELECT a.genetic_profile_id AS genetic_profile_id, c.2 AS sample, g.entrez_gene_id AS entrez, " +
		"toInt32(if(c.1 = '-1.5', '-2', c.1)) AS alteration, (a.row_base, toUInt64(c.3)) AS pos, CAST(NULL AS Nullable(String)) AS annotation_json, " +
		noDriver + " " +
		"FROM (SELECT l.genetic_profile_id AS genetic_profile_id, l.genetic_entity_id AS genetic_entity_id, l.row_base AS row_base, " +
		"arrayZip(arrayPopBack(splitByChar(',', l.values)), arrayMap(x -> toInt64(x), " +
		"arrayFilter(x -> x != '', splitByChar(',', ps.ordered_sample_list))), " +
		"arrayEnumerate(arrayPopBack(splitByChar(',', l.values)))) AS cells " +
		"FROM _go_matrix_line l INNER JOIN genetic_profile gp ON gp.genetic_profile_id = l.genetic_profile_id " +
		"INNER JOIN genetic_profile_samples ps ON ps.genetic_profile_id = l.genetic_profile_id " +
		"WHERE gp.genetic_alteration_type = 'COPY_NUMBER_ALTERATION' AND gp.datatype = 'DISCRETE' AND gp.show_profile_in_analysis_tab = 1) a " +
		"ARRAY JOIN a.cells AS c INNER JOIN gene g ON g.genetic_entity_id = a.genetic_entity_id " +
		"WHERE ifNull(g.type, '') != 'miRNA' AND c.1 IN ('2', '-2', '-1.5')"
	if ok, err := w.exists(w.j.Database(), "_go_matrix_line"); err != nil {
		return err
	} else if !ok {
		wide = "SELECT toInt64(0) AS genetic_profile_id, toInt64(0) AS sample, toInt64(0) AS entrez, toInt32(0) AS alteration, " +
			"(toUInt64(0), toUInt64(0)) AS pos, CAST(NULL AS Nullable(String)) AS annotation_json, " + noDriver + " WHERE 0"
	}
	steps := []string{
		"CREATE TABLE _go_cna_event ENGINE = MergeTree ORDER BY (genetic_profile_id, pos) AS " + wide + " UNION ALL " + long,
		// Events are shared by all studies; a new one is numbered where it
		// first appears.
		"INSERT INTO cna_event (cna_event_id, entrez_gene_id, alteration) " +
			"SELECT toInt64({base seq_cna_event cna_event.cna_event_id} + row_number() OVER (ORDER BY min((genetic_profile_id, pos)))), " +
			"entrez, alteration FROM _go_cna_event WHERE (entrez, alteration) NOT IN (SELECT entrez_gene_id, alteration FROM cna_event) " +
			"GROUP BY entrez, alteration",
		"INSERT INTO sample_cna_event (cna_event_id, sample_id, genetic_profile_id, annotation_json) " +
			"SELECT e.cna_event_id, c.sample, c.genetic_profile_id, c.annotation_json FROM _go_cna_event c " +
			"INNER JOIN cna_event e ON e.entrez_gene_id = c.entrez AND e.alteration = c.alteration",
		"INSERT INTO alteration_driver_annotation (alteration_event_id, genetic_profile_id, sample_id, driver_filter, " +
			"driver_filter_annotation, driver_tiers_filter, driver_tiers_filter_annotation) " +
			"SELECT e.cna_event_id, c.genetic_profile_id, c.sample, c.d1, c.d2, c.d3, c.d4 FROM _go_cna_event c " +
			"INNER JOIN cna_event e ON e.entrez_gene_id = c.entrez AND e.alteration = c.alteration WHERE c.has_driver",
	}
	for _, s := range steps {
		if _, err := w.exec((s)); err != nil {
			return err
		}
	}
	return nil
}

// structuralVariants writes structural_variant and the variants' driver
// annotations from go's structural_variant table, which keeps the staged
// row of each record. Variants are numbered in file order.
func (w *writer) structuralVariants() error {
	ok, err := w.exists(w.cfg.RawDB, "structural_variant_rows")
	if err != nil || !ok {
		return err
	}
	ints := []string{"site1_region_number", "site1_position", "site2_region_number", "site2_position", "normal_read_count",
		"tumor_read_count", "normal_variant_count", "tumor_variant_count", "normal_paired_end_read_count",
		"tumor_paired_end_read_count", "normal_split_read_count", "tumor_split_read_count"}
	texts := []string{"site1_ensembl_transcript_id", "site1_chromosome", "site1_region", "site1_contig", "site1_description",
		"site2_ensembl_transcript_id", "site2_chromosome", "site2_region", "site2_contig", "site2_description",
		"site2_effect_on_frame", "ncbi_build", "dna_support", "rna_support", "annotation", "breakpoint_type",
		"connection_type", "event_info", "class", "comments"}
	cols := []string{"internal_id", "genetic_profile_id", "sample_id", "site1_entrez_gene_id", "site2_entrez_gene_id", "sv_status",
		"length", "annotation_json"}
	sel := []string{"toInt64({base seq_structural_variant structural_variant.internal_id} + " +
		"row_number() OVER (ORDER BY c.internal_id, p.genetic_profile_id, v.file_num, v.row_num))",
		"p.genetic_profile_id", "toInt64(s.internal_id)", "v.site1_entrez_gene_id", "v.site2_entrez_gene_id", "v.sv_status",
		"toInt64(v.sv_length)", namespaceJSON("v.namespace_columns", "ifNull(n.layout, [])")}
	for _, n := range ints {
		cols = append(cols, n)
		sel = append(sel, "toInt64(v.`"+n+"`)")
	}
	for _, n := range texts {
		cols = append(cols, n)
		sel = append(sel, "v.`"+n+"`")
	}
	drivers := "if(r.__values['cbp_driver'] = '', 'NA', r.__values['cbp_driver']) AS d1, " +
		"if(r.__values['cbp_driver_annotation'] = '', 'NA', r.__values['cbp_driver_annotation']) AS d2, " +
		"if(r.__values['cbp_driver_tiers'] = '', 'NA', r.__values['cbp_driver_tiers']) AS d3, " +
		"if(r.__values['cbp_driver_tiers_annotation'] = '', 'NA', r.__values['cbp_driver_tiers_annotation']) AS d4"
	steps := []string{
		"CREATE TABLE _go_sv ENGINE = MergeTree ORDER BY internal_id AS SELECT " + joinAs(sel, cols) + ", " + drivers + " " +
			"FROM {g}.structural_variant v INNER JOIN _go_profile p ON p.study_id = v.study_id AND p.profile_stable_id = v.profile_stable_id " +
			"INNER JOIN {g}.cancer_study c ON c.study_id = v.study_id " +
			"INNER JOIN {g}.sample s ON s.study_id = v.study_id AND s.sample_id = v.sample_id " +
			"INNER JOIN {r}.structural_variant_rows r ON r.study_id = v.study_id AND r.profile_stable_id = v.profile_stable_id " +
			"AND r.file_num = v.file_num AND r.row_num = v.row_num " +
			"LEFT JOIN _go_ns n ON n.study_id = v.study_id AND n.source_file = r.source_file",
		"INSERT INTO structural_variant (" + strings.Join(cols, ", ") + ") SELECT " + strings.Join(cols, ", ") + " FROM _go_sv",
		"INSERT INTO alteration_driver_annotation (alteration_event_id, genetic_profile_id, sample_id, driver_filter, " +
			"driver_filter_annotation, driver_tiers_filter, driver_tiers_filter_annotation) " +
			"SELECT internal_id, genetic_profile_id, sample_id, d1, d2, d3, d4 FROM _go_sv WHERE lower(d1) != 'na' OR lower(d3) != 'na'",
	}
	for _, s := range steps {
		if _, err := w.exec((s)); err != nil {
			return err
		}
	}
	return nil
}

func joinAs(exprs, names []string) string {
	out := make([]string, len(exprs))
	for i := range exprs {
		out[i] = exprs[i] + " AS `" + names[i] + "`"
	}
	return strings.Join(out, ", ")
}
