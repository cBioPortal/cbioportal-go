package core

import (
	"net/url"
	"testing"
)

func TestJavaBinMethod(t *testing.T) {
	for _, c := range []struct {
		raw  string
		name string
		ok   bool
	}{
		{`"MEDIAN"`, "MEDIAN", true},
		{`" QUARTILE "`, "QUARTILE", true},
		{`null`, "", true},
		{`1`, "QUARTILE", true},
		{`3`, "GENERATE", true},
		{`4`, "", false},
		{`1.5`, "", false},
		{`"median"`, "", false},
		{`""`, "", false},
		{`true`, "", false},
		{`[]`, "", false},
	} {
		name, ok := JavaBinMethod([]byte(c.raw))
		if name != c.name || ok != c.ok {
			t.Errorf("%s: %q %v, want %q %v", c.raw, name, ok, c.name, c.ok)
		}
	}
}

func TestBinMethodBodyEnum(t *testing.T) {
	for _, c := range []struct {
		body string
		want bool
	}{
		{`{"attributes":[{"binMethod":"MEDIAN"}]}`, false},
		{`{"attributes":[{"binMethod":null}]}`, false},
		{`{"attributes":[{"binMethod":"median"}]}`, true},
		{`{"attributes":[{"binMethod":""}]}`, true},
		{`{"attributes":[{"binMethod":true}]}`, true},
	} {
		if got := javaRejectsBody([]byte(c.body), "ClinicalDataBinCountFilter"); got != c.want {
			t.Errorf("%s: %v, want %v", c.body, got, c.want)
		}
	}
	for _, c := range []struct{ class, body string }{
		{"GenomicDataBinCountFilter", `{"genomicDataBinFilters":[{"binMethod":"x"}]}`},
		{"GenericAssayDataBinCountFilter", `{"genericAssayDataBinFilters":[{"binMethod":"x"}]}`},
	} {
		if !javaRejectsBody([]byte(c.body), c.class) {
			t.Errorf("%s: accepted", c.body)
		}
	}
}

func TestDataBinMethodParam(t *testing.T) {
	const class = "org.cbioportal.legacy.web.parameter.DataBinMethod"
	for _, p := range []string{"/api/clinical-data-bin-counts/fetch", "/api/genomic-data-bin-counts/fetch", "/api/generic-assay-data-bin-counts/fetch", "/api/custom-data-bin-counts/fetch"} {
		rt, _ := matchContract("POST", p)
		if rt == nil {
			t.Fatalf("%s: no contract route", p)
		}
		for q, want := range map[string]string{
			"dataBinMethod=STATIC":  "",
			"dataBinMethod=DYNAMIC": "",
			"dataBinMethod=":        "",
			"":                      "",
			"dataBinMethod=static":  MsgEnumMismatch(class, "static"),
			"dataBinMethod=BOGUS":   MsgEnumMismatch(class, "BOGUS"),
		} {
			vals, _ := url.ParseQuery(q)
			if got := CheckParams(rt.params, vals); got != want {
				t.Errorf("%s?%s: %q, want %q", p, q, got, want)
			}
		}
	}
}
