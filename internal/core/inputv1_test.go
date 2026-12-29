package core

import (
	"bytes"
	"encoding/hex"
	"testing"
)

const vectorAHex = "0000000000000008696e7075742f763100000000000000027031000000000000000464656d6f00000000000000016d00" +
	"00000000000001630000000000000002476f000000000000000152000000000000000131000000000000004034353433" +
	"343965343232663035323937313931656164313365323164336462353230653561626566353230353565343936346238" +
	"326662323133663539336131000000000000000300000000000000046c696e7400000000000000000000000000000003" +
	"e794b200000000000000066c696e74403100000000000000066a736f6e40310000000000000040616635353730663561" +
	"313831306237616637386361663462633730613636306630646635316534326261663931643464653562323332386465" +
	"306538336466630000000000000040616635353730663561313831306237616637386361663462633730613636306630" +
	"64663531653432626166393164346465356232333238646530653833646663000000000000000466756c6cffffffffff" +
	"ffffff000000000000000000000000000000010000000000000003e794b2000000000000000000000000000000010000" +
	"000000000003e794b2000000000000000466696c65000000000000000631303036343400000000000000403264373131" +
	"363432623732366230343430313632376361396662616333326635633835333066623139303363633464623032323538" +
	"373137393231613438383100000000000000076a736f6e2d7631010000000000000000056572726f7200000000000000" +
	"0100000000000000010000000000000001000000000000000664657461696c0000000000000006652e6a736f6e000000" +
	"0000000001000000000000000c6c696e65436f7665726167650000000000000001250000000000000000036774650000" +
	"0000000000023830"

func sp(s string) *string { return &s }

func TestInputV1VectorA(t *testing.T) {
	want, err := hex.DecodeString(vectorAHex)
	if err != nil {
		t.Fatal(err)
	}
	if len(want) != 680 {
		t.Fatalf("vector A length = %d", len(want))
	}
	in := LogicalInput{
		Profile: "p1", Project: "demo", Module: "m", Check: "c",
		Analysis: "Go", Rule: "R", Version: "1",
		RuleDigest: "454349e422f05297191ead13e21d3db520e5abef52055e4964b82fb213f593a1",
		Argv:       []string{"lint", "", "甲"},
		Tool:       "lint@1", Adapter: "json@1",
		EnvironmentDigest: "af5570f5a1810b7af78caf4bc70a660f0df51e42baf91d4de5b2328de0e83dfc",
		DependencyDigest:  "af5570f5a1810b7af78caf4bc70a660f0df51e42baf91d4de5b2328de0e83dfc",
		Mode:              "full", Base: nil,
		Changes: []string{}, Objects: []string{"甲"}, Tests: []string{},
		Files:  []InputFile{{Path: "甲", Kind: "file", Mode: sp("100644"), ContentDigest: sp("2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881")}},
		Report: "json-v1", Required: true, TestsRequired: false, Severity: "error",
		FindingExits: []int{1},
		Attachments:  []AttachmentReq{{Kind: "detail", Name: "e.json"}},
		Metrics:      []MetricReq{{Name: "lineCoverage", Unit: "%", Required: false, Op: sp("gte"), Limit: sp("80")}},
	}
	got, digest, err := EncodeDigest(in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("encoded vector A differs: len %d vs %d", len(got), len(want))
	}
	if digest != "aff057af033ef518a77ff1fe97bae4999999d81a2d6b2e01291d61fd6c5470c2" {
		t.Fatalf("digest A = %s", digest)
	}
	dec, err := DecodeInput(want)
	if err != nil {
		t.Fatalf("decode A: %v", err)
	}
	re, _, err := EncodeDigest(dec)
	if err != nil || !bytes.Equal(re, want) {
		t.Fatalf("re-encode mismatch: %v", err)
	}

	b := append([]byte(nil), want...)
	newDigest := []byte("a1fce4363854ff888cff4b8e7875d600c2682390412a8cf79b37d0b11148b0fa")
	if string(want[475:539]) != "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881" {
		t.Fatal("digest window offset wrong")
	}
	copy(b[475:539], newDigest)
	if DigestBytes(b) != "8120284223c1c7b9aef0d03f79218c74d1e353121148cd22496a0181efb60bc1" {
		t.Fatalf("digest B = %s", DigestBytes(b))
	}
	if _, err := DecodeInput(b); err != nil {
		t.Fatalf("decode B: %v", err)
	}
}

func TestCanonicalDecimal(t *testing.T) {
	cases := map[string]string{
		"80": "80", "+80": "80", "0080.500": "80.5", "-0.0": "0",
		".5": "0.5", "1e2": "", "1.": "", "": "", "0.0": "0", "-0.50": "-0.5",
	}
	for in, want := range cases {
		got, err := CanonicalDecimal(in)
		if want == "" {
			if err == nil {
				t.Errorf("CanonicalDecimal(%q) = %q, want error", in, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("CanonicalDecimal(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestDecodeRejectsMalformed(t *testing.T) {
	want, _ := hex.DecodeString(vectorAHex)
	idx := bytes.Index(want, []byte("json-v1"))
	badBool := append([]byte(nil), want...)
	// right after "json-v1" are required=01, testsRequired=00; set required to 2.
	badBool[idx+len("json-v1")] = 2
	for name, raw := range map[string][]byte{
		"trailing":  append(append([]byte(nil), want...), 0),
		"truncated": want[:len(want)-1],
		"bad_bool":  badBool,
	} {
		if _, err := DecodeInput(raw); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
