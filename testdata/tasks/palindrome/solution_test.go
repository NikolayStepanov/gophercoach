package main

import "testing"

func TestIsPalindrome(t *testing.T) {
	tests := []struct {
		name string
		s    string
		want bool
	}{
		{"empty", "", true},
		{"single", "a", true},
		{"classic", "level", true},
		{"mixed case", "Madam", true},
		{"cyrillic", "Анна", true},
		{"not palindrome", "ab", false},
		{"longer not palindrome", "gopher", false},
		{"numeric palindrome", "12321", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsPalindrome(tt.s); got != tt.want {
				t.Fatalf("IsPalindrome(%q) = %v, ожидалось %v", tt.s, got, tt.want)
			}
		})
	}
}
