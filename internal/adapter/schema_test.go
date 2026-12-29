package adapter

import "testing"

func TestStrictConfigAndReceiptBoundaries(t *testing.T) {
	dupConfig := []byte(`{"schema":1,"schema":1,"project":"p","modules":[],"checks":[]}`)
	if _, xe := ParseConfig(dupConfig); xe == nil || xe.Code != "duplicate_key" {
		t.Fatalf("config duplicate key should be rejected first: %v", xe)
	}
	nestedDup := []byte(`{"schema":1,"project":"p","modules":[],"checks":[],"target":{"a":1,"a":2}}`)
	if _, xe := ParseConfig(nestedDup); xe == nil || xe.Code != "duplicate_key" {
		t.Fatalf("nested duplicate key should be rejected: %v", xe)
	}
	caseAlias := []byte(`{"Schema":1,"project":"p","modules":[],"checks":[]}`)
	if _, xe := ParseConfig(caseAlias); xe == nil || xe.Code != "unknown_field" {
		t.Fatalf("case alias should be rejected as unknown field: %v", xe)
	}
	trailing := []byte(`{"schema":1,"project":"p","modules":[],"checks":[]} {"x":1}`)
	if _, xe := ParseConfig(trailing); xe == nil || xe.Code != "trailing_value" {
		t.Fatalf("trailing value should be rejected: %v", xe)
	}
	// Duplicate key in receipt precedes structural validation.
	receiptDup := []byte(`{"schema":1,"project":"p","project":"q"}`)
	if _, xe := ParseReceipt(receiptDup); xe == nil || xe.Code != "duplicate_key" {
		t.Fatalf("receipt duplicate key should win: %v", xe)
	}
	// Report: escaped duplicate inside nested object and non-integer count.
	reportDup := []byte(`{"schema":1,"complete":false,"complete":true,"analysis":"Java","rule":"r","version":"1","tool":"t","environment":[],"covered":[],"total":0,"findings":[],"metrics":[]}`)
	if _, xe := ParseReport(reportDup); xe == nil || xe.Code != "duplicate_key" {
		t.Fatalf("report duplicate key should be rejected before mapping: %v", xe)
	}
	reportNested := []byte(`{"schema":1,"complete":true,"analysis":"Java","rule":"r","version":"1","tool":"t","environment":[],"covered":[],"total":0,"findings":[],"metrics":[{"name":"c","value":{"complete":true,"\u0063omplete":false},"unit":"%","source":"x"}]}`)
	if _, xe := ParseReport(reportNested); xe == nil || xe.Code != "duplicate_key" {
		t.Fatalf("nested escaped duplicate key should be rejected: %v", xe)
	}
	nonInt := []byte(`{"schema":1,"complete":true,"analysis":"Java","rule":"r","version":"1","tool":"t","environment":[],"covered":[],"total":1.5,"findings":[],"metrics":[]}`)
	if _, xe := ParseReport(nonInt); xe == nil || xe.Code != "invalid_type" {
		t.Fatalf("non-integer count should be rejected: %v", xe)
	}
	baselineDup := []byte(`{"schema":1,"schema":2,"project":"p","revision":1,"checks":[]}`)
	if _, xe := ParseBaseline(baselineDup); xe == nil || xe.Code != "duplicate_key" {
		t.Fatalf("baseline duplicate key should be rejected: %v", xe)
	}
}
