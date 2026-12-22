package main

import "testing"

func TestReverse(t *testing.T) {
	tests := []struct {
		name string
		nums []int
		want []int
	}{
		{"empty", []int{}, []int{}},
		{"single", []int{5}, []int{5}},
		{"odd length", []int{1, 2, 3}, []int{3, 2, 1}},
		{"even length", []int{1, 2, 3, 4}, []int{4, 3, 2, 1}},
		{"duplicates", []int{7, 7, 1, 1}, []int{1, 1, 7, 7}},
		{"negatives", []int{-3, 0, 4, -1}, []int{-1, 4, 0, -3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := append([]int(nil), tt.nums...)
			got := Reverse(tt.nums)
			if len(got) != len(tt.want) {
				t.Fatalf("Reverse(%v): длина %d, ожидалось %d", tt.nums, len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("Reverse(%v) = %v, ожидалось %v", tt.nums, got, tt.want)
				}
			}
			for i := range tt.nums {
				if tt.nums[i] != original[i] {
					t.Fatalf("исходный слайс изменён: %v, было %v", tt.nums, original)
				}
			}
		})
	}
}
