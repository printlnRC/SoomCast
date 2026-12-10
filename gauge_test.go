package main

import (
	"math"
	"testing"
)

func TestGaugeAngleProgress(t *testing.T) {
	tests := []struct {
		name      string
		angle     float64
		want      float64
		wantOnArc bool
	}{
		{name: "start", angle: gaugeStartAngle, want: 0, wantOnArc: true},
		{name: "middle", angle: gaugeStartAngle + gaugeSweepAngle/2, want: 0.5, wantOnArc: true},
		{name: "end wraps around", angle: gaugeStartAngle + gaugeSweepAngle - 2*math.Pi, want: 1, wantOnArc: true},
		{name: "outside", angle: math.Pi / 3, wantOnArc: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, onArc := gaugeAngleProgress(test.angle)
			if onArc != test.wantOnArc {
				t.Fatalf("gaugeAngleProgress() onArc = %v, want %v", onArc, test.wantOnArc)
			}
			if onArc && math.Abs(got-test.want) > 1e-9 {
				t.Errorf("gaugeAngleProgress() = %v, want %v", got, test.want)
			}
		})
	}
}
