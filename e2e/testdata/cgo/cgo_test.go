package cgo

import "testing"

func TestAbs(t *testing.T) {
	if Abs(-1) != 1 {
		t.Fatal("abs")
	}
}
