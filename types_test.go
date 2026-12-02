// Tests for shared types and address normalization.
package main

import (
	"testing"
)

func TestNormalizeAddress(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "192.0.2.10", want: "192.0.2.10:22"},
		{input: "192.0.2.10:2222", want: "192.0.2.10:2222"},
		{input: "example.com:2222", want: "example.com:2222"},
		{input: "server.tailnet-name.ts.net", want: "server.tailnet-name.ts.net:22"},
		{input: "2001:db8::1", want: "[2001:db8::1]:22"},
		{input: "[2001:db8::1]:2222", want: "[2001:db8::1]:2222"},
	}

	for _, test := range tests {
		got, err := normalizeAddress(test.input)
		if err != nil {
			t.Errorf("normalizeAddress(%q) returned error: %v", test.input, err)
			continue
		}
		if got != test.want {
			t.Errorf("normalizeAddress(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}

func TestNormalizeAddressRejectsInvalidAddresses(t *testing.T) {
	for _, address := range []string{"", " ", "host:abc", "host:0", "host:65536", "host:22:23", "[not-ipv6]"} {
		if _, err := normalizeAddress(address); err == nil {
			t.Errorf("normalizeAddress(%q) accepted an invalid address", address)
		}
	}
}
