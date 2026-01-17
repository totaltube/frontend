package internal

import (
	"testing"
)

func TestParseLanguageDomainTarget(t *testing.T) {
	tests := []struct {
		input          string
		expectedHost   string
		expectedDedup  bool
		expectedScheme string
	}{
		{"example.com", "example.com", false, "https://"},
		{"http://example.com", "example.com", false, "http://"},
		{"ru.example.com:dedicated", "ru.example.com", true, "https://"},
		{"https://ru.example.com:dedicated", "ru.example.com", true, "https://"},
		{"  Example.com:Dedicated  ", "example.com", true, "https://"},
	}

	for _, test := range tests {
		target, ok := ParseLanguageDomainTarget(test.input)
		if !ok {
			t.Errorf("ParseLanguageDomainTarget(%q) returned false, expected true", test.input)
			continue
		}
		if target.Host != test.expectedHost {
			t.Errorf("ParseLanguageDomainTarget(%q).Host = %q, expected %q", test.input, target.Host, test.expectedHost)
		}
		if target.IsDedicated != test.expectedDedup {
			t.Errorf("ParseLanguageDomainTarget(%q).IsDedicated = %v, expected %v", test.input, target.IsDedicated, test.expectedDedup)
		}
		if target.Scheme != test.expectedScheme {
			t.Errorf("ParseLanguageDomainTarget(%q).Scheme = %q, expected %q", test.input, target.Scheme, test.expectedScheme)
		}
	}
}
