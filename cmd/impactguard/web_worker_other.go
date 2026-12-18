//go:build !linux

package main

import "errors"

func webWorker(_ []string) error {
	return errors.New("native WebGUI bridge is only available on Linux")
}

func webWorkerCheck(args []string) error { return webWorker(args) }
func nativeWebQuery(args []string) error { return webWorker(args) }

func captureHost(_ []string) error {
	return errors.New("native inventory capture is only available on Linux")
}

func hostCaptureWorker(args []string) error { return captureHost(args) }

func hostReadProvider(args []string) error { return captureHost(args) }

func hostWatch(_ []string) error {
	return errors.New("native activity is only available on Linux")
}

func hostWatchStart(args []string) error { return hostWatch(args) }

func hostWatchStop(_ []string) error {
	return errors.New("native activity is only available on Linux")
}

func hostEvent(_ []string) error {
	return errors.New("native activity is only available on Linux")
}

func hostActivity(_ []string) error {
	return errors.New("native activity is only available on Linux")
}
