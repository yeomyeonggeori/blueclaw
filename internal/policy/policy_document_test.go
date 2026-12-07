package policy

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestTheCompanyCarriesItsJudgedRules(t *testing.T) {
	document := []byte(`{"company":{"name":"예시 주식회사","judgedRules":[{"name":"계약 금액","description":"미공개 계약 금액","action":"block"},{"name":"고객사 이름","description":"계약 전 고객사의 이름","action":"log"}]}}`)

	var policyDocument PolicyDocument
	if errorValue := json.Unmarshal(document, &policyDocument); errorValue != nil {
		t.Fatal(errorValue)
	}

	expected := []JudgedRulePolicy{
		{Name: "계약 금액", Description: "미공개 계약 금액", Action: "block"},
		{Name: "고객사 이름", Description: "계약 전 고객사의 이름", Action: "log"},
	}
	if !slices.Equal(policyDocument.Company.JudgedRules, expected) {
		t.Fatalf("expected the judged rules %+v, got %+v", expected, policyDocument.Company.JudgedRules)
	}
}

func TestACompanyWithoutJudgedRulesWritesNoKey(t *testing.T) {
	document, errorValue := json.Marshal(CompanyPolicy{Name: "예시 주식회사"})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if string(document) != `{"name":"예시 주식회사"}` {
		t.Fatalf("expected no judgedRules key, got %s", document)
	}
}
