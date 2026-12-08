//go:build !linux

package collector

import "os"

var storageLstat = os.Lstat
var storageReadlink = os.Readlink
