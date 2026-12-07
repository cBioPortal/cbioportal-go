package main

import (
	"slices"
	"testing"
)

type drawn struct {
	api              uint8
	endpoint, target string
	body             string
	quota            uint64
	id               int
}

func TestKeepQuota(t *testing.T) {
	const matrix = "/api/molecular-data/fetch"
	const matrixBody = `{"molecularProfileIds": ["p_mrna"]}`
	rows := []drawn{
		// An endpoint whose first draws are whole-profile requests: the spare
		// draws fill its quota.
		{0, "matrix", matrix, matrixBody, 2, 1},
		{0, "matrix", matrix, `{"molecularProfileIds": ["p_mrna"], "entrezGeneIds": [1]}`, 2, 2},
		{0, "matrix", matrix, matrixBody, 2, 3},
		{0, "matrix", matrix, `{"molecularProfileIds": ["p_mrna"], "entrezGeneIds": [2]}`, 2, 4},
		{0, "matrix", matrix, `{"molecularProfileIds": ["p_mrna"], "entrezGeneIds": [3]}`, 2, 5},
		// An endpoint with only whole-profile requests has no row left.
		{0, "only", matrix, matrixBody, 2, 6},
		// The same endpoint name in the other stratum has its own quota.
		{1, "matrix", "/api/studies", "", 1, 7},
		{1, "matrix", "/api/studies", "", 1, 8},
	}
	kept, skipped := keepQuota(rows, func(r drawn) (uint64, string, string, string, string) {
		method := "POST"
		if r.body == "" {
			method = "GET"
		}
		return r.quota, r.endpoint, method, r.target, r.body
	}, func(r drawn) uint8 { return r.api })
	var ids []int
	for _, r := range kept {
		ids = append(ids, r.id)
	}
	if want := []int{2, 4, 7}; !slices.Equal(ids, want) {
		t.Errorf("kept %v, want %v", ids, want)
	}
	if skipped != 3 {
		t.Errorf("skipped %d, want 3", skipped)
	}
}
