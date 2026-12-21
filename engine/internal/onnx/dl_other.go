//go:build !(linux || darwin || freebsd)

package onnx

import "errors"

var errNoDL = errors.New("ONNX Runtime is only loaded on Linux and macOS")

func dlopen(string) (uintptr, error) { return 0, errNoDL }

func dlsym(uintptr, string) (uintptr, error) { return 0, errNoDL }
