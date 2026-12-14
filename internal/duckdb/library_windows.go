//go:build windows

package duckdb

import "syscall"

func openOSLibrary(name string) (uintptr, error) {
	handle, err := syscall.LoadLibrary(name)
	if err != nil {
		return 0, err
	}
	return uintptr(handle), nil
}

func closeOSLibrary(handle uintptr) error {
	return syscall.FreeLibrary(syscall.Handle(handle))
}

func librarySymbol(handle uintptr, name string) (uintptr, error) {
	return syscall.GetProcAddress(syscall.Handle(handle), name)
}
