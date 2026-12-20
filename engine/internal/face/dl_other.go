//go:build !(linux || darwin || freebsd)

package face

import "errors"

var errNoDL = errors.New("face tracking is only built for Linux and macOS")

func dlopen(string) (uintptr, error) { return 0, errNoDL }

func dlsym(uintptr, string) (uintptr, error) { return 0, errNoDL }
