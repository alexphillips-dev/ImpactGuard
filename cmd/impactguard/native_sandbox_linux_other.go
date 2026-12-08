//go:build linux && !amd64

package main

func confineNativeReader(bool, bool) error { return errNativeRead }
