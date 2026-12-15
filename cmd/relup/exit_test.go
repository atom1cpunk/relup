package main

import "testing"

func TestCombineExit(t *testing.T) {
	tests := []struct {
		first, second, want int
	}{
		{exitOK, exitOK, exitOK},
		{exitOK, exitUpdates, exitUpdates},
		{exitUpdates, exitSkipped, exitSkipped},
		{exitSkipped, exitUpdates, exitSkipped},
		{exitSkipped, exitFailure, exitFailure},
		{exitFailure, exitSkipped, exitFailure},
		{exitFailure, exitSIGINT, exitSIGINT},
		{exitSIGTERM, exitFailure, exitSIGTERM},
		{exitUpdates, exitOK, exitUpdates},

		// Two signals: the first one's code.
		{exitSIGINT, exitSIGTERM, exitSIGINT},
		{exitSIGTERM, exitSIGINT, exitSIGTERM},
		{exitSIGHUP, exitSIGINT, exitSIGHUP},
	}
	for _, tt := range tests {
		if got := combineExit(tt.first, tt.second); got != tt.want {
			t.Errorf("combineExit(%d, %d) = %d, want %d", tt.first, tt.second, got, tt.want)
		}
	}
}
