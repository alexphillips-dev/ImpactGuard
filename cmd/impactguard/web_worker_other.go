//go:build !linux

package main

import "errors"

func webWorker(_ []string) error {
	return errors.New("native WebGUI bridge is only available on Linux")
}

func captureHost(_ []string) error {
	return errors.New("native inventory capture is only available on Linux")
}

func hostWatch(_ []string) error {
	return errors.New("native activity is only available on Linux")
}

func hostWatchStop(_ []string) error {
	return errors.New("native activity is only available on Linux")
}

func hostEvent(_ []string) error {
	return errors.New("native activity is only available on Linux")
}

func hostActivity(_ []string) error {
	return errors.New("native activity is only available on Linux")
}
