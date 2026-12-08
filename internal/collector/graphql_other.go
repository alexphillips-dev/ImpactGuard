//go:build !linux

package collector

import (
	"io/fs"
	"net/http"
)

func readUnraidAPIKey(string) ([]byte, error) { return nil, fs.ErrNotExist }

func newUnraidGraphQLClient() (*http.Client, func()) { return nil, func() {} }
