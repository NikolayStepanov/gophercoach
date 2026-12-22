package main

import "testing"

func TestMaxSubarraySum(t *testing.T) {
	tests := []struct {
		name string
		nums []int
		want int
	}{
		{"single", []int{1}, 1},
		{"classic", []int{-2, 1, -3, 4, -1, 2, 1, -5, 4}, 6},
		{"all negative", []int{-5, -2, -3}, -2},
		{"two elements", []int{-1, 2}, 2},
		{"all positive", []int{1, 2, 3, 4}, 10},
		{"zero in middle", []int{2, 0, -1, 3}, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MaxSubarraySum(tt.nums); got != tt.want {
				t.Fatalf("MaxSubarraySum(%v) = %d, ожидалось %d", tt.nums, got, tt.want)
			}
		})
	}
}
