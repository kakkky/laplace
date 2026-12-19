package cgo

// #include <stdlib.h>
import "C"

func Abs(x int) int { return int(C.abs(C.int(x))) }
