// Tests for remote server metric parsing.
package main

import (
	"strings"
	"testing"
)

func TestParseServerMetrics(t *testing.T) {
	output := strings.Join([]string{
		"CPU 1000 500",
		"CPU 1200 600",
		"MEM 75.00 768 1024",
		"DISK 42 4200 10000",
	}, "\n")

	got, err := parseServerMetrics(output)
	if err != nil {
		t.Fatalf("parseServerMetrics() error = %v", err)
	}
	if got.CPUPercent != 50 {
		t.Errorf("CPUPercent = %v, want 50", got.CPUPercent)
	}
	if got.MemoryPercent != 75 || got.MemoryUsedKB != 768 || got.MemoryTotalKB != 1024 {
		t.Errorf("memory metrics = (%v, %d, %d), want (75, 768, 1024)",
			got.MemoryPercent, got.MemoryUsedKB, got.MemoryTotalKB)
	}
	if got.DiskPercent != 42 || got.DiskUsedKB != 4200 || got.DiskTotalKB != 10000 {
		t.Errorf("disk metrics = (%v, %d, %d), want (42, 4200, 10000)",
			got.DiskPercent, got.DiskUsedKB, got.DiskTotalKB)
	}
}

func TestParseServerMetricsWithCommaDecimal(t *testing.T) {
	output := strings.Join([]string{
		"CPU 1000 500",
		"CPU 1200 600",
		"MEM 11,18 114 1024",
		"DISK 42 4200 10000",
	}, "\n")

	got, err := parseServerMetrics(output)
	if err != nil {
		t.Fatalf("parseServerMetrics() error = %v", err)
	}
	if got.MemoryPercent != 11.18 {
		t.Errorf("MemoryPercent = %v, want 11.18", got.MemoryPercent)
	}
}

func TestParseServerMetricsRejectsIncompleteOrInvalidOutput(t *testing.T) {
	tests := []struct {
		name   string
		output string
	}{
		{
			name:   "missing disk metric",
			output: "CPU 100 50\nCPU 200 100\nMEM 50 500 1000\n",
		},
		{
			name:   "malformed CPU metric",
			output: "CPU invalid 50\nCPU 200 100\nMEM 50 500 1000\nDISK 10 100 1000\n",
		},
		{
			name:   "memory percentage out of bounds",
			output: "CPU 100 50\nCPU 200 100\nMEM 101 500 1000\nDISK 10 100 1000\n",
		},
		{
			name:   "non-finite memory percentage",
			output: "CPU 100 50\nCPU 200 100\nMEM NaN 500 1000\nDISK 10 100 1000\n",
		},
		{
			name:   "invalid CPU delta",
			output: "CPU 200 100\nCPU 100 50\nMEM 50 500 1000\nDISK 10 100 1000\n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseServerMetrics(test.output); err == nil {
				t.Fatal("parseServerMetrics() returned nil error for invalid output")
			}
		})
	}
}
